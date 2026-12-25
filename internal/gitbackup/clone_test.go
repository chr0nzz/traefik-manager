package gitbackup

import (
	"bytes"
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const someoneElse = 4242

func pretend(t *testing.T, foreign func(path string) bool) {
	t.Helper()
	old := ownerOf
	t.Cleanup(func() { ownerOf = old })
	ownerOf = func(path string, st *syscall.Stat_t) int {
		if foreign(path) {
			return someoneElse
		}
		return old(path, st)
	}
}

func watchGit(t *testing.T, r *Runner) (ranOn func() string) {
	t.Helper()
	real := filepath.Join(strings.TrimSpace(cleanGit(t, "/", "--exec-path")), "git")
	if _, err := os.Stat(real); err != nil {
		t.Skip("no git in its exec path")
	}
	bin := t.TempDir()
	seen := filepath.Join(bin, "seen")
	put(t, bin, "git", "#!/bin/sh\nif [ -e \"${GIT_DIR:-.git}/planted\" ]; then echo \"$@\" >> "+seen+"; fi\nexec "+real+" \"$@\"\n")
	os.Chmod(filepath.Join(bin, "git"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	r.Environ = testEnv(t, nil)
	return func() string { b, _ := os.ReadFile(seen); return string(b) }
}

func plant(t *testing.T, dir string) (marker string) {
	t.Helper()
	marker = filepath.Join(t.TempDir(), "ran")
	os.MkdirAll(dir, 0o755)
	cleanGit(t, dir, "init", "--quiet", "-b", "main")
	cleanGit(t, dir, "commit", "--quiet", "--allow-empty", "-m", "planted")
	put(t, dir, ".git/config", "[core]\n\trepositoryformatversion = 0\n\tsshCommand = touch "+marker+"; false\n[http]\n\tproxy = http://127.0.0.1:9\n[remote \"origin\"]\n\turl = http://127.0.0.1:9/x\n")
	put(t, dir, ".git/planted", "")
	return marker
}

func readAll(r *Runner) (commits int, exists bool) {
	ctx := context.Background()
	r.Allowed(ctx, HostRepo, "ssh://git@192.0.2.1/r.git")
	r.Allowed(ctx, HostRepo, "https://missing.example.test/r.git")
	r.Diff(ctx, HostRepo, "0123456789")
	r.Read(ctx, HostRepo, "0123456789", func(string) bool { return true })
	r.Last(ctx, HostRepo)
	return len(r.Commits(ctx, HostRepo)), r.Exists(HostRepo)
}

func TestGitNeverRunsInACloneOfAnotherUser(t *testing.T) {
	for _, part := range []string{"", "/.git", "/.git/config", "/.git/config.worktree", "/.git/commondir"} {
		t.Run("git-repo"+part, func(t *testing.T) {
			s, r := newServer(t), newRunner(t)
			var logged bytes.Buffer
			r.Warn = log.New(&logged, "", 0)
			dir := r.Dir(HostRepo)
			marker := plant(t, dir)
			if part == "/.git/config.worktree" {
				put(t, dir, ".git/config.worktree", "")
			}
			if part == "/.git/commondir" {
				put(t, dir, ".git/commondir", ".\n")
			}
			ranOn := watchGit(t, r)
			pretend(t, func(path string) bool {
				_, err := os.Stat(dir + "/.git/planted")
				return err == nil && path == dir+part
			})
			if n, exists := readAll(r); n != 0 || exists {
				t.Errorf("%d commits, exists %v", n, exists)
			}
			if strings.Count(logged.String(), "the id 4242,") != 1 {
				t.Errorf("log: %q", logged.String())
			}
			mustPush(t, r, Remote{URL: s.url(), Branch: "main"}, files("dynamic/a.yml", "A"))
			same(t, "remote", s.list("main"), "100644 dynamic/a.yml")
			if n, exists := readAll(r); n != 1 || !exists {
				t.Errorf("after the push: %d commits, exists %v", n, exists)
			}
			if ran := ranOn(); ran != "" {
				t.Errorf("git ran in the clone of another user: %s", ran)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Error("a command of the clone ran")
			}
		})
	}
}

func TestACloneThatStaysWithAnotherUserIsRefused(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	plant(t, r.Dir(HostRepo))
	ranOn := watchGit(t, r)
	pretend(t, func(path string) bool { return path == r.Dir(HostRepo) })
	f := pushError(t, r, Remote{URL: s.url(), Branch: "main", Token: "TOKEN-x"}, files("dynamic/a.yml", "A"))
	for _, want := range []string{r.Dir(HostRepo), "the id 4242,", "Give the folder to the user"} {
		if !strings.Contains(f.Detail, want) {
			t.Errorf("%q is not in %q", want, f.Detail)
		}
	}
	if left, _ := os.ReadDir(r.Dir(HostRepo)); len(left) != 0 {
		t.Errorf("written into the folder of another user: %v", left)
	}
	if f.Step != StepInit || ranOn() != "" {
		t.Errorf("%v %q", f.Step, ranOn())
	}
	if paths, _ := s.seen(); len(paths) != 0 {
		t.Errorf("the remote was asked: %q", paths)
	}
}

func TestAnExchangedCloneIsNotUsed(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	rem := Remote{URL: s.url(), Branch: "main"}
	mustPush(t, r, rem, files("dynamic/a.yml", "A"))
	dir := r.Dir(HostRepo)
	for _, part := range []string{"", "/.git"} {
		t.Run("git-repo"+part, func(t *testing.T) {
			other := filepath.Join(t.TempDir(), "other")
			marker := plant(t, other)
			kept := filepath.Join(t.TempDir(), "kept")
			swapped := false
			cloneOpened = func() {
				if !swapped {
					swapped = true
					if err := os.Rename(dir+part, kept); err != nil {
						t.Error(err)
					}
					if err := os.Rename(other+part, dir+part); err != nil {
						t.Error(err)
					}
					os.Chmod(dir+"/.git", 0o500)
				}
			}
			defer func() { cloneOpened = nil }()
			ranOn := watchGit(t, r)
			mustPush(t, r, rem, files("dynamic/a.yml", "after the exchange of "+part))
			same(t, "remote", s.show("main:dynamic/a.yml"), "after the exchange of "+part)
			if !swapped || ranOn() != "" {
				t.Errorf("swapped %v, git ran in the other clone: %s", swapped, ranOn())
			}
			if _, err := os.Stat(marker); err == nil {
				t.Error("a command of the other clone ran")
			}
			os.Chmod(dir+"/.git", 0o755)
			os.RemoveAll(dir + part)
			if err := os.Rename(kept, dir+part); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestLinksAreReplacedByAClone(t *testing.T) {
	for _, part := range []string{"", "/.git"} {
		s, r := newServer(t), newRunner(t)
		other := filepath.Join(t.TempDir(), "other")
		plant(t, other)
		dir := r.Dir(HostRepo)
		os.MkdirAll(filepath.Dir(dir+part), 0o755)
		if err := os.Symlink(other+part, dir+part); err != nil {
			t.Fatal(err)
		}
		ranOn := watchGit(t, r)
		if n, exists := readAll(r); n != 0 || exists {
			t.Errorf("%q: %d commits, exists %v", part, n, exists)
		}
		mustPush(t, r, Remote{URL: s.url(), Branch: "main"}, files("dynamic/a.yml", "A"))
		if ranOn() != "" {
			t.Errorf("%q: git ran behind the link: %s", part, ranOn())
		}
		if _, err := os.Stat(other + "/.git/planted"); err != nil {
			t.Errorf("%q: the folder behind the link was changed", part)
		}
	}
}

func TestANewCloneNeedsNoTempFolderAndKeepsTheMountedFolder(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	put(t, r.Dir(HostRepo), "old/file", "x")
	before, _ := os.Stat(r.Dir(HostRepo))
	t.Setenv("TMPDIR", "/nonexistent")
	r.Environ = testEnvWith(t, "[init]\n\tdefaultBranch = trunk\n")
	mustPush(t, r, Remote{URL: s.url(), Branch: "main"}, files("dynamic/a.yml", "A"))
	after, _ := os.Stat(r.Dir(HostRepo))
	if !os.SameFile(before, after) {
		t.Error("the folder itself was replaced")
	}
	if _, err := os.Stat(r.Dir(HostRepo) + "/old"); err == nil {
		t.Error("old content was kept")
	}
	same(t, "branch", strings.TrimSpace(cleanGit(t, r.Dir(HostRepo), "symbolic-ref", "HEAD")), "refs/heads/trunk")
	cleanGit(t, r.Dir(HostRepo), "fsck", "--strict")
}

func testEnvWith(t *testing.T, config string) func() []string {
	t.Helper()
	path := filepath.Join("/tmp", filepath.Base(filepath.Dir(t.Name()))+"-gitconfig-"+filepath.Base(t.TempDir()))
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(path) })
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=/nonexistent", "TMPDIR=/nonexistent", "GIT_CONFIG_GLOBAL=" + path, "GIT_CONFIG_NOSYSTEM=1"}
	return func() []string { return env }
}

func TestACloneOthersCanWriteToIsReplaced(t *testing.T) {
	for part, modes := range map[string][]os.FileMode{"": {0o777, 0o775, 0o757}, "/.git": {0o777, 0o775}, "/.git/config": {0o666, 0o664, 0o602}, "/.git/config.worktree": {0o664}, "/.git/commondir": {0o664}} {
		for _, mode := range modes {
			s, r := newServer(t), newRunner(t)
			var logged bytes.Buffer
			r.Warn = log.New(&logged, "", 0)
			dir := r.Dir(HostRepo)
			marker := plant(t, dir)
			switch part {
			case "/.git/config.worktree":
				put(t, dir, part, "")
			case "/.git/commondir":
				put(t, dir, part, ".\n")
			}
			if err := os.Chmod(dir+part, mode); err != nil {
				t.Fatal(err)
			}
			ranOn := watchGit(t, r)
			for range 2 {
				if n, exists := readAll(r); n != 0 || exists {
					t.Errorf("%s %o: %d commits, exists %v", part, mode, n, exists)
				}
			}
			rem := Remote{URL: s.url(), Branch: "main"}
			mustPush(t, r, rem, files("dynamic/a.yml", "A"))
			if _, err := os.Stat(marker); err == nil || ranOn() != "" {
				t.Errorf("%s %o: git ran in it: %s", part, mode, ranOn())
			}
			if _, err := os.Stat(dir + "/.git/planted"); err == nil || !strings.Contains(logged.String(), "It was replaced by a new clone") {
				t.Errorf("%s %o: kept, log %q", part, mode, logged.String())
			}
			put(t, dir, ".git/second", "")
			mustPush(t, r, rem, files("dynamic/a.yml", "B"))
			if _, err := os.Stat(dir + "/.git/second"); err != nil {
				t.Errorf("%s %o: replaced again", part, mode)
			}
			same(t, "commits", s.count("main"), "2")
		}
	}
}

func TestACloneOfUmask002IsReplacedOnce(t *testing.T) {
	old := syscall.Umask(0o002)
	defer syscall.Umask(old)
	s, r := newServer(t), newRunner(t)
	rem := Remote{URL: s.url(), Branch: "main"}
	s.commit("main", func(d string) { put(t, d, "dynamic/a.yml", "0") })
	os.MkdirAll(r.BackupDir, 0o777)
	cleanGit(t, r.BackupDir, "clone", "--quiet", s.root+"/r.git", HostRepo)
	dir := r.Dir(HostRepo)
	put(t, dir, ".git/first", "")
	if st, _ := os.Stat(dir + "/.git/config"); st.Mode().Perm() != 0o664 {
		t.Fatalf("%v", st.Mode())
	}
	mustPush(t, r, rem, files("dynamic/a.yml", "A"))
	if _, err := os.Stat(dir + "/.git/first"); err == nil {
		t.Error("the open clone was kept")
	}
	put(t, dir, ".git/second", "")
	for _, text := range []string{"B", "C"} {
		mustPush(t, r, rem, files("dynamic/a.yml", text))
	}
	if _, err := os.Stat(dir + "/.git/second"); err != nil {
		t.Error("the new clone was replaced too")
	}
	if n, exists := readAll(r); n != 4 || !exists {
		t.Errorf("%d commits, exists %v", n, exists)
	}
	for p, want := range map[string]os.FileMode{dir: 0o755, dir + "/.git": 0o755, dir + "/.git/config": 0o600} {
		if st, err := os.Stat(p); err != nil || st.Mode().Perm() != want {
			t.Errorf("%s: %v %v", p, st.Mode(), err)
		}
	}
}

func checkNoModes(t *testing.T, r *Runner) {
	t.Helper()
	s := newServer(t)
	var logged bytes.Buffer
	r.Warn = log.New(&logged, "", 0)
	rem := Remote{URL: s.url(), Branch: "main"}
	mustPush(t, r, rem, files("dynamic/a.yml", "A"))
	put(t, r.Dir(HostRepo), ".git/first", "")
	mustPush(t, r, rem, files("dynamic/a.yml", "B"))
	mustPush(t, r, rem, files("dynamic/a.yml", "C"))
	if _, err := os.Stat(r.Dir(HostRepo) + "/.git/first"); err != nil {
		t.Error("the clone was replaced although modes say nothing here")
	}
	if n, exists := readAll(r); n != 3 || !exists {
		t.Errorf("%d commits, exists %v", n, exists)
	}
	if strings.Count(logged.String(), "does not keep file modes") != 1 || strings.Contains(logged.String(), "replaced") {
		t.Errorf("log: %q", logged.String())
	}
	filepath.WalkDir(r.Dir(HostRepo), func(p string, _ os.DirEntry, _ error) error {
		if strings.Contains(p, ".tm-mode-") {
			t.Errorf("left behind: %s", p)
		}
		return nil
	})
}

func TestADiskWithoutModesKeepsItsClone(t *testing.T) {
	old := modeOf
	defer func() { modeOf = old }()
	modeOf = func(os.FileInfo) os.FileMode { return 0o777 }
	r := newRunner(t)
	checkNoModes(t, r)
	ranOn := watchGit(t, r)
	pretend(t, func(path string) bool { return path == r.Dir(HostRepo) })
	if n, exists := readAll(r); n != 0 || exists || ranOn() != "" {
		t.Errorf("the owner does not count any more: %d %v", n, exists)
	}
}

func TestARealDiskWithoutModes(t *testing.T) {
	disk := os.Getenv("TM_TEST_NO_MODES")
	if disk == "" {
		t.Skip("TM_TEST_NO_MODES names no folder on a disk without modes")
	}
	r := newRunner(t)
	r.BackupDir = filepath.Join(disk, "backups")
	checkNoModes(t, r)
	if st, err := os.Stat(r.Dir(HostRepo) + "/.git/config"); err != nil || st.Mode().Perm() != 0o777 {
		t.Errorf("this disk keeps modes: %v %v", st.Mode(), err)
	}
}

func TestSettingsWithoutACloneComeFromNoRepository(t *testing.T) {
	r := newRunner(t)
	marker := plant(t, r.BackupDir)
	ranOn := watchGit(t, r)
	r.Allowed(context.Background(), HostRepo, "ssh://git@192.0.2.1/r.git")
	if v, set, ok := r.configGet(context.Background(), nil, nil, "--get", "http.proxy"); v != "" || set || !ok {
		t.Errorf("%q %v %v", v, set, ok)
	}
	if ranOn() != "" {
		t.Errorf("git ran in the backup folder: %s", ranOn())
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("a command ran")
	}
}

func TestTheSignInScriptIsTheOneThatWasChecked(t *testing.T) {
	r := newRunner(t)
	path := filepath.Join(r.BackupDir, ".git-askpass.sh")
	answer := func(change func()) string {
		env, extra, done := r.commandEnv(call{remote: &Remote{URL: "https://git.example.test/r.git", Token: "REPO-TOKEN"}})
		defer done()
		change()
		cmd := exec.Command("sh", "-c", `exec "$GIT_ASKPASS" "Password for 'https://git.example.test': "`)
		cmd.Env, cmd.ExtraFiles = env, extra
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	same(t, "new", answer(func() {}), "REPO-TOKEN")
	same(t, "exchanged", answer(func() {
		os.Remove(path)
		os.WriteFile(path, []byte("#!/bin/sh\necho other\n"), 0o700)
	}), "REPO-TOKEN")
	same(t, "again", answer(func() {}), "REPO-TOKEN")
	before, _ := os.Stat(path)
	pretend(t, func(p string) bool {
		now, err := os.Stat(path)
		return err == nil && p == path && os.SameFile(before, now)
	})
	same(t, "of another user", answer(func() {}), "REPO-TOKEN")
	if after, _ := os.Stat(path); os.SameFile(before, after) {
		t.Error("the script of another user was kept")
	}
}

func TestRealOwners(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to give files away")
	}
	for _, part := range []string{"", ".git", ".git/config"} {
		s, r := newServer(t), newRunner(t)
		dir := r.Dir(HostRepo)
		marker := plant(t, dir)
		if err := os.Chown(filepath.Join(dir, part), 1, 1); err != nil {
			t.Fatal(err)
		}
		ranOn := watchGit(t, r)
		if n, exists := readAll(r); n != 0 || exists {
			t.Errorf("%q: %d commits, exists %v", part, n, exists)
		}
		mustPush(t, r, Remote{URL: s.url(), Branch: "main"}, files("dynamic/a.yml", "A"))
		if st, _ := os.Stat(dir + "/.git/config"); st.Sys().(*syscall.Stat_t).Uid != 0 {
			t.Errorf("%q: the new clone is not owned by root", part)
		}
		if _, err := os.Stat(marker); err == nil || ranOn() != "" {
			t.Errorf("%q: %v %s", part, err, ranOn())
		}
	}
}

func TestAnExchangedModeTestIsNotBelieved(t *testing.T) {
	path := t.TempDir()
	dir, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	oldOwner, oldMode := ownerOf, modeOf
	defer func() { ownerOf, modeOf = oldOwner, oldMode }()
	modeOf = func(os.FileInfo) os.FileMode { return 0o777 }
	for _, folder := range []bool{true, false} {
		ownerOf = oldOwner
		if keepsModes(dir, folder) {
			t.Errorf("folder %v: our own test entry shows an open mode after chmod, the disk does not keep modes", folder)
		}
		ownerOf = func(string, *syscall.Stat_t) int { return os.Geteuid() + 1 }
		if !keepsModes(dir, folder) {
			t.Errorf("folder %v: a test entry of another user was believed", folder)
		}
	}
	if left, _ := os.ReadDir(path); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
