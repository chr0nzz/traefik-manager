package settings

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

const (
	wholeHash = "$2b$12$abcdefghijklmnopqrstuuwCU5LFOeVtix7Oo2eAZmt5yYzBovV2e"
	inUse     = "auth_enabled: true\npassword_hash: " + wholeHash + "\nsetup_complete: true\nsession_epoch: 12\notp_enabled: true\noidc_enabled: false\n"
)

func watched(t *testing.T, text string) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "manager.yml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return &Store{Path: path, Env: func(string) (string, bool) { return "", false }, Secrets: &auth.Secrets{ConfigDir: filepath.Dir(path)}, Watch: &Watch{}}, path
}

func TestSettingsLostWhileRunningAreLocked(t *testing.T) {
	only := "auth_enabled: false\npassword_hash: ''\nsetup_complete: true\notp_enabled: false\noidc_enabled: true\n"
	for _, c := range []struct {
		name, before, after, want string
	}{
		{"empty", inUse, "", "empty now"},
		{"only a comment", inUse, "# nothing\n", "empty now"},
		{"no password", inUse, strings.Replace(inUse, "password_hash: "+wholeHash+"\n", "", 1), "password_hash"},
		{"empty password", inUse, strings.Replace(inUse, wholeHash, "''", 1), "password_hash"},
		{"no setup_complete", inUse, strings.Replace(inUse, "setup_complete: true\n", "", 1), "setup_complete"},
		{"setup_complete off", inUse, strings.Replace(inUse, "setup_complete: true", "setup_complete: false", 1), "setup_complete"},
		{"no otp_enabled", inUse, strings.Replace(inUse, "otp_enabled: true\n", "", 1), "otp_enabled"},
		{"otp_enabled without a value", inUse, strings.Replace(inUse, "otp_enabled: true", "otp_enabled:", 1), "otp_enabled"},
		{"otp_enabled off", inUse, strings.Replace(inUse, "otp_enabled: true", "otp_enabled: false", 1), ""},
		{"another hash", inUse, strings.Replace(inUse, "$2b$12$abc", "$2b$12$xyz", 1), ""},
		{"no session_epoch by hand", inUse, strings.Replace(inUse, "session_epoch: 12\n", "", 1), ""},
		{"only the hash is left", strings.Replace(inUse, "otp_enabled: true", "otp_enabled: false", 1), "password_hash: " + wholeHash + "\n", "setup_complete"},
		{"cut epoch and a new line", strings.Replace(inUse, "otp_enabled: true", "otp_enabled: false", 1), inUse[:strings.Index(inUse, "12\n")+1] + "\n", "end of the file"},
		{"cut epoch", strings.Replace(inUse, "otp_enabled: true", "otp_enabled: false", 1), inUse[:strings.Index(inUse, "12\n")+1], "end of the file"},
		{"no newline at the end", inUse, strings.TrimSpace(inUse), ""},
		{"auth_enabled without a value", inUse, strings.Replace(inUse, "auth_enabled: true", "auth_enabled:", 1), "auth_enabled"},
		{"provider only, cut", only, strings.Replace(only, "oidc_enabled: true\n", "", 1), "oidc_enabled"},
		{"provider switched off", only, strings.Replace(only, "oidc_enabled: true", "oidc_enabled: false", 1), ""},
		{"finished setup without a password", "setup_complete: true\n", "domains: [a.test]\n", "setup_complete"},
		{"ADMIN_PASSWORD", "admin_password_fp: abc\nsetup_complete: false\n", "", "empty now"},
		{"nothing set up", "domains: [a.test]\n", "", ""},
	} {
		s, path := watched(t, c.before)
		if _, bad := s.LoadState(); bad != "" {
			t.Fatalf("%s: %s", c.name, bad)
		}
		os.WriteFile(path, []byte(c.after), 0o600)
		for range 2 {
			out, bad := s.LoadState()
			_, st := s.load()
			if (bad == "") != (c.want == "") || c.want != "" && !strings.Contains(st.reason.Error(), c.want) {
				t.Errorf("%s: %q %v, want %q", c.name, bad, st.reason, c.want)
			}
			if v, _ := out.Get("session_epoch"); c.want != "" && PyStr(v) != "0" {
				t.Errorf("%s: values of the damaged file are used", c.name)
			}
		}
		if c.want != "" {
			for name, write := range map[string]func() error{
				"Update": func() error { return s.Update(Changes{{Key: "cert_resolver", Value: "x"}}) },
				"Save":   func() error { return s.Save(Changes{{Key: "cert_resolver", Value: "x"}}) },
				"Bump":   func() error { _, err := s.BumpSessionEpoch(nil); return err },
			} {
				if err := write(); err == nil {
					t.Errorf("%s: %s wrote over the file", c.name, name)
				}
			}
			if now, _ := os.ReadFile(path); string(now) != c.after {
				t.Errorf("%s: the file changed", c.name)
			}
			again := &Store{Path: path, Env: s.Env, Secrets: s.Secrets, Watch: &Watch{}}
			if _, bad := again.LoadState(); bad != "" {
				t.Errorf("%s: a new start is locked: %s", c.name, bad)
			}
		}
		os.WriteFile(path, []byte(c.before), 0o600)
		if _, bad := s.LoadState(); bad != "" && c.want != "" {
			t.Errorf("%s: whole again, still locked: %s", c.name, bad)
		}
	}
}

