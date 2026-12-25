package gitbackup

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCredentialHelpersOfTheMachineAreNeverUsed(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	s.protect("operator", "HELPER-token")
	stored := filepath.Join(t.TempDir(), "git-credentials")
	host, _ := url.Parse(s.url())
	if err := os.WriteFile(stored, []byte("http://operator:HELPER-token@"+host.Host+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.Environ = testEnv(t, map[string]string{"@config": "[credential]\n\thelper = store --file " + stored + "\n"})
	pushError(t, r, Remote{URL: s.url(), Branch: "main"}, files("dynamic/a.yml", "A"))
	_, sent := s.seen()
	if len(sent) == 0 {
		t.Fatal("git never asked the server")
	}
	if got := strings.Join(sent, ""); got != "" {
		t.Fatalf("git sent a login of the machine: %s", got)
	}
	os.Remove(stored)
	mustPush(t, r, Remote{URL: s.url(), Branch: "main", Username: "operator", Token: "HELPER-token"}, files("dynamic/a.yml", "A"))
	if b, _ := os.ReadFile(stored); len(b) != 0 {
		t.Fatalf("the token was saved outside Traefik Manager: %s", b)
	}
}
