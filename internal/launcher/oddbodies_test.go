package launcher

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/policy"
)

func handOffFront(t *testing.T, settings string) (*httptest.Server, string, *bytes.Buffer) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.yml")
	os.WriteFile(path, []byte(settings), 0o600)
	os.WriteFile(filepath.Join(dir, "dynamic.yml"), []byte("http:\n  routers: {}\n"), 0o600)
	t.Setenv("SETTINGS_PATH", path)
	t.Setenv("CONFIG_PATHS", filepath.Join(dir, "dynamic.yml"))
	t.Setenv("TRAEFIK_API_URL", "http://traefik.invalid")
	for _, k := range []string{"AUTH_ENABLED", "OIDC_ENABLED", "ADMIN_PASSWORD", "TRUSTED_PROXIES", "BASE_PATH"} {
		t.Setenv(k, "")
	}
	var logs bytes.Buffer
	logger := log.New(&logs, "", 0)
	parts := goHandlers(&Config{AppDir: root}, logger)
	g, err := gate.New(gate.Config{AppDir: root, SecretKey: []byte(strings.Repeat("k", 64)), Getenv: os.Getenv,
		Info: logger, Warn: logger, Handlers: parts.handlers, Rates: parts.rates})
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(g)
	t.Cleanup(front.Close)
	return front, dir, &logs
}

func TestSetupAnswersOddBodies(t *testing.T) {
	front, _, _ := handOffFront(t, "setup_complete: false\nauth_enabled: true\notp_enabled: false\n")
	for _, path := range []string{"/setup", "/setup/test-crowdsec", "/setup/test-git", "/api/setup/test-connection"} {
		for _, body := range []string{"{}", strings.Repeat("b", 200<<10), "\xff", `{"csrf_token": "é"}`, `{"a": NaN}`} {
			for _, ctype := range []string{"application/json", "application/x-www-form-urlencoded", "multipart/form-data"} {
				req, _ := http.NewRequest("POST", front.URL+path, strings.NewReader(body))
				req.Header.Set("Content-Type", ctype)
				resp, err := http.DefaultTransport.RoundTrip(req)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode < 400 || resp.StatusCode >= 500 {
					t.Errorf("%s with %.12q as %s: %d", path, body, ctype, resp.StatusCode)
				}
			}
		}
	}
}

func TestOIDCAnswersOddBodies(t *testing.T) {
	t.Setenv("OIDC_ENABLED", "")
	for name, more := range map[string]string{"on": "oidc_enabled: true\noidc_provider_url: http://169.254.0.1\n", "off": "", "broken": "x: [\n"} {
		front, _, _ := handOffFront(t, "setup_complete: true\nauth_enabled: true\npassword_hash: x\notp_enabled: false\n"+more)
		for _, path := range []string{"/auth/oidc/login", "/auth/oidc/login?silent=1", "/auth/oidc/callback", "/auth/oidc/callback?code=%ff&state=%ff"} {
			for _, body := range []string{"", "x", strings.Repeat("b", 200<<10)} {
				req, _ := http.NewRequest("GET", front.URL+path, strings.NewReader(body))
				resp, err := http.DefaultTransport.RoundTrip(req)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != 302 && resp.StatusCode != 400 && resp.StatusCode != 503 && (resp.StatusCode != 413 || len(body) < 100<<10) {
					t.Errorf("%s: %s with %d bytes: %d", name, path, len(body), resp.StatusCode)
				}
			}
		}
	}
}

func TestEveryAddressHasAHandler(t *testing.T) {
	t.Setenv("SETTINGS_PATH", filepath.Join(t.TempDir(), "manager.yml"))
	parts := goHandlers(&Config{AppDir: t.TempDir()}, log.New(io.Discard, "", 0))
	known := map[string]bool{}
	for _, p := range policy.Default().All() {
		if known[p.Endpoint] = true; parts.handlers[p.Endpoint] == nil {
			t.Errorf("%s %s (%s) has no handler in Go", p.Method, p.Rule, p.Endpoint)
		}
	}
	for endpoint := range parts.handlers {
		if !known[endpoint] {
			t.Errorf("%s has a handler and no address", endpoint)
		}
	}
	if len(known) < 100 {
		t.Fatalf("only %d addresses", len(known))
	}
}
