package launcher

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/confirm"
)

type againProvider struct {
	*httptest.Server
	key    *rsa.PrivateKey
	behind int64
}

func newAgainProvider(t *testing.T) *againProvider {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &againProvider{key: key}
	text := func(v any) string {
		raw, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	mux := http.NewServeMux()
	say := func(path string, v func(r *http.Request) any) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(v(r)) })
	}
	say("/.well-known/openid-configuration", func(*http.Request) any {
		return map[string]any{"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize", "token_endpoint": p.URL + "/token", "jwks_uri": p.URL + "/jwks"}
	})
	say("/jwks", func(*http.Request) any {
		return map[string]any{"keys": []any{map[string]any{"kty": "RSA", "kid": "k", "use": "sig", "e": "AQAB", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes())}}}
	})
	say("/token", func(r *http.Request) any {
		now := time.Now().Unix()
		signed := text(map[string]any{"alg": "RS256", "kid": "k"}) + "." + text(map[string]any{"iss": p.URL, "aud": "tm", "sub": "u", "email": "a@b.test", "email_verified": true,
			"iat": now, "exp": now + 300, "auth_time": now - p.behind, "nonce": r.FormValue("code")})
		sum := sha256.Sum256([]byte(signed))
		signature, _ := rsa.SignPKCS1v15(nil, key, crypto.SHA256, sum[:])
		return map[string]any{"access_token": "x", "id_token": signed + "." + base64.RawURLEncoding.EncodeToString(signature)}
	})
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Close)
	return p
}

type againBrowser struct {
	a      *wholeApp
	cookie string
}

func (b *againBrowser) ask(method, path, body string) *httptest.ResponseRecorder {
	b.a.t.Helper()
	r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
	r.RemoteAddr = "192.0.2.10:4242"
	r.Header.Set("X-Requested-With", "fetch")
	if method != "GET" {
		r.Header.Set("Content-Type", jsonType)
		r.Header.Set("X-CSRF-Token", b.session().Str("csrf_token"))
	}
	r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: b.cookie})
	w := httptest.NewRecorder()
	b.a.gate.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			b.cookie = c.Value
		}
	}
	return w
}

func (b *againBrowser) session() auth.Session {
	s, err := b.a.codec.Decode(b.cookie, time.Now())
	if err != nil {
		return auth.Session{}
	}
	return s
}

func (b *againBrowser) start(query string) url.Values {
	b.a.t.Helper()
	to, err := url.Parse(b.ask("GET", "/auth/oidc/login"+query, "").Header().Get("Location"))
	if err != nil || to.Path != "/authorize" {
		b.a.t.Fatalf("sent to %v, %v\n%s", to, err, b.a.logs.String())
	}
	return url.Values{"state": {to.Query().Get("state")}, "code": {to.Query().Get("nonce")}}
}

func (b *againBrowser) finish(q url.Values) string {
	to := b.ask("GET", "/auth/oidc/callback?"+q.Encode(), "").Header().Get("Location")
	b.ask("GET", "/", "")
	return to
}

var guarded = map[string]struct{ method, path, body string }{
	"otp_disable":      {"POST", "/api/auth/otp/disable", `{}`},
	"otp_replace":      {"POST", "/api/auth/otp/setup", `{}`},
	"auth_disable":     {"POST", "/api/auth/toggle", `{"auth_enabled": false}`},
	"apikey_create":    {"POST", "/api/auth/apikey/generate", `{"device_name": "phone"}`},
	"agent_create":     {"POST", "/api/agents", `{"name": "second", "url": "http://127.0.0.1:1"}`},
	"agent_delete":     {"DELETE", "/api/agents/a1", `{}`},
	"agent_rotate_key": {"POST", "/api/agents/a1/rotate-key", `{}`},
	"agent_key_create": {"POST", "/api/agents/proxy/a1/keys", `{"name": "phone"}`},
	"oidc_change":      {"POST", "/api/auth/oidc", ""},
}

