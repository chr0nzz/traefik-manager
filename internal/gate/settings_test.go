package gate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/localetest"
)

func TestSettingsMatchPython(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Compiled []string `json:"compiled"`
		Cases    []struct {
			YAML        *string  `json:"yaml"`
			Invalid     bool     `json:"invalid_utf8"`
			OIDCEnv     string   `json:"oidc_env"`
			Auth        bool     `json:"auth_enabled"`
			OIDC        bool     `json:"oidc_enabled"`
			Epoch       int64    `json:"session_epoch"`
			MustChange  bool     `json:"must_change_password"`
			Setup       bool     `json:"setup_complete"`
			Hashes      []string `json:"api_key_hashes"`
			DefaultLang string   `json:"default_language"`
			Unusable    bool     `json:"unusable"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	cat := i18n.Load(localetest.Dir(t))
	for _, c := range v.Cases {
		blob := []byte("auth_enabled: false\n\xff\n")
		if c.YAML != nil {
			blob = []byte(*c.YAML)
		}
		name := "<invalid utf8>"
		if c.YAML != nil {
			name = *c.YAML
		}
		v1 := v1Read{Auth: c.Auth, OIDC: c.OIDC, Epoch: c.Epoch, MustChange: c.MustChange, Setup: c.Setup,
			Hashes: c.Hashes, Lang: c.DefaultLang, Fallback: c.Unusable}
		msgs := compareV1(blob, c.OIDCEnv, v1, cat)
		if onePartIsBroken(string(blob)) && !c.Unusable {
			if len(msgs) == 0 {
				t.Errorf("%q is equal now: %s", name, partDiffers)
			}
			continue
		}
		for _, msg := range msgs {
			t.Errorf("%q oidc=%q: %s", name, c.OIDCEnv, msg)
		}
	}
}

type v1Read struct {
	Auth, OIDC, MustChange, Setup, Fallback bool
	Epoch                                   int64
	Hashes                                  []string
	Lang                                    string
}

func compareV1(blob []byte, oidcEnv string, v1 v1Read, cat interface{ Normalize(string) string }) []string {
	env := map[string]string{"OIDC_ENABLED": oidcEnv}
	getenv := func(k string) string { return env[k] }
	s := parseSettings(blob, getenv)
	if s.Locked != nil {
		var out []string
		if !v1.Fallback {
			out = append(out, "v1 reads it, Go does not: "+s.Locked.Error())
		}
		s.Locked = nil
		if !reflect.DeepEqual(s, defaultSettings(getenv)) {
			out = append(out, "Go does not read it but does not use the safe values")
		}
		return out
	}
	if v1.Fallback {
		return []string{"v1 refuses it, Go reads it"}
	}
	var out []string
	got := []any{s.AuthEnabled, s.OIDCEnabled, s.SessionEpoch, s.MustChangePassword, s.SetupComplete,
		strings.Join(s.APIKeyHashes, "|"), cat.Normalize(s.DefaultLanguage)}
	want := []any{v1.Auth, v1.OIDC, v1.Epoch, v1.MustChange, v1.Setup, strings.Join(v1.Hashes, "|"), v1.Lang}
	for i := range got {
		if got[i] != want[i] {
			out = append(out, fmt.Sprintf("field %d: got %v want %v", i, got[i], want[i]))
		}
	}
	return out
}

func TestSettingsFileCache(t *testing.T) {
	p := filepath.Join(t.TempDir(), "manager.yml")
	f := &SettingsFile{Path: p, Getenv: func(string) string { return "" }}
	if s := f.Load(); !s.AuthEnabled {
		t.Fatal("missing file must use defaults")
	}
	os.WriteFile(p, []byte("auth_enabled: false\n"), 0o600)
	if f.Load().AuthEnabled {
		t.Fatal("not read")
	}
	os.WriteFile(p, []byte("auth_enabled: true\nsession_epoch: 2\n"), 0o600)
	if s := f.Load(); !s.AuthEnabled || s.SessionEpoch != 2 {
		t.Fatal("change not seen")
	}
}

func TestAFileThatCannotBeReadLocks(t *testing.T) {
	dir := t.TempDir()
	env := func(string) string { return "" }
	load := func(path string) Settings { return (&SettingsFile{Path: path, Getenv: env}).Load() }
	if s := load(filepath.Join(dir, "missing.yml")); s.Locked != nil || !s.AuthEnabled {
		t.Fatalf("missing file: %+v", s)
	}
	pipe, link, big := filepath.Join(dir, "pipe"), filepath.Join(dir, "link"), filepath.Join(dir, "big")
	syscall.Mkfifo(pipe, 0o600)
	os.Symlink(filepath.Join(dir, "gone"), link)
	os.WriteFile(big, bytes.Repeat([]byte("#"), 16<<20+1), 0o600)
	for _, path := range []string{dir, pipe, link, big, filepath.Join(big, "below-a-file")} {
		done := make(chan Settings, 1)
		go func() { done <- load(path) }()
		select {
		case s := <-done:
			if s.Locked == nil || !s.AuthEnabled {
				t.Errorf("%s: %+v", path, s)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: waits", path)
		}
	}
	if os.Getuid() != 0 {
		shut := filepath.Join(dir, "shut")
		os.Mkdir(shut, 0o700)
		os.WriteFile(filepath.Join(shut, "manager.yml"), []byte("auth_enabled: false\n"), 0o600)
		os.Chmod(shut, 0)
		defer os.Chmod(shut, 0o700)
		if s := load(filepath.Join(shut, "manager.yml")); s.Locked == nil || !s.AuthEnabled {
			t.Errorf("a folder without access: %+v", s)
		}
	}
	p := filepath.Join(dir, "manager.yml")
	f := &SettingsFile{Path: p, Getenv: env}
	for _, c := range []struct {
		yaml, locked string
		auth         bool
	}{
		{"auth_enabled: false\n", "", false},
		{"auth_enabled: false\nroute_check_interval: .inf\n", "route_check_interval: cannot convert float infinity to integer", true},
		{"auth_enabled: false\n? [a]\n: 1\n", "", false},
		{"auth_enabled: false # hand\tedited\n", "", false},
		{"auth_enabled: false\nx: !!str 1\n", "", false},
		{"auth_enabled: false\nx: !y 1\n", "line 2: a value that is not a valid !y", true},
		{"auth_enabled: true\nauth_enabled: false\n", "line 2: the key \"auth_enabled\" is given twice", true},
		{"auth_enabled: false\n- x\n", "line 2: ", true},
	} {
		os.WriteFile(p, []byte(c.yaml), 0o600)
		s := f.Load()
		got := ""
		if s.Locked != nil {
			got = s.Locked.Error()
		}
		if s.AuthEnabled != c.auth || !strings.HasPrefix(got, c.locked) || (got == "") != (c.locked == "") {
			t.Errorf("%q: auth %v, locked %q", c.yaml, s.AuthEnabled, got)
		}
	}
}

func TestAStoredHashThatIsNotASCIIFitsNoKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.yml")
	os.WriteFile(path, []byte("setup_complete: true\npassword_hash: x\napi_keys:\n  - {name: a, hash: 'sha256:ab١٢', preview: tm_a}\n"), 0o600)
	env := map[string]string{"SETTINGS_PATH": path}
	s := &seen{}
	g, err := New(Config{AppDir: dir, SecretKey: []byte(strings.Repeat("k", 64)), Getenv: func(k string) string { return env[k] },
		Handlers: everywhere(noting{s}), Rates: &auth.RateStore{ConfigDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		key  []string
		want int
	}{{nil, 401}, {[]string{"tm_x"}, 401}, {[]string{""}, 401}} {
		r := httptest.NewRequest("GET", "/api/routes", nil)
		if c.key != nil {
			r.Header["X-Api-Key"] = c.key
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("key %v: %d, want %d", c.key, w.Code, c.want)
		}
	}
	os.WriteFile(path, []byte("setup_complete: true\npassword_hash: x\napi_keys:\n  - {name: a, hash: 'sha256:ab١٢', preview: tm_a}\n"+
		"  - {name: b, hash: '"+auth.HashAPIKey("tm_x")+"', preview: tm_x}\n"), 0o600)
	later := httptest.NewRequest("GET", "/api/routes", nil)
	later.Header.Set("X-Api-Key", "tm_x")
	w := httptest.NewRecorder()
	if g.ServeHTTP(w, later); w.Code != 401 {
		t.Errorf("a key after the broken one: %d, want nobody let in", w.Code)
	}
	for _, hash := range []string{"sha256:ab12", "$2b$12$ab١٢"} {
		os.WriteFile(path, []byte("setup_complete: true\npassword_hash: x\napi_keys:\n  - {name: a, hash: '"+hash+"', preview: tm_a}\n"), 0o600)
		r := httptest.NewRequest("GET", "/api/routes", nil)
		r.Header.Set("X-Api-Key", "tm_x")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != 401 || s.called {
			t.Fatalf("%s: %d, a handler was asked %v", hash, w.Code, s.called)
		}
	}
}
