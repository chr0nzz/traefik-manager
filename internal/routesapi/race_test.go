package routesapi

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func v1Python(t *testing.T) string {
	t.Helper()
	p, skip, err := findV1Python(os.Getenv("TM_PYTHON"))
	if err != nil {
		t.Fatal(err)
	}
	if skip {
		t.Skip("no Python with the v1 requirements (set TM_PYTHON)")
	}
	return p
}

func usableV1Python(c string) (string, bool) {
	p, err := exec.LookPath(c)
	if err != nil {
		return "", false
	}
	return p, exec.Command(p, "-c", "import ruamel.yaml, flask_babel").Run() == nil
}

func findV1Python(set string) (string, bool, error) {
	if set != "" {
		p, ok := usableV1Python(set)
		if !ok {
			return "", false, fmt.Errorf("TM_PYTHON=%s cannot run v1 (missing or without its requirements)", set)
		}
		return p, false, nil
	}
	for _, c := range []string{filepath.Join(os.Getenv("HOME"), ".venvs", "traefik-manager", "bin", "python"), "python3"} {
		if p, ok := usableV1Python(c); ok {
			return p, false, nil
		}
	}
	return "", true, nil
}

func TestRawSaveAndV1EditsShareTheLock(t *testing.T) {
	py := v1Python(t)
	dir := t.TempDir()
	cfg := filepath.Join(dir, "dynamic.yml")
	os.WriteFile(cfg, []byte("http:\n  routers:\n    base: {rule: Host(`b`), service: s}\n  services:\n    s:\n      loadBalancer:\n        servers:\n          - url: http://s\n"), 0o644)
	const key = "tm_race_key_0123456789abcdef"
	sum := sha256.Sum256([]byte(key))
	settingsPath := filepath.Join(dir, "manager.yml")
	os.WriteFile(settingsPath, []byte("setup_complete: true\nauth_enabled: true\npassword_hash: '$2b$04$UVymuUNyLo8EqbQuNqOVfOTcHlV0mmSsRgppGGOnSS08bB1kHDKBS'\n"+
		"session_epoch: 2\napi_keys:\n- {id: k1, name: race, hash: 'sha256:"+hex.EncodeToString(sum[:])+"', preview: tm_race...cdef, created_at: '2025-12-01 10:00'}\n"), 0o600)
	env := map[string]string{"SETTINGS_PATH": settingsPath, "CONFIG_PATHS": cfg, "BACKUP_DIR": filepath.Join(dir, "backups"),
		"SECRET_KEY": "race-secret-key-0123456789abcdef0123", "OTP_ENCRYPTION_KEY": "H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E="}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	getenv := func(k string) string { return env[k] }
	store := &settings.Store{Path: settingsPath, Env: lookup, Secrets: &auth.Secrets{ConfigDir: dir, Getenv: getenv}}
	g, err := gate.New(gate.Config{AppDir: dir, SecretKey: []byte(env["SECRET_KEY"]), Getenv: getenv, LocaleDir: viewtest.LocaleDir(t),
		Handlers: (&API{Settings: store, Lookup: lookup, AppDir: dir, Now: steppingClock()}).Handlers(), Rates: &auth.RateStore{ConfigDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	const n = 40
	cmd := exec.Command(py, "-I", filepath.Join("testdata", "race_v1.py"), cfg, fmt.Sprint(n))
	cmd.Env = append(os.Environ(), "SETTINGS_PATH="+settingsPath, "CONFIG_PATHS="+cfg, "BACKUP_DIR="+env["BACKUP_DIR"],
		"SECRET_KEY="+env["SECRET_KEY"], "GIT_CONFIG_GLOBAL="+filepath.Join(dir, "gitconfig"))
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	lines := bufio.NewScanner(stdout)
	if !lines.Scan() || lines.Text() != "ready" {
		t.Fatalf("v1 helper did not start: %q", lines.Text())
	}
	fmt.Fprintln(stdin, "go")
	deadline := time.Now().Add(60 * time.Second)
	for i := range n {
		body := fmt.Sprintf(`{"content": "http:\n  routers:\n    go%d: {rule: Host(`+"`g%d`"+`), service: s}\n"}`, i, i)
		r := httptest.NewRequest("POST", fmt.Sprintf("http://localhost/api/routes/dynamic.yml::go%d/raw", i), strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:4242"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Api-Key", key)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("go%d: %d %s", i, w.Code, w.Body.String())
		}
		if time.Now().After(deadline) {
			t.Fatal("too slow")
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("v1 helper: %v", err)
	}
	p, err := routes.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	http := p.Display.M["http"].(*routes.Dict).M["routers"].(*routes.Dict)
	var lost []string
	for i := range n {
		for _, name := range []string{fmt.Sprintf("go%d", i), fmt.Sprintf("py%d", i)} {
			if !http.Has(name) {
				lost = append(lost, name)
			}
		}
	}
	if !http.Has("base") || len(lost) > 0 {
		t.Fatalf("lost updates: %v", lost)
	}
}

func steppingClock() func() time.Time {
	var mu sync.Mutex
	at := time.Date(2025, 12, 18, 0, 0, 0, 0, time.UTC)
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		at = at.Add(time.Second)
		return at
	}
}

func TestUnusableTMPythonFails(t *testing.T) {
	for _, set := range []string{filepath.Join(t.TempDir(), "nope"), "/bin/false"} {
		if _, skip, err := findV1Python(set); err == nil || skip {
			t.Errorf("TM_PYTHON=%s: skip %v err %v, want an error", set, skip, err)
		}
	}
}