func TestOnlyAFinishedSignInConfirmsAnAction(t *testing.T) {
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", jsonType)
		w.Write([]byte(`{"ok": true}`))
	}))
	defer agent.Close()
	p := newAgainProvider(t)
	provider := "oidc_enabled: true\noidc_provider_url: '" + p.URL + "'\noidc_client_id: tm\noidc_client_secret: s\noidc_allowed_emails: a@b.test\n"
	states := []struct {
		name  string
		allow bool
		reach func(b *againBrowser)
	}{
		{"signed in", false, func(b *againBrowser) {}},
		{"started", false, func(b *againBrowser) { b.start("?reauth=1") }},
		{"started twice", false, func(b *againBrowser) { b.start("?reauth=1"); b.start("?reauth=1") }},
		{"finished", true, func(b *againBrowser) { b.finish(b.start("?reauth=1")) }},
		{"finished, then started again", false, func(b *againBrowser) { b.finish(b.start("?reauth=1")); b.start("?reauth=1") }},
		{"finished, then a plain start", false, func(b *againBrowser) { b.finish(b.start("?reauth=1")); b.start("") }},
		{"finished, then a silent start", false, func(b *againBrowser) { b.finish(b.start("?reauth=1")); b.start("?silent=1") }},
		{"finished, then a wrong callback", false, func(b *againBrowser) {
			b.finish(b.start("?reauth=1"))
			b.finish(url.Values{"state": {"x"}, "code": {"x"}})
		}},
		{"refused by auth_time", false, func(b *againBrowser) {
			p.behind = 3600
			defer func() { p.behind = 0 }()
			if to := b.finish(b.start("?reauth=1")); to != "/login" {
				b.a.t.Errorf("a sign-in of an hour ago leads to %q", to)
			}
		}},
		{"refused by the provider", false, func(b *againBrowser) {
			q := b.start("?reauth=1")
			b.finish(url.Values{"state": q["state"], "error": {"access_denied"}})
		}},
		{"another window finished a plain one", false, func(b *againBrowser) { b.start("?reauth=1"); b.finish(b.start("")) }},
		{"the first of two windows", false, func(b *againBrowser) { first := b.start("?reauth=1"); b.start(""); b.finish(first) }},
	}
	for action, g := range guarded {
		if action != confirm.ReplaceOTP && !strings.Contains(strings.Join(confirm.Actions, " "), action) {
			t.Fatalf("%s is no action", action)
		}
		for _, s := range states {
			a := newWholeApp(t, agent.URL, nil)
			a.files["manager.yml"] += provider + "otp_enabled: true\notp_secret: JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP\n"
			a.restore()
			b := &againBrowser{a: a}
			b.finish(b.start(""))
			if b.session().Str("auth_method") != "oidc" {
				t.Fatalf("no sign-in\n%s", a.logs.String())
			}
			s.reach(b)
			body := g.body
			if action == "oidc_change" {
				body = `{"oidc_enabled": true, "oidc_provider_url": "` + p.URL + `", "oidc_client_id": "tm", "oidc_allowed_emails": "other@b.test"}`
			}
			w := b.ask(g.method, g.path, body)
			asked := strings.Contains(w.Body.String(), `"confirm_required"`)
			if s.allow && (w.Code >= 300 || asked) || !s.allow && (w.Code != 403 || !asked) {
				t.Errorf("%s, %s: %d %.200s", action, s.name, w.Code, w.Body)
			}
		}
	}
	if len(guarded) != len(confirm.Actions)+1 {
		t.Errorf("%d actions tried, there are %d", len(guarded), len(confirm.Actions)+1)
	}
}

func TestASessionFromBeforeConfirmsNothing(t *testing.T) {
	a := newWholeApp(t, "http://127.0.0.1:1", nil)
	a.files["manager.yml"] += "oidc_enabled: true\n"
	a.restore()
	now := time.Now()
	for name, mark := range map[string]any{"a start": now.Unix(), "a text": "true", "a list": []any{true}} {
		b := &againBrowser{a: a, cookie: a.cookie(auth.Session{"authenticated": true, "epoch": 3, "last_active": float64(now.Unix()), "csrf_token": "tok", "auth_method": "oidc",
			"login_time": now.Add(-time.Minute).UTC().Format("2006-01-02T15:04:05.000000-07:00"), confirm.SignedInAgain: mark})}
		if w := b.ask("POST", "/api/auth/apikey/generate", `{"device_name": "phone"}`); w.Code != 403 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
}
