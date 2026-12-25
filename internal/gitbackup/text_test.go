package gitbackup

import (
	"strings"
	"testing"
)

func TestAPasswordWithASlashIsHiddenInGitTexts(t *testing.T) {
	for _, remote := range []string{"https://user:LONGpa/ssword@git.test/r.git", "https://user:/LONGpassword@git.test/r.git", " https://user:LONG?ssword@git.test "} {
		_, pass, _ := strings.Cut(strings.TrimSpace(remote)[len("https://"):], ":")
		pass = pass[:strings.LastIndexByte(pass, '@')]
		for _, text := range []string{"fatal: unable to access '" + strings.TrimSpace(remote) + "/'", "wrong " + pass, "user:" + pass} {
			if got := Redact(text, "", remote); strings.Contains(got, pass) || !strings.Contains(got, "***") {
				t.Errorf("%s: %s", remote, got)
			}
		}
	}
}
