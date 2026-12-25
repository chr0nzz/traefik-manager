package notify

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func unreadableStore(t *testing.T, content string) *Store {
	dir := t.TempDir()
	st := &Store{Path: filepath.Join(dir, "notifications.yml"), Now: func() time.Time { return time.Unix(1766100000, 0) }}
	if content != "" {
		if err := os.WriteFile(st.Path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func kept(t *testing.T, st *Store) []string {
	m, _ := filepath.Glob(st.Path + ".corrupt-*")
	return m
}

func TestUnreadableNotificationsKeptLikeV1(t *testing.T) {
	for _, src := range []string{"5\n", "just text\n", "\xff\xfe- x\n"} {
		st := unreadableStore(t, src)
		if !st.Add("success", Plain("Route web created"), "config", false) {
			t.Fatalf("%q: add refused", src)
		}
		k := kept(t, st)
		if len(k) != 1 {
			t.Fatalf("%q: kept %v", src, k)
		}
		if b, _ := os.ReadFile(k[0]); string(b) != src {
			t.Fatalf("%q: kept file holds %q", src, b)
		}
		if b, _ := os.ReadFile(st.Path); len(st.List()) != 1 {
			t.Fatalf("%q: new file %q", src, b)
		}
	}
}

func TestBrokenNotificationsAreKeptAndHistoryGoesOn(t *testing.T) {
	for _, src := range []string{"- {a: [\n", "- &x a\n- *y\n", "[{msg: m, name: ? x}]\n", "{\"items\": [", "- a: \x01\n"} {
		st := unreadableStore(t, src)
		if !st.Add("success", Plain("Route web created"), "config", false) {
			t.Fatalf("%q: add refused", src)
		}
		k := kept(t, st)
		if len(k) != 1 {
			t.Fatalf("%q: kept %v", src, k)
		}
		if b, _ := os.ReadFile(k[0]); string(b) != src {
			t.Fatalf("%q: kept file holds %q", src, b)
		}
		if l := st.List(); len(l) != 1 {
			t.Fatalf("%q: %v", src, l)
		}
	}
}

func TestNotificationsWithoutReadPermissionStay(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any file")
	}
	st := unreadableStore(t, "- {msg: old}\n")
	os.Chmod(st.Path, 0)
	if st.Add("success", Plain("Route web created"), "config", false) || st.Clear() == nil || st.Convert() != nil {
		t.Fatal("wrote over a file without read permission")
	}
	os.Chmod(st.Path, 0o644)
	if b, _ := os.ReadFile(st.Path); string(b) != "- {msg: old}\n" || len(kept(t, st)) != 0 {
		t.Fatalf("file now %q, kept %v", b, kept(t, st))
	}
}

func corruptStem(st *Store) string {
	return fmt.Sprintf("%s.corrupt-%s-%d", st.Path, st.now().Format("20060102-150405"), os.Getpid())
}

func TestCorruptNameTaken(t *testing.T) {
	victim := filepath.Join(t.TempDir(), "victim")
	os.WriteFile(victim, []byte("other"), 0o644)
	gone := filepath.Join(filepath.Dir(victim), "gone")
	for name, c := range map[string]struct {
		place func(path string) error
		held  func(path string) bool
	}{
		"file": {func(p string) error { return os.WriteFile(p, []byte("earlier"), 0o600) },
			func(p string) bool { b, _ := os.ReadFile(p); return string(b) == "earlier" }},
		"link": {func(p string) error { return os.Symlink(victim, p) },
			func(p string) bool {
				b, _ := os.ReadFile(victim)
				l, _ := os.Readlink(p)
				return string(b) == "other" && l == victim
			}},
		"dangling link": {func(p string) error { return os.Symlink(gone, p) },
			func(p string) bool {
				_, err := os.Lstat(gone)
				l, _ := os.Readlink(p)
				return os.IsNotExist(err) && l == gone
			}},
	} {
		t.Run(name, func(t *testing.T) {
			st := unreadableStore(t, "- {a: [\n")
			stem := corruptStem(st)
			if err := c.place(stem); err != nil {
				t.Fatal(err)
			}
			if !st.Add("success", Plain("x"), "config", false) {
				t.Fatal("add refused")
			}
			if !c.held(stem) {
				t.Fatal("the earlier file was replaced")
			}
			if b, _ := os.ReadFile(stem + "-1"); string(b) != "- {a: [\n" {
				t.Fatalf("next name holds %q", b)
			}
		})
	}
}

func TestBindMountedNotificationsAreCopiedAside(t *testing.T) {
	renameFile = func(string, string) error { return &os.LinkError{Op: "rename", Err: syscall.EBUSY} }
	defer func() { renameFile = os.Rename }()
	st := unreadableStore(t, "- {a: [\n")
	if l := st.List(); len(l) != 0 {
		t.Fatalf("%v", l)
	}
	st.List()
	k := kept(t, st)
	if len(k) != 1 {
		t.Fatalf("kept %v", k)
	}
	if b, _ := os.ReadFile(k[0]); string(b) != "- {a: [\n" {
		t.Fatalf("copy holds %q", b)
	}
	if !st.Add("success", Plain("x"), "config", false) || len(st.List()) != 1 {
		t.Fatal("history did not go on")
	}
}

func TestFailedMoveAsideKeepsFileAndNoPlaceholder(t *testing.T) {
	st := unreadableStore(t, "")
	if err := os.Mkdir(st.Path, 0o755); err != nil {
		t.Fatal(err)
	}
	st.keepUnreadable()
	if !st.stuck || len(kept(t, st)) != 0 {
		t.Fatalf("stuck %v, kept %v", st.stuck, kept(t, st))
	}
	if err := st.writeFile(nil, 1); err == nil {
		t.Fatal("wrote after a failed move aside")
	}
}

func TestRealBindMount(t *testing.T) {
	if p := os.Getenv("TM_BIND_TARGET"); p != "" {
		st := &Store{Path: p}
		if err := st.Convert(); err != nil {
			t.Fatal(err)
		}
		if !st.Add("info", Plain("next"), "config", false) || len(st.List()) != 2 {
			t.Fatalf("%v", st.List())
		}
		return
	}
	dir := t.TempDir()
	src, target := filepath.Join(dir, "src"), filepath.Join(dir, "notifications.yml")
	os.WriteFile(src, []byte("- {msg: old}\n"), 0o644)
	os.WriteFile(target, nil, 0o644)
	if exec.Command("unshare", "-Urm", "mount", "--bind", src, target).Run() != nil {
		t.Skip("no user namespaces here")
	}
	cmd := exec.Command("unshare", "-Urm", "sh", "-c", `mount --bind "$1" "$2" && exec timeout 20 "$3" -test.run 'TestRealBindMount$'`, "sh", src, target, os.Args[0])
	cmd.Env = append(os.Environ(), "TM_BIND_TARGET="+target)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v (124 is a hang)\n%s", err, out)
	}
	if b, _ := os.ReadFile(src); !json.Valid(b) {
		t.Fatalf("mounted file holds %q", b)
	}
}
