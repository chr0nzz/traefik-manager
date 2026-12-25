package authapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"golang.org/x/crypto/bcrypt"
)

type oneAnswer string

func (a oneAnswer) Get(_ context.Context, target string) (*reach.Response, error) {
	return &reach.Response{Status: 200, URL: target, Body: []byte(a)}, nil
}

type anyName struct{}

func (anyName) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("10.0.0.9")}, nil
}

type oidcSite struct {
	path string
	g    http.Handler
	key  []byte
}

func newOIDCSite(t *testing.T, more, discovery string) *oidcSite {
	t.Helper()
	dir := t.TempDir()
	hash, _ := bcrypt.GenerateFromPassword([]byte("Right-Pass-1"), 4)
	s := &oidcSite{path: filepath.Join(dir, "manager.yml"), key: []byte(strings.Repeat("k", 40))}
	os.WriteFile(s.path, []byte("setup_complete: true\nauth_enabled: true\npassword_hash: "+string(hash)+"\n"+more), 0o600)
	getenv := func(k string) string { return map[string]string{"SETTINGS_PATH": s.path}[k] }
	loc := localeDir(t)
	store := &settings.Store{Path: s.path, Env: func(string) (string, bool) { return "", false }, Secrets: &auth.Secrets{ConfigDir: dir, Getenv: getenv}, Catalogs: i18n.Load(loc)}
	api := &API{Settings: store, Random: CryptoRandom{}, Reach: &reach.Client{Getter: oneAnswer(discovery), Resolver: anyName{}}}
	g, err := gate.New(gate.Config{AppDir: dir, SecretKey: s.key, Getenv: getenv, LocaleDir: loc, Handlers: api.Handlers(), Rates: &auth.RateStore{ConfigDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	s.g = g
	return s
}

func (s *oidcSite) ask(method, path, body string) (int, string) {
	cookie, _ := auth.NewSessionCodec(s.key).Encode(auth.Session{"authenticated": true, "epoch": int64(0), "last_active": float64(time.Now().Unix()), "csrf_token": "tok"}, time.Now())
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-CSRF-Token", "tok")
	r.AddCookie(&http.Cookie{Name: "session", Value: cookie})
	w := httptest.NewRecorder()
	s.g.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func TestTheTestButtonNamesPlainAddresses(t *testing.T) {
	const plain = `,"token_endpoint":"http://id.test/token"`
	const refused = `"error":"The provider uses https, but names http addresses: token_endpoint.`
	for _, c := range []struct {
		name, stored, more, sent string
		want, not                string
	}{
		{"https only", "", `,"token_endpoint":"https://id.test/token"`, "", `"ok":true`, "names http"},
		{"plain", "", plain, "", refused, `"ok":true`},
		{"the box is on, not saved yet", "", plain, `,"allow_http":true`, `"ok":true`, "names http"},
		{"saved as on", "oidc_allow_http: true\n", plain, "", `"ok":true`, "names http"},
		{"saved as on, the box is off", "oidc_allow_http: true\n", plain, `,"allow_http":false`, refused, `"ok":true`},
	} {
		s := newOIDCSite(t, c.stored, `{"issuer":"https://id.test"`+c.more+`}`)
		if code, body := s.ask("POST", "/api/auth/oidc/test", `{"provider_url":"https://id.test"`+c.sent+`}`); code != 200 || !strings.Contains(body, c.want) || strings.Contains(body, c.not) {
			t.Errorf("%s: %d %s", c.name, code, body)
		}
	}
}

func TestAllowingPlainAddressesIsASignInChange(t *testing.T) {
	const same = `{"oidc_enabled":true,"oidc_provider_url":"https://id.test","oidc_client_id":"tm","oidc_allowed_emails":"a@b.test"`
	const confirmed = `,"confirm_password":"Right-Pass-1"}`
	s := newOIDCSite(t, "oidc_enabled: true\noidc_provider_url: https://id.test\noidc_client_id: tm\noidc_allowed_emails: a@b.test\n", "{}")
	for _, c := range []struct {
		name, sent string
		code       int
		shown      bool
		file       string
	}{
		{"nothing new", same + `}`, 200, false, ""},
		{"off is not written", same + `,"oidc_allow_http":false}`, 200, false, ""},
		{"on without a confirmation", same + `,"oidc_allow_http":true}`, 403, false, ""},
		{"on", same + `,"oidc_allow_http":true` + confirmed, 200, true, `"oidc_allow_http": true`},
		{"a client that does not know it", same + `}`, 200, true, `"oidc_allow_http": true`},
		{"off without a confirmation", same + `,"oidc_allow_http":false}`, 403, true, `"oidc_allow_http": true`},
		{"off", same + `,"oidc_allow_http":false` + confirmed, 200, false, `"oidc_allow_http": false`},
	} {
		if code, body := s.ask("POST", "/api/auth/oidc", c.sent); code != c.code {
			t.Errorf("%s: %d %s", c.name, code, body)
		}
		if _, body := s.ask("GET", "/api/auth/oidc", ""); strings.Contains(body, `"oidc_allow_http":true`) != c.shown {
			t.Errorf("%s: %s", c.name, body)
		}
		file, _ := os.ReadFile(s.path)
		if got := strings.Contains(string(file), "oidc_allow_http"); got != (c.file != "") || !strings.Contains(string(file), c.file) {
			t.Errorf("%s: the file\n%s", c.name, file)
		}
	}
}
