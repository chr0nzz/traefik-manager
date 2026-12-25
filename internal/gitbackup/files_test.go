package gitbackup

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestReadGivesExactPlainFilesOfACommit(t *testing.T) {
	r := newRunner(t)
	dir := r.Dir(HostRepo)
	os.MkdirAll(dir, 0o755)
	cleanGit(t, dir, "init", "--quiet", "-b", "main")
	put(t, dir, "dynamic/a.yml", "a: 1\r\n\n")
	put(t, dir, "dynamic/bad.yml", "\xff\n")
	put(t, dir, "dynamic/empty.yml", "")
	put(t, dir, "dynamic/run.yml", "x")
	put(t, dir, "secret.yml", "s")
	os.Chmod(dir+"/dynamic/run.yml", 0o755)
	os.Symlink("/etc/passwd", dir+"/dynamic/link.yml")
	commit := func() string {
		cleanGit(t, dir, "add", "-A")
		cleanGit(t, dir, "commit", "--quiet", "-m", "x")
		return strings.TrimSpace(cleanGit(t, dir, "rev-parse", "HEAD"))
	}
	sha := commit()
	dynamic := func(path string) bool { return strings.HasPrefix(path, DynamicDir+"/") }
	for _, id := range []string{sha, sha[:7]} {
		got, err := r.Read(context.Background(), HostRepo, id, dynamic)
		if err != nil || len(got) != 4 {
			t.Fatalf("%v %q", err, got)
		}
		for name, want := range map[string]string{"a.yml": "a: 1\r\n\n", "bad.yml": "\xff\n", "empty.yml": "", "run.yml": "x"} {
			same(t, name, string(got["dynamic/"+name]), want)
		}
	}
	tree := strings.TrimSpace(cleanGit(t, dir, "rev-parse", "HEAD^{tree}"))
	for _, id := range []string{tree, "0123abcd", "HEAD", "main", "--all", ""} {
		if _, err := r.Read(context.Background(), HostRepo, id, dynamic); !errors.Is(err, ErrNoCommit) {
			t.Errorf("%q: %v", id, err)
		}
	}
	if _, err := r.Read(context.Background(), AgentRepo("nope"), sha, dynamic); !errors.Is(err, ErrNoCommit) {
		t.Errorf("no clone: %v", err)
	}
	put(t, dir, "dynamic/a.yml", strings.Repeat("a", maxReadFile+1))
	big := commit()
	if _, err := r.Read(context.Background(), HostRepo, big, dynamic); err == nil || !strings.Contains(err.Error(), "dynamic/a.yml is too large") {
		t.Errorf("big file: %v", err)
	}
	if got, err := r.Read(context.Background(), HostRepo, big, func(p string) bool { return p == "dynamic/run.yml" }); err != nil || len(got) != 1 {
		t.Errorf("a big file nobody asked for: %v %q", err, got)
	}
}
