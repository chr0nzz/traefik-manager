package agentstore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

func TestTheStartKeepsSecretsItCannotRead(t *testing.T) {
	b := newBox(t)
	b.seed(t, "a1", "a2")
	keyFile := filepath.Join(b.dir, auth.OTPKeyFile)
	right, _ := os.ReadFile(keyFile)
	os.WriteFile(keyFile, []byte(auth.GenerateFernetKey()), 0o600)
	list, err := b.Load()
	if err != nil {
		t.Fatal(err)
	}
	list = append(list, fullAgent("a3"))
	if err := b.Save(list); err != nil {
		t.Fatal(err)
	}
	stored := b.text(t)
	at := strings.LastIndex(stored, `"git_backup_token": "`) + len(`"git_backup_token": "`)
	end := at + strings.Index(stored[at:], `"`)
	os.WriteFile(b.Path, []byte(stored[:at]+"written-by-hand"+stored[end:]), 0o600)
	if sealed, err := b.Prepare(); !sealed || err != nil {
		t.Fatalf("%v %v", sealed, err)
	}
	if strings.Contains(b.text(t), "written-by-hand") {
		t.Fatal("still in clear")
	}
	if got, _ := b.Load(); got[2].Text("git_backup_token") != "written-by-hand" {
		t.Fatalf("the new secret is %q", got[2].Text("git_backup_token"))
	}
	os.WriteFile(keyFile, right, 0o600)
	got, err := b.Load()
	if err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"a1", "a2"} {
		for _, f := range SecretFields {
			if got[i].Text(f) != fullAgent(id).Text(f) {
				t.Errorf("%s %s is %q", id, f, got[i].Text(f))
			}
		}
	}
}
