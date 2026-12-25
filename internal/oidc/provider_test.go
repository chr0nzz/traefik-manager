package oidc

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/pages"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/signin"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

const (
	cookieKey    = "oidc-security-key-0123456789abcdef"
	clientSecret = "client-Secret-55-value"
	apiKey       = "tm_oidc_security_key"
	member       = "ada@example.com"
)

type claims map[string]any

func rsaKey(bits int) *rsa.PrivateKey {
	k, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		panic(err)
	}
	return k
}

var (
	providerKey = sync.OnceValue(func() *rsa.PrivateKey { return rsaKey(2048) })
	foreignKey  = sync.OnceValue(func() *rsa.PrivateKey { return rsaKey(2048) })
	curveKey    = sync.OnceValue(func() *ecdsa.PrivateKey {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			panic(err)
		}
		return k
	})
)

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func rsaJWK(k *rsa.PublicKey, kid string) claims {
	return claims{"kty": "RSA", "kid": kid, "use": "sig", "n": b64(k.N.Bytes()), "e": "AQAB"}
}

func signed(alg, kid string, key any, body any) string {
	header, _ := json.Marshal(claims{"alg": alg, "kid": kid, "typ": "JWT"})
	payload, _ := json.Marshal(body)
	message := b64(header) + "." + b64(payload)
	sum := sha256.Sum256([]byte(message))
	var signature []byte
	switch k := key.(type) {
	case *rsa.PrivateKey:
		if strings.HasPrefix(alg, "PS") {
			signature, _ = rsa.SignPSS(rand.Reader, k, crypto.SHA256, sum[:], &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
		} else {
			signature, _ = rsa.SignPKCS1v15(nil, k, crypto.SHA256, sum[:])
		}
	case *ecdsa.PrivateKey:
		r, s, _ := ecdsa.Sign(rand.Reader, k, sum[:])
		signature = append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	case []byte:
		mac := hmac.New(sha256.New, k)
		mac.Write([]byte(message))
		signature = mac.Sum(nil)
	}
	return message + "." + b64(signature)
}

type login struct{ nonce, challenge, back string }

type provider struct {
	*httptest.Server
	mu       sync.Mutex
	codes    map[string]login
	asked    map[string]int
	forms    []url.Values
	headers  []http.Header
	document func(d claims)
	token    func(c claims) string
	info     claims
	keys     []any
	replace  map[string]http.HandlerFunc
	now      func() time.Time
}

func newProvider(t *testing.T) *provider {
	p := &provider{now: time.Now, codes: map[string]login{}, asked: map[string]int{}, replace: map[string]http.HandlerFunc{}, keys: []any{rsaJWK(&providerKey().PublicKey, "k1")}}
	p.token = func(c claims) string { return signed("RS256", "k1", providerKey(), c) }
	p.Server = httptest.NewServer(p)
	t.Cleanup(func() { p.CloseClientConnections(); p.Close() })
	return p
}

func (p *provider) count(path string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asked[path]
}

func (p *provider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	p.mu.Lock()
	p.asked[r.URL.Path]++
	p.headers = append(p.headers, r.Header.Clone())
	if r.Method == http.MethodPost {
		p.forms = append(p.forms, r.PostForm)
	}
	h := p.replace[r.URL.Path]
	p.mu.Unlock()
	if h != nil {
		h(w, r)
		return
	}
	switch r.URL.Path {
	case DiscoveryPath:
		d := claims{"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize", "token_endpoint": p.URL + "/token", "userinfo_endpoint": p.URL + "/userinfo",
			"jwks_uri": p.URL + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256", "PS256", "ES256"}}
		if p.document != nil {
			p.document(d)
		}
		json.NewEncoder(w).Encode(d)
	case "/jwks":
		p.mu.Lock()
		defer p.mu.Unlock()
		json.NewEncoder(w).Encode(claims{"keys": p.keys})
	case "/userinfo":
		json.NewEncoder(w).Encode(p.info)
	case "/token":
		p.mu.Lock()
		at, ok := p.codes[r.PostForm.Get("code")]
		delete(p.codes, r.PostForm.Get("code"))
		p.mu.Unlock()
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !ok || b64(sum[:]) != at.challenge || r.PostForm.Get("redirect_uri") != at.back || r.PostForm.Get("client_secret") != clientSecret {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(claims{"error": "invalid_grant", "error_description": "The code is <b>not</b> valid"})
			return
		}
		now := p.now().Unix()
		body := claims{"iss": p.URL, "aud": "tm", "sub": "u1", "iat": now, "exp": now + 300, "nonce": at.nonce, "email": member, "email_verified": true, "name": "Ada"}
		json.NewEncoder(w).Encode(claims{"access_token": "access-Token-77", "id_token": p.token(body)})
	default:
		http.NotFound(w, r)
	}
}

func (p *provider) approve(t *testing.T, address string) url.Values {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil || !strings.HasPrefix(address, p.URL+"/authorize?") {
		t.Fatalf("sent to %q, not to the provider: %v", address, err)
	}
	q := u.Query()
	if q.Get("state") == "" || q.Get("nonce") == "" || q.Get("code_challenge_method") != "S256" || q.Get("response_type") != "code" || q.Has("code_verifier") {
		t.Fatalf("authorization request %v", q)
	}
	code := "code-" + rand.Text()
	p.mu.Lock()
	p.codes[code] = login{q.Get("nonce"), q.Get("code_challenge"), q.Get("redirect_uri")}
	p.mu.Unlock()
	return url.Values{"code": {code}, "state": {q.Get("state")}}
}

type site struct {
	t     *testing.T
	dir   string
	gate  *gate.Gate
	api   *API
	store *settings.Store
	logs  lockedBuffer
	ahead atomic.Int64
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type realRandom struct{}

func (realRandom) TokenURLSafe(int) string { return rand.Text() + rand.Text() }
func (realRandom) TokenHex(int) string     { return rand.Text() }

func (s *site) now() time.Time { return time.Now().Add(time.Duration(s.ahead.Load())) }

const base = "setup_complete: true\nauth_enabled: true\npassword_hash: x\nsession_epoch: 2\notp_enabled: false\n"

func openSite(t *testing.T, yaml string, env map[string]string) *site {
	t.Helper()
	s := &site{t: t, dir: t.TempDir()}
	path := filepath.Join(s.dir, "manager.yml")
	os.WriteFile(path, []byte(yaml), 0o600)
	all := map[string]string{"SETTINGS_PATH": path, "SECRET_KEY": cookieKey, "OTP_ENCRYPTION_KEY": "H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E="}
	for k, v := range env {
		all[k] = v
	}
	getenv := func(k string) string { return all[k] }
	lookup := func(k string) (string, bool) { v, ok := all[k]; return v, ok }
	l := log.New(&s.logs, "", 0)
	loc := viewtest.LocaleDir(t)
	cats := i18n.Load(loc)
	s.store = &settings.Store{Path: path, Env: lookup, Secrets: &auth.Secrets{ConfigDir: s.dir, Getenv: getenv, Logger: l}, Catalogs: cats, Info: l, Warn: l, Error: l}
	sessions := &signin.Sessions{Settings: s.store, Notify: &notify.Store{Path: filepath.Join(s.dir, "notifications.yml"), Settings: s.store, Catalogs: cats, Info: l, Warn: l, Now: s.now}}
	s.api = &API{Sessions: sessions, Random: realRandom{}, Reach: reach.NewClient(func(string) string { return "" })}
	handlers := s.api.Handlers()
	page := &pages.Pages{Random: realRandom{}, AssetVersion: "1"}
	for k, h := range (&signin.API{Sessions: sessions, Pages: page, Random: realRandom{}, Failures: &ratelimit.Failures{Lookup: lookup}}).Handlers() {
		handlers[k] = h
	}
	g, err := gate.New(gate.Config{AppDir: s.dir, SecretKey: []byte(cookieKey), Getenv: getenv, LocaleDir: loc, Info: l, Warn: l, Error: l, Now: s.now, Handlers: handlers,
		Rates: &auth.RateStore{ConfigDir: s.dir, Logger: l, Now: s.now}})
	if err != nil {
		t.Fatal(err)
	}
	s.gate = g
	return s
}

func settingsWith(providerURL, more string) string {
	out := base + "oidc_enabled: true\noidc_provider_url: " + providerURL + "\noidc_client_id: tm\noidc_client_secret: " + clientSecret + "\n"
	if !strings.Contains(more, "oidc_allowed_") {
		out += "oidc_allowed_emails: " + member + "\n"
	}
	return out + more
}

func newSite(t *testing.T, p *provider, more string, env map[string]string) *site {
	s := openSite(t, settingsWith(p.URL, more), env)
	p.now = s.now
	return s
}

type browser struct {
	s       *site
	cookie  string
	session auth.Session
	header  map[string]string
}

func (s *site) browser() *browser { return &browser{s: s, session: auth.Session{}} }

func (b *browser) with(sess auth.Session) *browser {
	v, err := auth.NewSessionCodec([]byte(cookieKey)).Encode(sess, b.s.now())
	if err != nil {
		b.s.t.Fatal(err)
	}
	b.cookie, b.session = v, sess
	return b
}

func (b *browser) copy() *browser { c := *b; return &c }

func (b *browser) get(path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "http://tm.test"+path, nil)
	r.RemoteAddr = "203.0.113.1:1000"
	for k, v := range b.header {
		if k == "Host" {
			r.Host = v
		}
		r.Header.Set(k, v)
	}
	if b.cookie != "" {
		r.AddCookie(&http.Cookie{Name: "session", Value: b.cookie})
	}
	w := httptest.NewRecorder()
	b.s.gate.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		b.cookie, b.session = c.Value, auth.Session{}
		if s, err := auth.NewSessionCodec([]byte(cookieKey)).Decode(c.Value, b.s.now()); err == nil {
			b.session = s
		}
	}
	return w
}

func (b *browser) signedIn() bool { return b.session.Bool("authenticated") }

func (b *browser) message() string {
	list, _ := b.session["_flashes"].([]any)
	return fmt.Sprint(list...)
}

func (b *browser) start(p *provider) url.Values {
	b.s.t.Helper()
	return p.approve(b.s.t, b.get("/auth/oidc/login").Header().Get("Location"))
}

func (b *browser) finish(q url.Values) *httptest.ResponseRecorder {
	return b.get("/auth/oidc/callback?" + q.Encode())
}

func (b *browser) signIn(p *provider) *httptest.ResponseRecorder {
	b.s.t.Helper()
	return b.finish(b.start(p))
}

func (b *browser) mustFail(name, wanted string) {
	b.s.t.Helper()
	if b.signedIn() || !strings.Contains(b.message(), wanted) {
		b.s.t.Errorf("%s: signed in %v, message %q, want %q\n%s", name, b.signedIn(), b.message(), wanted, b.s.logs.String())
	}
}

func signRS256(message string) []byte {
	sum := sha256.Sum256([]byte(message))
	out, _ := rsa.SignPKCS1v15(nil, providerKey(), crypto.SHA256, sum[:])
	return out
}
