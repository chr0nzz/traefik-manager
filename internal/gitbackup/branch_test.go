package gitbackup

import (
	"os/exec"
	"strings"
	"testing"
)

func TestAnExactBranchIsUsedAsWrittenOrRefused(t *testing.T) {
	for _, name := range []string{"main", "agents/one", "backup+1", "a@b", "a#b", "ü", "@", "-x", ".x", "x.", "a..b", "a b", "a:b", "a~b", "a^b", "a?b", "a*b", "a[b", `a\b`, "a@{b", "a//b", "/a", "a/", "a/.b", "a.lock", "a.lock/b", "a\x01b", "a\x7fb", "refs/heads/x"} {
		ref, ok := Remote{Branch: name, ExactBranch: true}.ref()
		valid := exec.Command("git", "check-ref-format", "--branch", name).Run() == nil
		if name == "@" {
			valid = false
		}
		if ok != valid {
			t.Errorf("%q: ok %v, git says %v", name, ok, valid)
		}
		if want := "refs/heads/" + strings.TrimPrefix(name, "refs/heads/"); ok && ref != want {
			t.Errorf("%q: %q", name, ref)
		}
	}
	if ref, _ := (Remote{Branch: "a+b"}).ref(); ref != "refs/heads/ab" {
		t.Errorf("without ExactBranch the host rule stays, got %q", ref)
	}
}

func TestPushToAnExactBranch(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	mustPush(t, r, Remote{URL: s.url(), Branch: "backup+1", ExactBranch: true}, files("dynamic/a.yml", "a: 1\n"))
	same(t, "files", s.list("backup+1"), "100644 dynamic/a.yml")
	if f := pushError(t, r, Remote{URL: s.url(), Branch: "x:refs/heads/main", ExactBranch: true}, files("dynamic/a.yml", "a: 2\n")); f.Reason != BadBranch {
		t.Errorf("%+v", f)
	}
}