func TestAMissingFileIsLockedOnlyAfterItWasUsed(t *testing.T) {
	s, path := watched(t, inUse)
	os.Remove(path)
	if _, bad := s.LoadState(); bad != "" {
		t.Fatalf("a first start is locked: %s", bad)
	}
	os.WriteFile(path, []byte(inUse), 0o600)
	s.LoadState()
	os.Remove(path)
	if _, bad := s.LoadState(); bad == "" {
		t.Fatal("a missing file is a first start")
	}
	if err := s.Update(Changes{{Key: "cert_resolver", Value: "x"}}); err == nil {
		t.Error("written")
	}
	if _, err := os.Lstat(path); err == nil {
		t.Error("the file is back")
	}
}

func TestWhatWasSavedCountsAtOnce(t *testing.T) {
	s, path := watched(t, "")
	if err := s.Update(Changes{{Key: "password_hash", Value: wholeHash}, {Key: "setup_complete", Value: true}}); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(path, nil, 0o600)
	if _, bad := s.LoadState(); bad == "" {
		t.Error("a file emptied right after the setup is a first start")
	}
}

type onWrite func()

func (f onWrite) Write(b []byte) (int, error) { f(); return len(b), nil }

func TestAReadFromBeforeAChangeIsNoLoss(t *testing.T) {
	s, path := watched(t, "traefik_api_url: ftp://x\n")
	other := &Store{Path: path, Env: s.Env, Secrets: s.Secrets, Watch: s.Watch}
	changed := false
	s.Warn = log.New(onWrite(func() {
		if !changed {
			changed = true
			os.WriteFile(path, []byte(inUse), 0o600)
			other.LoadState()
		}
	}), "", 0)
	var said strings.Builder
	s.Error = log.New(&said, "", 0)
	out, bad := s.LoadState()
	if said.Len() > 0 {
		t.Errorf("the first read is told: %s", &said)
	}
	if hash, _ := out.Get("password_hash"); !changed || bad != "" || hash != wholeHash {
		t.Errorf("changed %v, locked %q, hash %v", changed, bad, hash)
	}
}

func TestOneBrokenPartLocksAllOfThem(t *testing.T) {
	for text, whole := range map[string]bool{
		"auth_enabled: true\n---\npassword_hash: x\n":                 true,
		"password_hash: x\n---\nsession_epoch: 2\nsession_epoch: 3\n": false,
		"password_hash: x\n---\na: [\n":                               false,
		"a: [\n---\npassword_hash: x\n":                               false,
	} {
		if _, err := Document([]byte(text)); (err == nil) != whole {
			t.Errorf("%q: %v", text, err)
		}
	}
}

func TestACutJSONFileIsNeverRead(t *testing.T) {
	cuts := 0
	for n, fx := range fixtures(t) {
		s := jsonStore(t, content(t, fx))
		if done, err := s.Convert(); !done || err != nil {
			t.Fatal(done, err)
		}
		whole := []byte(content(t, s.Path))
		end := len(strings.TrimRight(string(whole), "\n"))
		for i := 1; i < end; i += 1 + min(n, 1)*(i%13) {
			if data, err := Document(whole[:i]); err == nil {
				t.Fatalf("%s: the first %d of %d bytes are read as %d settings", fx, i, len(whole), len(data))
			}
			cuts++
		}
		if _, err := Document(whole[:end]); err != nil {
			t.Error(err)
		}
	}
	t.Logf("%d cut files", cuts)
}

func TestTheConversionIsNoLoss(t *testing.T) {
	for _, before := range []string{inUse, "auth_enabled: false\npassword_hash: ''\nsetup_complete: true\noidc_enabled: true\n", "admin_password_fp: abc\nsetup_complete: false\n"} {
		s, path := watched(t, before)
		var said strings.Builder
		s.Error = log.New(&said, "", 0)
		s.LoadState()
		if done, err := s.Convert(); !done || err != nil {
			t.Fatal(done, err)
		}
		if _, bad := s.LoadState(); bad != "" || said.Len() > 0 {
			t.Errorf("%.30q: locked by the conversion: %s", before, bad)
		}
		os.WriteFile(path, []byte("{}\n"), 0o600)
		if _, bad := s.LoadState(); bad == "" {
			t.Errorf("%.30q: an emptied JSON file is a first start", before)
		}
		os.WriteFile(path, []byte(before), 0o600)
		if _, bad := s.LoadState(); bad != "" {
			t.Errorf("%.30q: the YAML file put back is locked: %s", before, bad)
		}
	}
}
