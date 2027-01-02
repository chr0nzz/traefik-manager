package agentstore

import (
	"bytes"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type box struct {
	*Store
	dir  string
	env  map[string]string
	logs *bytes.Buffer
}

func newBox(t *testing.T) *box {
	t.Helper()
	b := &box{dir: t.TempDir(), env: map[string]string{}, logs: &bytes.Buffer{}}
	lg := log.New(b.logs, "", 0)
	secrets := &auth.Secrets{ConfigDir: b.dir, Getenv: func(k string) string { return b.env[k] }, Logger: lg}
	b.Store = Open(filepath.Join(b.dir, "manager.yml"), secrets, lg, lg)
	return b
}

func fullAgent(id string) Agent {
	return New(yamlrt.Map{{Key: "id", Value: id}, {Key: "name", Value: "n-" + id}, {Key: "url", Value: "http://" + id},
		{Key: "api_key", Value: "key-" + id}, {Key: "crowdsec_api_key", Value: "cs-" + id},
		{Key: "crowdsec_machine_password", Value: "pw-" + id}, {Key: "git_backup_token", Value: "git-" + id}})
}

func (b *box) seed(t *testing.T, ids ...string) {
	t.Helper()
	var list []Agent
	for _, id := range ids {
		list = append(list, fullAgent(id))
	}
	if err := b.Save(list); err != nil {
		t.Fatal(err)
	}
}

func (b *box) text(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(b.Path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

func TestSecretsAreEncryptedAndTheFileIsPrivate(t *testing.T) {
	b := newBox(t)
	b.seed(t, "a1", "a2")
	text := b.text(t)
	for _, plain := range []string{"key-a1", "cs-a1", "pw-a1", "git-a1", "key-a2"} {
		if strings.Contains(text, plain) {
			t.Errorf("%s stored in clear", plain)
		}
	}
	if m := mode(t, b.Path); m != 0o600 {
		t.Errorf("mode %o", m)
	}
	got, err := b.Load()
	if err != nil || len(got) != 2 || got[1].Text("api_key") != "key-a2" || got[0].Text("git_backup_token") != "git-a1" {
		t.Fatalf("%v %v", got, err)
	}
	os.Chmod(b.Path, 0o644)
	b.seed(t, "a1")
	if m := mode(t, b.Path); m != 0o600 {
		t.Errorf("a file others can read stays %o after a save", m)
	}
	os.Chmod(b.Path, 0o400)
	b.seed(t, "a1")
	if m := mode(t, b.Path); m != 0o400 {
		t.Errorf("a stricter mode became %o", m)
	}
}

func TestConversionKeepsAPrivateBackupWithoutPlainSecrets(t *testing.T) {
	for name, tc := range map[string]struct {
		mode, want os.FileMode
		secret     string
		sealed     bool
	}{
		"plain secret":      {0o644, 0o600, "hand-written", true},
		"encrypted secret":  {0o644, 0o600, "", false},
		"read only":         {0o400, 0o400, "", false},
		"plain, group read": {0o640, 0o600, "hand-written", true},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBox(t)
			secret := tc.secret
			if secret == "" {
				secret, _ = b.Secrets.Encrypt("kept")
			}
			old := "agents:\n- id: a1\n  name: x\n  url: http://a1\n  git_backup_token: '" + secret + "'\n  note: mine\n"
			os.WriteFile(b.Path, []byte(old), 0o600)
			os.Chmod(b.Path, tc.mode)
			sealed, err := b.Prepare()
			if err != nil || sealed != tc.sealed {
				t.Fatalf("sealed %v, %v", sealed, err)
			}
			kept, err := os.ReadFile(b.Path + ownfile.BackupSuffix)
			if err != nil || !strings.Contains(string(kept), "note: mine") {
				t.Fatalf("backup: %v\n%s", err, kept)
			}
			if tc.secret != "" && (bytes.Contains(kept, []byte(tc.secret)) || strings.Contains(b.text(t), tc.secret)) {
				t.Errorf("the plain secret is still on disk\n%s", kept)
			}
			if m := mode(t, b.Path+ownfile.BackupSuffix); m != tc.want {
				t.Errorf("backup mode %o, want %o", m, tc.want)
			}
			if m := mode(t, b.Path); m&0o077 != 0 {
				t.Errorf("mode %o", m)
			}
			got, err := b.Load()
			if err != nil || len(got) != 1 || (got[0].Text("git_backup_token") != "kept" && got[0].Text("git_backup_token") != "hand-written") {
				t.Fatalf("%v %v", got, err)
			}
			if again, err := b.Prepare(); again || err != nil {
				t.Errorf("second start: %v %v", again, err)
			}
			if _, err := os.Stat(b.Path + ownfile.BackupSuffix + "-1"); err == nil {
				t.Error("a second backup")
			}
			if strings.Contains(b.logs.String(), "hand-written") {
				t.Error("a secret in the log")
			}
		})
	}
}

func TestAPlainSecretInAJSONFileIsEncryptedAtTheStart(t *testing.T) {
	b := newBox(t)
	os.WriteFile(b.Path, []byte(`{"agents": [{"id": "a", "name": "n", "url": "u", "api_key": "typed-in"}]}`), 0o600)
	if sealed, err := b.Prepare(); !sealed || err != nil {
		t.Fatalf("%v %v", sealed, err)
	}
	if strings.Contains(b.text(t), "typed-in") {
		t.Fatal("still in clear")
	}
	if got, _ := b.Load(); got[0].Text("api_key") != "typed-in" {
		t.Fatal("secret lost")
	}
}

func TestUnreadableFilesAreNeverWrittenOver(t *testing.T) {
	for name, text := range map[string]string{
		"broken": "agents:\n  - id: a1\n   name: [\n", "text": "just text\n", "list": "- id: a1\n", "map": "agents:\n  a1: {name: x}\n",
		"bytes": "agents:\n- {id: a1, name: \xff, url: u}\n", "field": "agents:\n- {id: a1, name: n, url: u, provider_tabs_seen: 5}\n",
		"half json": `{"agents": [{"id": "a1", "name": "n"`,
	} {
		t.Run(name, func(t *testing.T) {
			b := newBox(t)
			os.WriteFile(b.Path, []byte(text), 0o600)
			_, err := b.Load()
			var r *RefusedError
			if !errors.As(err, &r) || r.File != "agents.yml" {
				t.Fatalf("load: %v", err)
			}
			if err := b.Save([]Agent{fullAgent("new")}); !errors.As(err, &r) {
				t.Fatalf("save: %v", err)
			}
			if _, err := b.Prepare(); !errors.As(err, &r) {
				t.Fatalf("start: %v", err)
			}
			if len(b.List()) != 0 || len(b.List()) != 0 {
				t.Fatal("agents listed")
			}
			if n := strings.Count(b.logs.String(), "Could not load agents.yml"); n != 1 {
				t.Errorf("logged %d times", n)
			}
			if b.text(t) != text {
				t.Fatal("the file changed")
			}
			left, _ := filepath.Glob(b.Path + "*")
			for _, p := range left {
				if p != b.Path && p != b.Path+".lock" {
					t.Errorf("left behind: %s", p)
				}
			}
		})
	}
}

func TestAFileWithoutReadPermissionIsKept(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	b := newBox(t)
	b.seed(t, "a1")
	before := b.text(t)
	os.Chmod(b.Path, 0)
	_, err := b.Load()
	serr := b.Save([]Agent{fullAgent("new")})
	os.Chmod(b.Path, 0o600)
	if err == nil || serr == nil || !strings.Contains(serr.Error(), "Permission denied") || b.text(t) != before {
		t.Fatalf("load %v, save %v", err, serr)
	}
}

func TestAWrongKeyLosesNoSecret(t *testing.T) {
	b := newBox(t)
	b.seed(t, "a1", "a2")
	stored := b.text(t)
	keyFile := filepath.Join(b.dir, auth.OTPKeyFile)
	right, _ := os.ReadFile(keyFile)
	for name, breakKey := range map[string]func(){
		"other":   func() { os.WriteFile(keyFile, []byte(auth.GenerateFernetKey()), 0o600) },
		"missing": func() { os.Remove(keyFile) },
	} {
		t.Run(name, func(t *testing.T) {
			os.WriteFile(b.Path, []byte(stored), 0o600)
			breakKey()
			list, err := b.Load()
			if err != nil || len(list) != 2 || list[0].Text("api_key") != "" || !list[0].HasSecret("api_key") {
				t.Fatalf("%v %v", list, err)
			}
			list[0].Set("name", "renamed")
			list[0].Set("crowdsec_api_key", "fresh")
			if err := b.Save(append(list, fullAgent("a3"))); err != nil {
				t.Fatal(err)
			}
			if got, _ := b.Load(); got[0].Text("crowdsec_api_key") != "fresh" || got[2].Text("api_key") != "key-a3" {
				t.Fatal("new secrets are not readable with the key in use")
			}
			os.WriteFile(keyFile, right, 0o600)
			got, err := b.Load()
			if err != nil || got[0].Text("name") != "renamed" {
				t.Fatalf("%v %v", got, err)
			}
			for _, f := range SecretFields {
				if got[1].Text(f) != fullAgent("a2").Text(f) {
					t.Errorf("a2 %s is %q", f, got[1].Text(f))
				}
				if f != "crowdsec_api_key" && got[0].Text(f) != fullAgent("a1").Text(f) {
					t.Errorf("a1 %s is %q", f, got[0].Text(f))
				}
			}
		})
	}
}

func TestAKeyThatCannotBeUsedRefusesTheSave(t *testing.T) {
	b := newBox(t)
	b.seed(t, "a1")
	before := b.text(t)
	b.env["OTP_ENCRYPTION_KEY"] = "not-a-key"
	list, err := b.Load()
	if err != nil {
		t.Fatal(err)
	}
	err = b.Save(append(list, fullAgent("a2")))
	var r *RefusedError
	if !errors.As(err, &r) || r.File != "OTP_ENCRYPTION_KEY" || strings.Contains(err.Error(), "not-a-key") || b.text(t) != before {
		t.Fatalf("%v", err)
	}
}

func TestEntriesThatAreNoAgentSurviveASave(t *testing.T) {
	b := newBox(t)
	os.WriteFile(b.Path, []byte("agents:\n- {id: a1, name: n, url: http://a}\n- {id: half, name: no url yet, api_key: k}\n- note\n"), 0o600)
	list, err := b.Load()
	if err != nil || len(list) != 1 {
		t.Fatalf("%v %v", list, err)
	}
	if err := b.Save(list); err != nil {
		t.Fatal(err)
	}
	if text := b.text(t); !strings.Contains(text, `"half"`) || !strings.Contains(text, `"note"`) {
		t.Fatalf("lost\n%s", text)
	}
}

func TestParallelChangesKeepEveryAgent(t *testing.T) {
	b := newBox(t)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock, ok := b.Lock()
			if !ok {
				t.Error("no lock")
				return
			}
			defer unlock()
			list, err := b.Load()
			if err == nil {
				err = b.Save(append(list, fullAgent("a"+string(rune('a'+i)))))
			}
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got, err := b.Load(); err != nil || len(got) != 20 {
		t.Fatalf("%d agents, %v", len(got), err)
	}
}

func TestLoadedAgentsAreCopies(t *testing.T) {
	b := newBox(t)
	b.seed(t, "a1")
	for range 3 {
		got, _ := b.Load()
		if got[0].Text("name") != "n-a1" {
			t.Fatal("a caller changed the cached list")
		}
		got[0].Set("name", "changed")
	}
}

func TestADamagedLinkSettingIsTheStrictOne(t *testing.T) {
	for text, want := range map[string]string{"require": LinkStrong, "allow": LinkAny, "REQUIRE": LinkStrong, "true": LinkStrong, "\"\"": LinkStrong, "": LinkStrong, "[allow]": LinkStrong} {
		b := newBox(t)
		os.WriteFile(b.Path, []byte("agents:\n- {id: a1, name: n, url: 'https://a'}\n- {id: a2, name: m, url: 'https://b', pq_link: "+text+"}\n"), 0o600)
		list, err := b.Load()
		if err != nil || len(list) != 2 || list[0].Get(Link) != nil || list[1].Text(Link) != want {
			t.Errorf("%q: %v %v", text, err, list)
		}
	}
}
