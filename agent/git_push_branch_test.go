package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheBackupBranchDoesNotDependOnTheGitDefault(t *testing.T) {
	src := t.TempDir()
	git := func(dir string, args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	remote := filepath.Join(t.TempDir(), "r.git")
	git(src, "init", "-q", "--bare", remote)
	git(src, "init", "-q", "-b", "master")
	git(src, "remote", "add", "origin", remote)
	git(src, "-c", "user.name=t", "-c", "user.email=t@localhost", "commit", "-q", "--allow-empty", "-m", "one")
	for _, branch := range []string{"main", "backup/edge"} {
		git(src, append([]string{"push"}, pushTarget(branch)...)...)
		if got := git(remote, "rev-parse", "refs/heads/"+branch); got != git(src, "rev-parse", "HEAD") {
			t.Errorf("%s holds %s", branch, got)
		}
	}
}
