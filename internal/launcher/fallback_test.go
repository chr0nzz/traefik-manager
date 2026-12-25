package launcher

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/policy"
)

var ruleVar = regexp.MustCompile(`<(?:(\w+):)?\w+>`)

func fallbackGate(t *testing.T, settings string) (http.Handler, map[string]gate.Handler, string) {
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
	t.Setenv("AUTH_ENABLED", "")
	t.Setenv("OIDC_ENABLED", "")
	t.Setenv("ADMIN_PASSWORD", "")
	logger := log.New(io.Discard, "", 0)
	parts := goHandlers(&Config{AppDir: root}, logger)
	key := strings.Repeat("k", 64)
	g, err := gate.New(gate.Config{AppDir: root, SecretKey: []byte(key), Getenv: os.Getenv,
		Handlers: parts.handlers, Rates: parts.rates})
	if err != nil {
		t.Fatal(err)
	}
	cookie, err := auth.NewSessionCodec([]byte(key)).Encode(auth.Session{"authenticated": true, "epoch": 0,
		"last_active": float64(time.Now().Unix()), "csrf_token": strings.Repeat("c", 64)}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return g, parts.handlers, cookie
}

func goServed(t *testing.T, g http.Handler, handlers map[string]gate.Handler, cookie string) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, p := range policy.Default().All() {
		if _, ok := handlers[p.Endpoint]; !ok {
			continue
		}
		path := ruleVar.ReplaceAllStringFunc(p.Rule, func(m string) string {
			switch {
			case strings.HasPrefix(m, "<int:"):
				return "1"
			case strings.HasPrefix(m, "<path:"):
				return "a/b"
			}
			return "x"
		})
		r := httptest.NewRequest(p.Method, "http://localhost"+path, strings.NewReader("{}"))
		r.RemoteAddr = "192.0.2.10:4242"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", strings.Repeat("c", 64))
		r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		out[p.Method+" "+p.Endpoint] = w.Code
	}
	return out
}

func TestSettingsNobodyCanReadAnswer503(t *testing.T) {
	for _, text := range []string{"setup_complete: true\npassword_hash: x\nroute_check_interval: .inf\n",
		"auth_enabled: false\nauth_enabled: false\n", "auth_enabled: false\nx: [\n", "- a\n"} {
		g, handlers, cookie := fallbackGate(t, text)
		got := goServed(t, g, handlers, cookie)
		if len(got) < len(handlers) {
			t.Fatalf("only %d of %d Go endpoints requested", len(got), len(handlers))
		}
		free := map[string]bool{"api_docs": true, "openapi_yaml": true, "api_health": true, "api_htpasswd": true, "api_digestauth": true,
			"api_client_ip_diagnostic": true, "static": true, "static_manifest": true, "login": true, "login_otp": true, "logout": true}
		for ep, code := range got {
			_, name, _ := strings.Cut(ep, " ")
			if name == "oidc_login" {
				if code != 302 {
					t.Errorf("%q: %s answered %d, not with the password form", text, ep, code)
				}
				continue
			}
			if (code == 503) == free[name] {
				t.Errorf("%q: %s answered %d", text, ep, code)
			}
		}
		for path, want := range map[string]int{"/setup": 503, "/force-change-password": 503, "/auth/oidc/callback": 503, "/auth/oidc/login": 302, "/login": 302, "/": 503} {
			r := httptest.NewRequest("GET", "http://localhost"+path, nil)
			r.RemoteAddr = "192.0.2.10:4242"
			r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
			w := httptest.NewRecorder()
			if g.ServeHTTP(w, r); w.Code != want {
				t.Errorf("%q: %s answers %d, want %d", text, path, w.Code, want)
			}
			if path == "/setup" && strings.Contains(w.Body.String(), "line ") {
				t.Errorf("a visitor sees the reason: %s", w.Body)
			}
		}
		for path, want := range map[string]int{"/api/routes": 401, "/": 302, "/login": 200} {
			r := httptest.NewRequest("GET", "http://localhost"+path, nil)
			r.RemoteAddr = "192.0.2.10:4242"
			w := httptest.NewRecorder()
			if g.ServeHTTP(w, r); w.Code != want || strings.Contains(w.Body.String(), "manager.yml") {
				t.Errorf("%q: a visitor gets %d on %s: %s", text, w.Code, path, w.Body)
			}
		}
	}
}

func TestReadableSettingsServeGoRoutes(t *testing.T) {
	g, handlers, cookie := fallbackGate(t, "setup_complete: true\npassword_hash: x\nroute_check_interval: 60\n")
	got := goServed(t, g, handlers, cookie)
	for _, ep := range []string{"GET api_configs", "GET api_manager_router_names", "GET api_get_settings"} {
		if got[ep] == 500 || got[ep] == 0 {
			t.Errorf("%s not answered by Go with readable settings: %d", ep, got[ep])
		}
	}
}
