package routesapi

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

const helpKey = "tm_help_key_0123456789abcdef"

type helpGate struct {
	g        *gate.Gate
	dir      string
	cfg      string
	settings string
	env      map[string]string
	api      *API
}

func newHelpGate(t *testing.T, extraSettings string, info *log.Logger) *helpGate {
	t.Helper()
	return newWrappedGate(t, extraSettings, info, nil)
}

func newWrappedGate(t *testing.T, extraSettings string, info *log.Logger, wrap func(h *helpGate, m map[string]gate.Handler)) *helpGate {
	t.Helper()
	h := &helpGate{dir: t.TempDir()}
	h.cfg = filepath.Join(h.dir, "dynamic.yml")
	os.WriteFile(h.cfg, []byte("http:\n  routers:\n    base: {rule: Host(`b`), service: s}\n  services:\n    s:\n      loadBalancer:\n        servers:\n          - url: http://s\n"), 0o644)
	sum := sha256.Sum256([]byte(helpKey))
	h.settings = filepath.Join(h.dir, "manager.yml")
	os.WriteFile(h.settings, []byte("setup_complete: true\nauth_enabled: true\npassword_hash: '$2b$04$UVymuUNyLo8EqbQuNqOVfOTcHlV0mmSsRgppGGOnSS08bB1kHDKBS'\n"+
		"session_epoch: 2\napi_keys:\n- {id: k1, name: help, hash: 'sha256:"+hex.EncodeToString(sum[:])+"', preview: tm_help...cdef, created_at: '2025-12-01 10:00'}\n"+extraSettings), 0o600)
	h.env = map[string]string{"SETTINGS_PATH": h.settings, "CONFIG_PATHS": h.cfg, "BACKUP_DIR": filepath.Join(h.dir, "backups"),
		"SECRET_KEY": "help-secret-key-0123456789abcdef0123", "OTP_ENCRYPTION_KEY": "H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E="}
	lookup := func(k string) (string, bool) { v, ok := h.env[k]; return v, ok }
	getenv := func(k string) string { return h.env[k] }
	store := &settings.Store{Path: h.settings, Env: lookup, Secrets: &auth.Secrets{ConfigDir: h.dir, Getenv: getenv}}
	h.api = &API{Settings: store, Lookup: lookup, AppDir: h.dir, Now: steppingClock()}
	handlers := h.api.Handlers()
	if wrap != nil {
		wrap(h, handlers)
	}
	g, err := gate.New(gate.Config{AppDir: h.dir, SecretKey: []byte(h.env["SECRET_KEY"]), Getenv: getenv, LocaleDir: viewtest.LocaleDir(t),
		Handlers: handlers, Rates: &auth.RateStore{ConfigDir: h.dir}, Info: info})
	if err != nil {
		t.Fatal(err)
	}
	h.g = g
	return h
}

func (h *helpGate) do(method, path, body string, header map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:4242"
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set("X-Api-Key", helpKey)
	for k, v := range header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.g.ServeHTTP(w, r)
	return w
}
