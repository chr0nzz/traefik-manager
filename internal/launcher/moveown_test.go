package launcher

import (
	"bytes"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/settings"
)

const movedSettings = "domains: [a.test]\npassword_hash: $2b$12$abcdefghijklmnopqrstuv\nsetup_complete: true\n"

func lay(t *testing.T, dir, name, text string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func content(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func moveIn(dir string, logs io.Writer) string {
	moveAll(settings.DefaultIn(dir), NewLevelLogger(logs, "INFO"))
	return settings.DefaultIn(dir)
}

func TestTheUpdateMovesTheOwnFiles(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "manager.yml", movedSettings)
	for _, name := range settings.OwnNames {
		lay(t, dir, name+".yml", "x: "+name+"\n")
	}
	lay(t, dir, "notifications.yml.next_id", "42")
	var logs bytes.Buffer
	path := moveIn(dir, &logs)
	if path != filepath.Join(dir, "manager.json") || content(t, path) != movedSettings || content(t, filepath.Join(dir, "manager.yml")) != movedSettings {
		t.Fatalf("%s\n%s", path, logs.String())
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	for _, name := range settings.OwnNames {
		if got := settings.OwnFile(path, name); got != filepath.Join(dir, name+".json") || content(t, got) != "x: "+name+"\n" {
			t.Errorf("%s: %s", name, got)
		}
	}
	if got := content(t, filepath.Join(dir, "notifications.json.next_id")); got != "42" {
		t.Errorf("counter %q", got)
	}
	if settings.DefaultIn(dir) != path {
		t.Error("the next start would use another file")
	}
}

func TestTheMovedFileWins(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "manager.json", `{"domains": ["new.test"]}`)
	old := lay(t, dir, "manager.yml", "domains: [old.test]\n")
	os.Chtimes(filepath.Join(dir, "manager.json"), time.Now(), time.Now().Add(-time.Hour))
	var logs bytes.Buffer
	if path := moveIn(dir, &logs); !strings.Contains(content(t, path), "new.test") {
		t.Fatal(path)
	}
	if !strings.Contains(logs.String(), "is not read") || !strings.Contains(content(t, old), "old.test") {
		t.Error(logs.String())
	}
}

func TestANewInstallUsesJSON(t *testing.T) {
	dir := t.TempDir()
	if path := moveIn(dir, io.Discard); path != filepath.Join(dir, "manager.json") || settings.OwnFile(path, "agents") != filepath.Join(dir, "agents.json") {
		t.Error(path)
	}
}

func TestWhatStaysWhereItIs(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, dir string){
		"broken": func(t *testing.T, dir string) { lay(t, dir, "manager.yml", "a: [\n") },
		"empty":  func(t *testing.T, dir string) { lay(t, dir, "manager.yml", "") },
		"link": func(t *testing.T, dir string) {
			os.Symlink(lay(t, t.TempDir(), "m.yml", movedSettings), filepath.Join(dir, "manager.yml"))
		},
		"a quote in a name": func(t *testing.T, dir string) { lay(t, dir, "manager.yml", movedSettings+"\"oidc_enabled: true\n") },
		"read-only folder": func(t *testing.T, dir string) {
			if os.Geteuid() == 0 {
				t.Skip("root writes everywhere")
			}
			lay(t, dir, "manager.yml", movedSettings)
			os.Chmod(dir, 0o500)
			t.Cleanup(func() { os.Chmod(dir, 0o700) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			setup(t, dir)
			if path := moveIn(dir, io.Discard); path != filepath.Join(dir, "manager.yml") {
				t.Error(path)
			}
			if _, err := os.Lstat(filepath.Join(dir, "manager.json")); err == nil {
				t.Error("manager.json was written")
			}
		})
	}
}

func TestPlainSecretsAreNotLeftInTheOldFiles(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "manager.yml", movedSettings+"oidc_client_secret: plain-one\n")
	lay(t, dir, "agents.yml", "agents:\n- id: a1\n  name: edge\n  url: http://10.0.0.1:8090\n  api_key: plain-two\n")
	var logs bytes.Buffer
	moveIn(dir, &logs)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if b, err := os.ReadFile(filepath.Join(dir, e.Name())); err == nil && (bytes.Contains(b, []byte("plain-one")) || bytes.Contains(b, []byte("plain-two"))) {
			t.Errorf("%s holds a secret in plain text\n%s", e.Name(), logs.String())
		}
	}
	for _, name := range []string{"manager.json", "agents.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Error(err)
		}
	}
}

func TestAPathThatIsSetIsNeverMoved(t *testing.T) {
	dir := t.TempDir()
	path := lay(t, dir, "manager.yml", movedSettings)
	lay(t, dir, "agents.yml", "agents: []\n")
	t.Setenv("SETTINGS_PATH", path)
	moveOwnFiles(&Config{AppDir: dir}, log.New(io.Discard, "", 0))
	left, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(left) > 0 || settings.OwnFile(path, "agents") != filepath.Join(dir, "agents.yml") {
		t.Error(left)
	}
}

func TestTheMoveKeepsTheOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	dir := t.TempDir()
	os.Chown(lay(t, dir, "manager.yml", movedSettings), 1234, 1235)
	st, err := os.Stat(moveIn(dir, io.Discard))
	if err != nil {
		t.Fatal(err)
	}
	if own := st.Sys().(*syscall.Stat_t); own.Uid != 1234 || own.Gid != 1235 {
		t.Errorf("owner %d:%d", own.Uid, own.Gid)
	}
}

func TestAgentsStillInTheSettingsAreKept(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "manager.yml", movedSettings+"oidc_client_secret: plain-one\nagents:\n- id: a1\n  name: edge\n  url: http://10.0.0.1:8090\n  api_key: plain-two\n")
	var logs bytes.Buffer
	moveIn(dir, &logs)
	if got := content(t, filepath.Join(dir, "agents.json")); !strings.Contains(got, "10.0.0.1:8090") {
		t.Errorf("the agent is gone\n%s\n%s", got, logs.String())
	}
}

func TestSealedFilesAreReported(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "manager.yml", movedSettings+"oidc_client_secret: plain-one\n")
	lay(t, dir, "agents.yml", "agents:\n- id: a1\n  name: edge\n  url: http://10.0.0.1:8090\n  api_key: plain-two\n")
	if got := moveAll(settings.DefaultIn(dir), log.New(io.Discard, "", 0)); !slices.Equal(got, []string{"manager.yml", "agents.yml"}) {
		t.Error(got)
	}
	lay(t, t.TempDir(), "manager.yml", movedSettings)
	if got := moveAll(settings.DefaultIn(dir), log.New(io.Discard, "", 0)); len(got) != 0 {
		t.Errorf("told again: %v", got)
	}
}

func TestTheOldFilesAreForTheOwnerOnly(t *testing.T) {
	dir := t.TempDir()
	for range 2 {
		for name, text := range map[string]string{"manager.yml": movedSettings, "agents.yml": "agents: []\n"} {
			os.Chmod(lay(t, dir, name, text), 0o644)
		}
		moveIn(dir, io.Discard)
		for _, name := range []string{"manager.yml", "agents.yml", "manager.json", "agents.json"} {
			if st, err := os.Stat(filepath.Join(dir, name)); err != nil || st.Mode().Perm()&0o077 != 0 {
				t.Errorf("%s: %v %v", name, st.Mode(), err)
			}
		}
	}
}

func TestAnOldFileBesideASetPathIsNamed(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, "manager.yml", movedSettings)
	t.Setenv("SETTINGS_PATH", filepath.Join(dir, "manager.json"))
	var logs bytes.Buffer
	moveOwnFiles(&Config{AppDir: dir}, NewLevelLogger(&logs, "INFO"))
	if !strings.Contains(logs.String(), "is not read") {
		t.Error(logs.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "manager.json")); err == nil {
		t.Error("a path that is set was moved")
	}
}

func TestTheProgramMovesAtItsStart(t *testing.T) {
	b, err := os.ReadFile("run.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	decide, move, use := strings.Index(src, "DecideTrustedDefault("), strings.Index(src, "c.sealed = moveOwnFiles("), strings.Index(src, "parts := goHandlers(")
	if decide < 0 || move < decide || use < move {
		t.Errorf("trusted default %d, move %d, handlers %d", decide, move, use)
	}
}
