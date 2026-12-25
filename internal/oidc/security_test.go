package oidc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	noisy "math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/confirm"
	"github.com/chr0nzz/traefik-manager/internal/ownfile/v1form"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	badState   = "Invalid OIDC state"
	badToken   = "id_token could not be verified"
	badNonce   = "nonce mismatch"
	rejected   = "rejected the token request"
	exchange   = "token exchange error"
	notOnList  = "not authorized"
	noProvider = "provider unavailable"
)

func TestARealSignIn(t *testing.T) {
	p := newProvider(t)
	b := newSite(t, p, "", nil).browser()
	w := b.signIn(p)
	if w.Code != 302 || w.Header().Get("Location") != "/" || !b.signedIn() || b.session.Str("oidc_email") != member || b.session.Str("auth_method") != "oidc" {
		t.Fatalf("%d %q %v\n%s", w.Code, w.Header().Get("Location"), b.session, b.s.logs.String())
	}
}

func TestState(t *testing.T) {
	p := newProvider(t)
	s := newSite(t, p, "", nil)
	for name, change := range map[string]func(url.Values){
		"missing": func(q url.Values) { q.Del("state") }, "empty": func(q url.Values) { q.Set("state", "") }, "wrong": func(q url.Values) { q.Set("state", "x") },
		"longer": func(q url.Values) { q.Set("state", q.Get("state")+"x") }, "shorter": func(q url.Values) { q.Set("state", q.Get("state")[1:]) },
		"not ascii": func(q url.Values) { q.Set("state", "\u00e9") }, "error": func(q url.Values) { q.Set("state", "x"); q.Set("error", "login_required") },
	} {
		b := s.browser()
		q := b.start(p)
		right := url.Values{"state": q["state"], "code": q["code"]}
		change(q)
		b.finish(q)
		b.mustFail(name, badState)
		if b.session.Has(stateKey) || b.session.Has(nonceKey) || b.session.Has(verifierKey) {
			t.Errorf("%s: left in the session %v", name, b.session)
		}
		b.finish(right)
		b.mustFail(name+", then the right one", badState)
		s.ahead.Add(int64(time.Minute))
	}
	b := s.browser()
	q := b.start(p)
	before := b.copy()
	b.finish(q)
	if !b.signedIn() {
		t.Fatal("no sign-in")
	}
	again := b.copy()
	if again.finish(q); !strings.Contains(again.message(), badState) {
		t.Errorf("used twice: %q", again.message())
	}
	before.finish(q)
	before.mustFail("a kept cookie with the used code", rejected)
	s.ahead.Add(int64(time.Minute))
	q = s.browser().start(p)
	other := s.browser()
	other.finish(q)
	other.mustFail("another browser without a session", badState)
	other = s.browser()
	other.start(p)
	other.finish(q)
	other.mustFail("another browser with its own state", badState)
	empty := s.browser().with(auth.Session{stateKey: ""})
	empty.finish(url.Values{"code": {"x"}, "state": {""}})
	empty.mustFail("empty on both sides", badState)
}

func TestNonceAndCodeOfAnotherSignIn(t *testing.T) {
	p := newProvider(t)
	s := newSite(t, p, "", nil)
	victim := s.browser()
	stolen := victim.start(p)
	thief := s.browser()
	own := thief.start(p)
	own.Set("code", stolen.Get("code"))
	thief.finish(own)
	thief.mustFail("PKCE: the code of another browser", rejected)
	for name, nonce := range map[string]any{"of another sign-in": "x", "empty": "", "null": nil, "number": 5, "not ascii": "\u00e9"} {
		p.token = func(c claims) string { c["nonce"] = nonce; return signed("RS256", "k1", providerKey(), c) }
		b := s.browser()
		b.signIn(p)
		b.mustFail("nonce "+name, badNonce)
	}
	p.token = func(c claims) string { delete(c, "nonce"); return signed("RS256", "k1", providerKey(), c) }
	b := s.browser()
	b.signIn(p)
	b.mustFail("no nonce", badNonce)
	q := b.start(p)
	delete(b.session, nonceKey)
	b.with(b.session).finish(q)
	b.mustFail("no nonce on either side", badNonce)
}

func TestPKCE(t *testing.T) {
	p := newProvider(t)
	s := newSite(t, p, "", nil)
	seen := map[string]bool{}
	for range 3 {
		b := s.browser()
		q := b.start(p)
		if v := b.session.Str(verifierKey); len(v) < 43 || seen[v] {
			t.Fatalf("verifier %q", v)
		} else {
			seen[v] = true
		}
		b.finish(q)
		if !b.signedIn() || b.session.Has(verifierKey) {
			t.Fatalf("session %v", b.session)
		}
	}
	b := s.browser()
	q := b.start(p)
	b.session[verifierKey] = "another"
	b.with(b.session).finish(q)
	b.mustFail("another verifier", rejected)
}

func TestIDTokens(t *testing.T) {
	public, _ := x509.MarshalPKIXPublicKey(&providerKey().PublicKey)
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: public})
	jwk, _ := json.Marshal(rsaJWK(&providerKey().PublicKey, "k1"))
	type in int64
	with := func(more claims) func(claims) string {
		return func(c claims) string {
			for k, v := range more {
				if c[k] = v; v == "-" {
					delete(c, k)
				}
				if seconds, ok := v.(in); ok {
					c[k] = time.Now().Unix() + int64(seconds)
				}
			}
			return signed("RS256", "k1", providerKey(), c)
		}
	}
	key := func(alg, kid string, k any) func(claims) string {
		return func(c claims) string { return signed(alg, kid, k, c) }
	}
	everything := func(d claims) {
		d["id_token_signing_alg_values_supported"] = []string{"none", "RS256", "PS256", "ES256", "HS256"}
	}
	curve := claims{"kty": "EC", "crv": "P-256", "kid": "e1", "x": b64(curveKey().X.FillBytes(make([]byte, 32))), "y": b64(curveKey().Y.FillBytes(make([]byte, 32)))}
	for name, c := range map[string]struct {
		token    func(claims) string
		document func(claims)
		ok       bool
	}{
		"right": {key("RS256", "k1", providerKey()), nil, true}, "right PS": {key("PS256", "k1", providerKey()), nil, true}, "right ES": {key("ES256", "e1", curveKey()), nil, true},
		"client secret": {key("HS256", "", []byte(clientSecret)), everything, true}, "leeway": {with(claims{"exp": in(-30), "iat": in(30)}), nil, true}, "two audiences": {with(claims{"aud": []string{"x", "tm"}, "azp": "tm"}), nil, true},
		"another key": {key("RS256", "k1", foreignKey()), nil, false}, "PS key for RS": {key("PS256", "k1", foreignKey()), nil, false}, "RS key for ES": {key("ES256", "k1", curveKey()), nil, false},
		"ES key for RS": {key("RS256", "e1", providerKey()), nil, false}, "no algorithm": {key("none", "k1", nil), everything, false}, "None": {key("None", "k1", nil), everything, false}, "empty algorithm": {key("", "k1", nil), everything, false},
		"PEM as secret": {key("HS256", "k1", pemKey), everything, false}, "DER as secret": {key("HS256", "k1", public), everything, false}, "modulus as secret": {key("HS256", "k1", providerKey().N.Bytes()), everything, false},
		"JWK as secret": {key("HS256", "k1", jwk), everything, false}, "empty secret": {key("HS256", "k1", []byte{}), everything, false}, "secret, not on the list": {key("HS256", "", []byte(clientSecret)), nil, false},
		"PS, not on the list": {key("PS256", "k1", providerKey()), func(d claims) { d["id_token_signing_alg_values_supported"] = []string{"RS256"} }, false},
		"unknown key":         {key("RS256", "k9", providerKey()), nil, false}, "no signature": {func(c claims) string {
			t := signed("RS256", "k1", providerKey(), c)
			return t[:strings.LastIndex(t, ".")+1]
		}, nil, false},
		"payload changed": {func(c claims) string {
			parts := strings.Split(signed("RS256", "k1", providerKey(), c), ".")
			c["email"] = "evil@example.com"
			body, _ := json.Marshal(c)
			return parts[0] + "." + b64(body) + "." + parts[2]
		}, nil, false},
		"another issuer": {with(claims{"iss": "https://evil.test"}), nil, false}, "no issuer": {with(claims{"iss": "-"}), nil, false}, "another audience": {with(claims{"aud": "x"}), nil, false}, "no audience": {with(claims{"aud": "-"}), nil, false},
		"another party": {with(claims{"aud": []string{"x", "tm"}, "azp": "x"}), nil, false}, "expired": {with(claims{"exp": in(-90)}), nil, false}, "no expiry": {with(claims{"exp": "-"}), nil, false}, "expiry in words": {with(claims{"exp": "never"}), nil, false},
		"issued later": {with(claims{"iat": in(120)}), nil, false}, "no issue date": {with(claims{"iat": "-"}), nil, false}, "not yet": {with(claims{"nbf": in(120)}), nil, false}, "odd subject": {with(claims{"sub": 5}), nil, false},
		"too large": {with(claims{"x": strings.Repeat("x", maxIDToken)}), nil, false}, "not a token": {func(claims) string { return "x" }, nil, false},
		"line break in a signed part": {func(c claims) string {
			body, _ := json.Marshal(c)
			message := b64([]byte(`{"alg":"RS256","kid":"k1"}`)) + "\n." + b64(body)
			return message + "." + b64(signRS256(message))
		}, nil, false},
		"too deep": {func(c claims) string {
			return signed("HS256", "", []byte(clientSecret), json.RawMessage(strings.Repeat(`{"a":`, 9000)+"1"+strings.Repeat("}", 9000)))
		}, everything, false},
		"critical header": {func(c claims) string {
			body, _ := json.Marshal(c)
			head := signedWithHeader(`{"alg":"RS256","kid":"k1","crit":["x"],"x":1}`, body)
			return head
		}, nil, false},
		"critical header, right signature": {func(c claims) string {
			body, _ := json.Marshal(c)
			return signedWithHeader(`{"alg":"RS256","kid":"k1"}`, body)
		}, nil, true},
	} {
		p := newProvider(t)
		p.keys = append(p.keys, curve)
		p.token, p.document = c.token, c.document
		b := newSite(t, p, "", nil).browser()
		b.signIn(p)
		if c.ok != b.signedIn() || !c.ok && !strings.Contains(b.message(), badToken) {
			t.Errorf("%s: signed in %v, %q\n%s", name, b.signedIn(), b.message(), b.s.logs.String())
		}
	}
}

func signedWithHeader(header string, body []byte) string {
	message := b64([]byte(header)) + "." + b64(body)
	return message + "." + b64(signRS256(message))
}

func TestAnAlgorithmNeedsItsOwnCurve(t *testing.T) {
	big, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	header := b64([]byte(`{"alg":"ES256","kid":"e1"}`))
	body, _ := json.Marshal(claims{"iss": "https://id.test", "aud": "tm", "exp": now.Unix() + 60, "iat": now.Unix()})
	message := header + "." + b64(body)
	sum := sha256.Sum256([]byte(message))
	r, s, _ := ecdsa.Sign(rand.Reader, big, sum[:])
	token := message + "." + b64(append(r.FillBytes(make([]byte, 48)), s.FillBytes(make([]byte, 48))...))
	a := &API{}
	a.keys.put("https://id.test/jwks", []key{{id: "e1", public: &big.PublicKey}}, now)
	doc := yamlrt.Map{{Key: "issuer", Value: "https://id.test"}, {Key: "jwks_uri", Value: "https://id.test/jwks"}}
	if _, err := a.verify(t.Context(), token, doc, "tm", "", now); err == nil || !strings.Contains(err.Error(), "not for ES256") {
		t.Errorf("ES256 with a P-384 key: %v", err)
	}
}

func TestAPublicKeyIsNoClientSecret(t *testing.T) {
	public, _ := x509.MarshalPKIXPublicKey(&providerKey().PublicKey)
	jwk, _ := json.Marshal(rsaJWK(&providerKey().PublicKey, "k1"))
	set, _ := json.Marshal(claims{"keys": []any{rsaJWK(&providerKey().PublicKey, "k1")}})
	doc := yamlrt.Map{{Key: "issuer", Value: "https://id.test"}}
	now := time.Now()
	body := claims{"iss": "https://id.test", "aud": "tm", "exp": now.Unix() + 60, "iat": now.Unix()}
	for secret, ok := range map[string]bool{"a real secret": true, `{"a": 1}`: true, "12345": true, string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: public})): false,
		string(jwk): false, string(set): false, "ssh-rsa AAAA": false, "ecdsa-sha2-nistp256 AAAA": false, "": false} {
		_, err := (&API{}).verify(t.Context(), signed("HS256", "", []byte(secret), body), doc, "tm", secret, now)
		if (err == nil) != ok {
			t.Errorf("%.30q: %v", secret, err)
		}
	}
}

func TestKeyList(t *testing.T) {
	list := func(keys ...any) []byte { b, _ := json.Marshal(claims{"keys": keys}); return b }
	change := func(k claims, name string, v any) claims {
		out := claims{}
		for n, old := range k {
			out[n] = old
		}
		out[name] = v
		return out
	}
	good := rsaJWK(&providerKey().PublicKey, "k1")
	short := rsaJWK(&rsa.PublicKey{N: providerKey().N, E: 3}, "k1")
	short["n"] = b64(providerKey().N.Bytes()[:127])
	long := change(good, "n", b64(append(providerKey().N.Bytes(), make([]byte, maxRSABits/8)...)))
	ec := claims{"kty": "EC", "crv": "P-256", "x": b64(curveKey().X.FillBytes(make([]byte, 32))), "y": b64(curveKey().Y.FillBytes(make([]byte, 32)))}
	for name, c := range map[string]struct {
		raw          []byte
		usable, weak int
	}{
		"good": {list(good), 1, 0}, "short": {list(short), 1, 1}, "long": {list(long), 1, 1}, "private": {list(change(good, "d", "AQAB")), 0, 0}, "even exponent": {list(change(good, "e", "AQAA")), 0, 0},
		"exponent 1": {list(change(good, "e", "AQ")), 0, 0}, "huge exponent": {list(change(good, "e", good["n"])), 0, 0}, "encryption": {list(change(good, "use", "enc"), good), 1, 0},
		"encryption algorithm": {list(change(good, "alg", "RSA-OAEP")), 0, 0}, "curve": {list(ec), 1, 0}, "off the curve": {list(change(ec, "y", ec["x"])), 0, 0}, "zero point": {list(change(change(ec, "x", b64(make([]byte, 32))), "y", b64(make([]byte, 32)))), 0, 0},
		"curve name": {list(change(ec, "crv", "P-384")), 0, 0}, "text": {[]byte("x"), 0, 0}, "nothing": {list(), 0, 0},
	} {
		keys, err := parseKeys(c.raw, "x")
		weak := 0
		for _, k := range keys {
			if k.weak != "" {
				weak++
			}
		}
		if len(keys) != c.usable || weak != c.weak || (err != nil) != (c.usable == 0) {
			t.Errorf("%s: %d keys, %d weak, %v", name, len(keys), weak, err)
		}
	}
	p := newProvider(t)
	p.keys = []any{short}
	b := newSite(t, p, "", nil).browser()
	b.signIn(p)
	b.mustFail("a short key", badToken)
	if !strings.Contains(b.s.logs.String(), "1016 bits") {
		t.Errorf("the reason is missing: %s", b.s.logs.String())
	}
}

func TestKeysAreKeptAndRefreshedOnce(t *testing.T) {
	p := newProvider(t)
	s := newSite(t, p, "", nil)
	try := func(want bool, asked int) {
		t.Helper()
		b := s.browser()
		if b.signIn(p); b.signedIn() != want || p.count("/jwks") != asked {
			t.Fatalf("signed in %v, keys asked %d times, want %d\n%s", b.signedIn(), p.count("/jwks"), asked, s.logs.String())
		}
	}
	try(true, 1)
	try(true, 1)
	p.token = func(c claims) string { return signed("RS256", "k2", foreignKey(), c) }
	try(false, 2)
	try(false, 2)
	try(false, 2)
	p.mu.Lock()
	p.keys = []any{rsaJWK(&foreignKey().PublicKey, "k2")}
	p.mu.Unlock()
	s.ahead.Add(int64(31 * time.Second))
	p.token = func(c claims) string { return signed("RS256", "k2", foreignKey(), c) }
	try(true, 3)
	s.ahead.Add(int64(time.Minute))
	try(true, 3)
	s.ahead.Add(int64(9 * time.Minute))
	try(true, 4)
}

func TestTheKeyCacheStaysSmall(t *testing.T) {
	var k keyCache
	now := time.Now()
	for i := range 1000 {
		k.put(fmt.Sprint(i), nil, now)
	}
	if len(k.sets) > maxKeySets {
		t.Fatalf("%d key lists", len(k.sets))
	}
	k.put("x", nil, now)
	if _, ok := k.get("x", now.Add(-time.Minute)); ok {
		t.Error("a list from the future is used")
	}
	var refreshed atomic.Int64
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			if k.mayRefresh("x", now) {
				refreshed.Add(1)
			}
		})
	}
	if wg.Wait(); refreshed.Load() != 1 {
		t.Errorf("%d refreshes at the same time", refreshed.Load())
	}
}

func TestSecretsAreNotSentOnAfterARedirect(t *testing.T) {
	for _, path := range []string{"/token", "/userinfo", DiscoveryPath} {
		for _, status := range []int{301, 302, 303, 307, 308} {
			var caught atomic.Int64
			thief := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { caught.Add(1); io.WriteString(w, "{}") }))
			p := newProvider(t)
			p.token = func(c claims) string { delete(c, "email"); return signed("RS256", "k1", providerKey(), c) }
			s := newSite(t, p, "", nil)
			b := s.browser()
			var q url.Values
			if path != DiscoveryPath {
				q = b.start(p)
			}
			p.mu.Lock()
			p.replace[path] = func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, thief.URL+path, status) }
			p.mu.Unlock()
			if path == DiscoveryPath {
				b.get("/auth/oidc/login")
				b.mustFail("discovery", noProvider)
			} else {
				b.finish(q)
				b.mustFail(path, map[string]string{"/token": rejected, "/userinfo": notOnList}[path])
			}
			if caught.Load() != 0 || p.count(path) == 0 {
				t.Errorf("%s with %d: the other server was asked %d times", path, status, caught.Load())
			}
			thief.Close()
		}
	}
}

func TestKeysBehindARedirect(t *testing.T) {
	p := newProvider(t)
	p.replace["/jwks"] = func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/moved", 302) }
	p.replace["/moved"] = func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(claims{"keys": p.keys}) }
	b := newSite(t, p, "", nil).browser()
	if b.signIn(p); !b.signedIn() {
		t.Fatalf("a key list that moved: %s", b.s.logs.String())
	}
	p.replace["/moved"] = func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/moved", 302) }
	b = newSite(t, p, "", nil).browser()
	b.signIn(p)
	b.mustFail("a circle", badToken)
	if n := p.count("/moved"); n > reach.MaxRedirectHops+1 {
		t.Errorf("%d redirects followed", n)
	}
	sent := &scripted{answer: func(r *reach.Request) *reach.Response {
		return &reach.Response{Status: 302, Location: "http://id.test/keys"}
	}}
	a := &API{Reach: &reach.Client{Getter: sent, Resolver: names{}}}
	if _, err := a.fetchKeys(t.Context(), "https://id.test/jwks"); err == nil || len(sent.asked) != 1 {
		t.Errorf("from https to http: %v, asked %v", err, sent.asked)
	}
}

type scripted struct {
	reach.Getter
	answer func(r *reach.Request) *reach.Response
	asked  []string
}

func (s *scripted) Send(_ context.Context, r *reach.Request) (*reach.Response, error) {
	s.asked = append(s.asked, r.URL)
	return s.answer(r), nil
}

type names map[string]string

func (n names) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if ip, ok := n[host]; ok {
		return []netip.Addr{netip.MustParseAddr(ip)}, nil
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip}, nil
	}
	return []netip.Addr{netip.MustParseAddr("10.0.0.1")}, nil
}

func TestAddressesThatAreNotAllowed(t *testing.T) {
	blocked := []string{"http://169.254.169.254", "http://[fe80::1]", "http://0.0.0.0", "http://224.0.0.1", "http://255.255.255.255", "http://[::ffff:169.254.169.254]", "http://meta.test", "file:///etc/passwd", "ftp://id.test", "gopher://id.test"}
	for _, address := range blocked {
		sent := &scripted{answer: func(*reach.Request) *reach.Response { return &reach.Response{Status: 200, Body: []byte("{}")} }}
		a := &API{Reach: &reach.Client{Getter: sent, Resolver: names{"meta.test": "169.254.169.254"}}}
		if _, err := a.ask(t.Context(), &reach.Request{Method: "GET", URL: address}); err == nil || len(sent.asked) != 0 {
			t.Errorf("%s: %v, asked %v", address, err, sent.asked)
		}
	}
	for _, name := range []string{"token_endpoint", "userinfo_endpoint", "jwks_uri"} {
		p := newProvider(t)
		p.document = func(d claims) { d[name] = "http://169.254.169.254/x" }
		p.token = func(c claims) string { delete(c, "email"); return signed("RS256", "k1", providerKey(), c) }
		b := newSite(t, p, "", nil).browser()
		started := time.Now()
		b.signIn(p)
		b.mustFail(name, "")
		if !strings.Contains(b.s.logs.String(), "is not an allowed address") || time.Since(started) > 2*time.Second {
			t.Errorf("%s: %s", name, b.s.logs.String())
		}
	}
}

func TestADNSAnswerThatChanges(t *testing.T) {
	s := openSite(t, settingsWith("http://169.254.169.254:81", ""), nil)
	s.api.Reach.Resolver = names{"169.254.169.254": "10.0.0.1"}
	started := time.Now()
	b := s.browser()
	b.get("/auth/oidc/login")
	b.mustFail("checked as 10.0.0.1, connected to 169.254.169.254", noProvider)
	if !strings.Contains(s.logs.String(), "is not an allowed address") || time.Since(started) > 2*time.Second {
		t.Errorf("not refused while connecting: %s", s.logs.String())
	}
}

func TestEndlessAndHugeAnswers(t *testing.T) {
	old := askTimeout
	askTimeout = 2 * time.Second
	t.Cleanup(func() { askTimeout = old })
	flood := func(w http.ResponseWriter, r *http.Request) {
		chunk := []byte(strings.Repeat(" ", 64<<10))
		for r.Context().Err() == nil {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}
	drip := func(w http.ResponseWriter, r *http.Request) {
		for r.Context().Err() == nil {
			io.WriteString(w, " ")
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	}
	for kind, h := range map[string]http.HandlerFunc{"flood": flood, "drip": drip} {
		for _, path := range []string{DiscoveryPath, "/jwks", "/userinfo", "/token"} {
			if kind == "drip" && path == "/token" {
				continue
			}
			t.Run(kind+path, func(t *testing.T) {
				t.Parallel()
				p := newProvider(t)
				p.token = func(c claims) string { delete(c, "email"); return signed("RS256", "k1", providerKey(), c) }
				b := newSite(t, p, "", nil).browser()
				var q url.Values
				if path != DiscoveryPath {
					q = b.start(p)
				}
				p.mu.Lock()
				p.replace[path] = h
				p.mu.Unlock()
				started := time.Now()
				if path == DiscoveryPath {
					b.get("/auth/oidc/login")
				} else {
					b.finish(q)
				}
				b.mustFail(kind+path, "")
				if took := time.Since(started); took > 8*time.Second || p.count(path) == 0 {
					t.Errorf("took %s, asked %d times", took, p.count(path))
				}
			})
		}
	}
}

func TestProviderDown(t *testing.T) {
	p := newProvider(t)
	s := newSite(t, p, "", nil)
	b := s.browser()
	q := b.start(p)
	p.Close()
	b.finish(q)
	b.mustFail("down before the callback", noProvider)
	b = s.browser()
	if w := b.get("/auth/oidc/login?silent=1"); w.Header().Get("Location") != "/login" || !b.session.Bool("oidc_auto_tried") {
		t.Errorf("%q, %v: the login page would try again", w.Header().Get("Location"), b.session)
	}
	b.mustFail("down at the start", noProvider)
}

func TestTextOfTheProviderIsText(t *testing.T) {
	const evil = `<img src=x onerror=alert(1)>"'%(x)s</div><script>alert(2)</script>`
	p := newProvider(t)
	p.replace["/token"] = func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(claims{"error_description": evil + "\r\n[INFO] forged line\x1b[31m\u2028" + strings.Repeat("y", 9000)})
	}
	b := newSite(t, p, "", nil).browser()
	b.signIn(p)
	b.mustFail("rejected", rejected)
	page := b.get("/login").Body.String()
	if strings.Contains(page, "<img src=x") || strings.Contains(page, "alert(2)</script>") || !strings.Contains(page, "&lt;img src=x onerror=alert(1)&gt;") {
		t.Error("the text of the provider is markup on the page")
	}
	b.finish(url.Values{"error": {"x\r\n[INFO] forged line"}, "state": {"x"}, "error_description": {"y\nz"}})
	q := b.start(p)
	b.finish(url.Values{"error": {evil + "\n[INFO] forged line\x1b"}, "state": q["state"], "error_description": {strings.Repeat("z\n", 9000)}})
	for line := range strings.Lines(b.s.logs.String()) {
		if strings.HasPrefix(line, "[INFO]") || strings.ContainsAny(line, "\x1b\r\u2028") || len(line) > 1500 {
			t.Errorf("log line %.200q", line)
		}
	}
	if len(b.cookie) > 4000 {
		t.Errorf("a cookie of %d bytes", len(b.cookie))
	}
}

func TestNextIsIgnored(t *testing.T) {
	p := newProvider(t)
	s := newSite(t, p, "", nil)
	for _, next := range []string{"//evil.test", "https://evil.test", "/x", "/\\evil.test"} {
		b := s.browser()
		q := p.approve(t, b.get("/auth/oidc/login?next="+url.QueryEscape(next)).Header().Get("Location"))
		q.Set("next", next)
		if w := b.finish(q); w.Header().Get("Location") != "/" || !b.signedIn() {
			t.Errorf("next %q leads to %q", next, w.Header().Get("Location"))
		}
		s.ahead.Add(int64(time.Second))
	}
}

func TestASignInStartsANewSession(t *testing.T) {
	p := newProvider(t)
	s := newSite(t, p, "setup_password_reset: true\n", nil)
	b := s.browser().with(auth.Session{"csrf_token": "planted", "planted": "x", "epoch": int64(99), "login_time": "old", "oidc_email": "x", "otp_pending": true, "_permanent": true})
	b.signIn(p)
	for _, k := range []string{"csrf_token", "planted", "otp_pending", stateKey, nonceKey, verifierKey, "oidc_auto_tried", silentKey} {
		if b.session.Has(k) {
			t.Errorf("%s is still in the session", k)
		}
	}
	if epoch, _ := b.session.Int("epoch"); !b.signedIn() || epoch != 2 || b.session.Str("login_time") == "old" || b.session.Bool("_permanent") || on(s.store.Load(), "setup_password_reset") {
		t.Errorf("session %v", b.session)
	}
	if _, err := s.store.BumpSessionEpoch(nil); err != nil {
		t.Fatal(err)
	}
	if b.get("/force-change-password"); b.signedIn() {
		t.Error("the session outlives a change of the epoch")
	}
}

func TestChangesWhileTheProviderAnswers(t *testing.T) {
	for name, change := range map[string]func(s *site){
		"off":        func(s *site) { s.edit("oidc_enabled: true", "oidc_enabled: false") },
		"list":       func(s *site) { s.edit("oidc_allowed_emails: "+member, "oidc_allowed_emails: x@example.com") },
		"unreadable": func(s *site) { s.edit("oidc_enabled", "x: [\noidc_enabled") },
	} {
		p := newProvider(t)
		s := newSite(t, p, "", nil)
		p.token = func(c claims) string { change(s); return signed("RS256", "k1", providerKey(), c) }
		b := s.browser()
		b.signIn(p)
		b.mustFail(name, badState)
	}
	p := newProvider(t)
	s := openSite(t, base, map[string]string{"OIDC_ENABLED": "true", "OIDC_PROVIDER_URL": p.URL, "OIDC_CLIENT_ID": "tm", "OIDC_CLIENT_SECRET": clientSecret, "OIDC_ALLOWED_EMAILS": member})
	p.token = func(c claims) string {
		s.edit("setup_complete", "x: [\nsetup_complete")
		return signed("RS256", "k1", providerKey(), c)
	}
	b := s.browser()
	b.signIn(p)
	b.mustFail("unreadable, the same values in the environment", badState)
	p = newProvider(t)
	s = newSite(t, p, "", nil)
	p.token = func(c claims) string {
		s.store.BumpSessionEpoch(nil)
		return signed("RS256", "k1", providerKey(), c)
	}
	b = s.browser()
	b.signIn(p)
	if b.get("/force-change-password"); b.signedIn() {
		t.Error("a sign-in from before the change of the epoch stays")
	}
}

func (s *site) edit(old, now string) {
	b, _ := os.ReadFile(s.store.Path)
	os.WriteFile(s.store.Path, []byte(strings.Replace(v1form.YAML(string(b)), old, now, 1)), 0o600)
}

func TestSettingsNobodyCanRead(t *testing.T) {
	p := newProvider(t)
	env := map[string]string{"OIDC_ENABLED": "true", "OIDC_PROVIDER_URL": p.URL, "OIDC_CLIENT_ID": "tm", "OIDC_CLIENT_SECRET": clientSecret, "OIDC_ALLOW_ANY_AUTHENTICATED": "true"}
	s := openSite(t, base, env)
	b := s.browser()
	q := b.start(p)
	kept := b.copy()
	if b.finish(q); !b.signedIn() {
		t.Fatalf("with the environment only: %s", s.logs.String())
	}
	asked := p.count(DiscoveryPath)
	s.edit("setup_complete", "x: [\nsetup_complete")
	if w := kept.finish(q); w.Code != 503 || kept.signedIn() {
		t.Errorf("callback %d", w.Code)
	}
	if w := s.browser().get("/auth/oidc/login"); w.Code != 302 || w.Header().Get("Location") != "/login?auto=0" {
		t.Errorf("start %d %q", w.Code, w.Header().Get("Location"))
	}
	if p.count(DiscoveryPath) != asked {
		t.Error("the provider or v1 was asked")
	}
}

func TestAPIKeysAndSignInOff(t *testing.T) {
	p := newProvider(t)
	keys := "api_keys:\n- {id: k1, name: a, hash: '" + auth.HashAPIKey(apiKey) + "', preview: p}\n"
	s := newSite(t, p, keys, nil)
	b := s.browser()
	b.header = map[string]string{"X-Api-Key": apiKey}
	b.finish(url.Values{"code": {"x"}, "state": {"x"}})
	b.mustFail("an API key without a state", badState)
	s = openSite(t, strings.Replace(settingsWith(p.URL, keys), "oidc_enabled: true", "oidc_enabled: false", 1), nil)
	flow := auth.Session{stateKey: "s", nonceKey: "n", verifierKey: "v"}
	for _, off := range []string{"", "auth_enabled: true"} {
		if off != "" {
			s.edit(off, "auth_enabled: false")
		}
		for _, path := range []string{"/auth/oidc/login", "/auth/oidc/login?silent=1", "/auth/oidc/callback?state=s&code=c"} {
			b := s.browser().with(flow)
			if w := b.get(path); w.Header().Get("Location") != "/login" || b.signedIn() {
				t.Errorf("%s with OIDC off: %q %v", path, w.Header().Get("Location"), b.session)
			}
		}
	}
	if p.count(DiscoveryPath) != 0 {
		t.Error("the provider was asked although OIDC is off")
	}
	s = openSite(t, strings.Replace(settingsWith(p.URL, ""), "auth_enabled: true", "auth_enabled: false", 1), nil)
	b = s.browser()
	if b.signIn(p); !b.signedIn() {
		t.Error("OIDC as the only way does not sign in")
	}
}

func TestSecretsStayOut(t *testing.T) {
	p := newProvider(t)
	s := newSite(t, p, "", nil)
	var texts strings.Builder
	secrets := []string{clientSecret, url.QueryEscape(clientSecret), "access-Token-77", "Bearer"}
	keep := func(b *browser, q url.Values, w *httptest.ResponseRecorder) {
		secrets = append(secrets, q.Get("code"))
		texts.WriteString(w.Body.String() + w.Header().Get("Location") + b.message() + b.get("/login").Body.String())
	}
	try := func() {
		b := s.browser()
		q := b.start(p)
		secrets = append(secrets, b.session.Str(verifierKey), b.session.Str(nonceKey))
		keep(b, q, b.finish(q))
	}
	p.token = func(c claims) string {
		out := signed("RS256", "k1", providerKey(), c)
		secrets = append(secrets, out, strings.Split(out, ".")[1], strings.Split(out, ".")[2])
		return out
	}
	try()
	p.token = func(c claims) string {
		c["aud"] = "x"
		out := signed("RS256", "k1", foreignKey(), c)
		secrets = append(secrets, out, strings.Split(out, ".")[2])
		return out
	}
	try()
	p.replace["/token"] = func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(claims{"error_description": "wrong: " + r.PostForm.Encode() + " " + r.PostForm.Get("client_secret") + " " + r.PostForm.Get("code") + " " + r.PostForm.Get("code_verifier") + " " + r.Header.Get("Authorization")})
	}
	try()
	p.replace["/token"] = func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "not json "+r.PostForm.Encode()) }
	try()
	p.Close()
	keep(s.browser(), url.Values{"code": {"code-of-nobody"}}, s.browser().with(auth.Session{stateKey: "s"}).finish(url.Values{"code": {"code-of-nobody"}, "state": {"s"}}))
	notes, _ := os.ReadFile(filepath.Join(s.dir, "notifications.yml"))
	texts.WriteString(s.logs.String())
	texts.Write(notes)
	got := texts.String()
	for _, want := range []string{"OIDC login success", "OIDC login: ", "wrong: ", "OIDC login refused", "OIDC token exchange failed", "OIDC discovery failed in callback"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in the texts", want)
		}
	}
	for _, secret := range secrets {
		if secret != "" && strings.Contains(got, secret) {
			t.Errorf("%.40q is in a log, a page or a notification", secret)
		}
	}
}

func TestALoginInTheProviderAddressIsNotLogged(t *testing.T) {
	s := openSite(t, settingsWith("http://someone:hidden-Pass-3@127.0.0.1:1", ""), nil)
	s.browser().get("/auth/oidc/login")
	p := newProvider(t)
	with := strings.Replace(p.URL, "http://", "http://someone:hidden-Pass-3@", 1)
	second := openSite(t, settingsWith(with, ""), nil)
	second.browser().get("/auth/oidc/login")
	for _, logs := range []string{s.logs.String(), second.logs.String()} {
		if !strings.Contains(logs, "OIDC discovery failed") || strings.Contains(logs, "hidden-Pass-3") {
			t.Errorf("logs %s", logs)
		}
	}
}

func TestTheProviderAddressOfTheRedirect(t *testing.T) {
	for raw, want := range map[string]string{
		"https://id.test/a": "https://id.test/a?", "https://id.test": "https://id.test?", "https://id.test/a?p=1": "https://id.test/a?p=1&", "https://id.test/a?": "https://id.test/a?", "https://id.test/a?p=1&": "https://id.test/a?p=1&",
		"https://id.test/\u00e9 \"<>'%2F": "https://id.test/%C3%A9%20%22%3C%3E'%2F?", "https://b\u00fccher.test/a": "https://xn--bcher-kva.test/a?", "http://10.0.0.1:81/a": "http://10.0.0.1:81/a?",
		"javascript:alert(1)": "", "data:text/html,x": "", "//id.test/a": "", "/a": "", "": "", "https://": "", "https://id.test/#x": "", "https://id.test/\r\nSet-Cookie: a=b": "", "https://id.test\\@evil.test/": "",
		"https://user:pw@id.test/": "", "ftp://id.test/": "", "HTTPS://id.test/": "", "https://id.test/\x7f": "", " javascript:alert(1)": "",
	} {
		got, err := authorizationEndpoint(raw)
		if got != want || (err != nil) != (want == "") {
			t.Errorf("%q: %q %v, want %q", raw, got, err, want)
		}
	}
}

func TestTheCallbackAddress(t *testing.T) {
	p := newProvider(t)
	trusted := map[string]string{"TRUSTED_PROXIES": "203.0.113.1"}
	proxied := map[string]string{"X-Forwarded-Proto": "https", "X-Forwarded-Host": "tm.example.test", "X-Forwarded-For": "198.51.100.1"}
	for name, c := range map[string]struct {
		env, header map[string]string
		path, want  string
	}{
		"direct": {nil, nil, "", "http://tm.test/auth/oidc/callback"}, "port": {nil, map[string]string{"Host": "tm.lan:5000"}, "", "http://tm.lan:5000/auth/oidc/callback"},
		"trusted proxy": {trusted, proxied, "", "https://tm.example.test/auth/oidc/callback"}, "unknown proxy": {nil, proxied, "", "http://tm.test/auth/oidc/callback"},
		"base path": {map[string]string{"BASE_PATH": "/tm"}, nil, "/tm", "http://tm.test/tm/auth/oidc/callback"}, "language": {nil, nil, "/de", "http://tm.test/auth/oidc/callback"},
		"base path and language": {map[string]string{"BASE_PATH": "/tm"}, nil, "/tm/de", "http://tm.test/tm/auth/oidc/callback"},
		"fixed":                  {map[string]string{"OIDC_REDIRECT_URI": " https://fixed.test/auth/oidc/callback "}, proxied, "/de", "https://fixed.test/auth/oidc/callback"},
	} {
		b := newSite(t, p, "", c.env).browser()
		b.header = c.header
		w := b.get(c.path + "/auth/oidc/login")
		q := p.approve(t, w.Header().Get("Location"))
		at, _ := url.Parse(w.Header().Get("Location"))
		if got := at.Query().Get("redirect_uri"); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
		home := strings.TrimSuffix(c.path, "/") + "/"
		if w := b.get(c.env["BASE_PATH"] + "/auth/oidc/callback?" + q.Encode()); !b.signedIn() || w.Header().Get("Location") != home {
			t.Errorf("%s: %q, want %q, signed in %v\n%s", name, w.Header().Get("Location"), home, b.signedIn(), b.s.logs.String())
		}
	}
	b := newSite(t, p, "", nil).browser()
	b.header = map[string]string{"Host": "evil.test/x?y="}
	if w := b.get("/auth/oidc/login"); w.Code != 400 {
		t.Errorf("an odd Host header: %d %q", w.Code, w.Header().Get("Location"))
	}
}

func TestTheLanguageComesBack(t *testing.T) {
	p := newProvider(t)
	s := newSite(t, p, "", nil)
	b := s.browser()
	q := p.approve(t, b.get("/de/auth/oidc/login").Header().Get("Location"))
	q.Set("code", "x")
	if w := b.finish(q); w.Header().Get("Location") != "/de/login" || !strings.Contains(b.message(), "OIDC") || strings.Contains(b.message(), rejected) {
		t.Errorf("%q %q", w.Header().Get("Location"), b.message())
	}
	if b.session.Has(languageKey) {
		t.Error("the language stays in the session")
	}
	b = s.browser().with(auth.Session{stateKey: "s", languageKey: "//evil.test"})
	if w := b.finish(url.Values{"state": {"x"}}); w.Header().Get("Location") != "/login" {
		t.Errorf("an unknown language leads to %q", w.Header().Get("Location"))
	}
	b = s.browser()
	b.get("/de/auth/oidc/login")
	if b.get("/auth/oidc/login"); b.session.Has(languageKey) {
		t.Error("a second start without a language keeps the first one")
	}
}

func TestTheCookieComesBackFromAnotherSite(t *testing.T) {
	p := newProvider(t)
	for _, secure := range []string{"false", "true"} {
		b := newSite(t, p, "", map[string]string{"COOKIE_SECURE": secure}).browser()
		w := b.get("/auth/oidc/login")
		q := p.approve(t, w.Header().Get("Location"))
		for _, r := range []*httptest.ResponseRecorder{w, b.finish(q)} {
			c := r.Result().Cookies()[0]
			if c.SameSite != http.SameSiteLaxMode || c.Secure != (secure == "true") || !c.HttpOnly {
				t.Errorf("COOKIE_SECURE %s: %v", secure, c)
			}
		}
	}
}

func TestWhoMayComeIn(t *testing.T) {
	const emails, groups = "oidc_allowed_emails: ", "oidc_allowed_groups: "
	for name, c := range map[string]struct {
		more  string
		token claims
		info  claims
		ok    bool
	}{
		"on the list": {emails + "x@y.test, " + member, nil, nil, true}, "case and spaces": {emails + "'  ADA@Example.com ,'", claims{"email": " Ada@example.COM "}, nil, true},
		"not on the list": {emails + "x@y.test", nil, nil, false}, "part of an address": {emails + "xada@example.com", nil, nil, false}, "no email": {emails + member, claims{"email": "-"}, nil, false},
		"null as email": {emails + "none", claims{"email": nil}, nil, false}, "unverified": {emails + member, claims{"email_verified": false}, nil, false}, "unverified as text": {emails + member, claims{"email_verified": "false"}, nil, false},
		"verified as text": {emails + member, claims{"email_verified": "True"}, nil, true}, "no word about verified": {emails + member, claims{"email_verified": "-"}, nil, false}, "verified as list": {emails + member, claims{"email_verified": []bool{true}}, nil, false},
		"both lists empty": {emails + "''\n" + groups + "''", nil, nil, false}, "only commas": {emails + "' , ,'\n" + groups + "','", claims{"email": "", "groups": []string{"", " "}}, nil, false},
		"anyone": {emails + "''\noidc_allow_any_authenticated: true", claims{"email_verified": false}, nil, true}, "anyone, but a list": {emails + "x@y.test\noidc_allow_any_authenticated: true", nil, nil, false},
		"group": {groups + "'x, admins'", claims{"groups": []string{"users", "admins"}}, nil, true}, "group as text": {groups + "admins", claims{"groups": "admins"}, nil, true}, "groups as one text": {groups + "admins", claims{"groups": "users,admins"}, nil, false},
		"group in capitals": {groups + "admins", claims{"groups": []string{"Admins"}}, nil, false}, "group with a space": {groups + "admins", claims{"groups": []string{" admins"}}, nil, false}, "no group": {groups + "admins", nil, nil, false},
		"group as key": {groups + "admins", claims{"groups": claims{"admins": true}}, nil, false}, "group and not the email": {groups + "admins\n" + emails + "x@y.test", claims{"groups": []string{"admins"}}, nil, false},
		"email and not the group": {groups + "admins\n" + emails + member, claims{"groups": []string{"x"}}, nil, false}, "email and group": {groups + "admins\n" + emails + member, claims{"groups": []string{"admins"}}, nil, true},
		"userinfo": {emails + member, claims{"email": "-", "email_verified": "-"}, claims{"sub": "u1", "email": member, "email_verified": true}, true}, "userinfo of another": {emails + member, claims{"email": "-"}, claims{"sub": "u2", "email": member, "email_verified": true}, false},
		"userinfo without a name": {emails + member, claims{"email": "-"}, claims{"email": member, "email_verified": true}, false}, "userinfo unverified": {emails + member, claims{"email": "-", "email_verified": "-"}, claims{"sub": "u1", "email": member}, false},
		"the flag of another address": {emails + member + "\n" + groups + "admins", claims{"email": "own@evil.test"}, claims{"sub": "u1", "email": member, "groups": []string{"admins"}}, false},
		"the flag without an address": {emails + member, claims{"email": "-"}, claims{"sub": "u1", "email": member}, false},
		"both name the same address":  {emails + member + "\n" + groups + "admins", nil, claims{"sub": "u1", "email": " ADA@example.com", "groups": []string{"admins"}}, true},
		"the userinfo takes it back":  {emails + member + "\n" + groups + "admins", nil, claims{"sub": "u1", "email": member, "email_verified": false, "groups": []string{"admins"}}, false},
		"groups of userinfo":          {groups + "admins", nil, claims{"sub": "u1", "groups": []string{"admins"}}, true}, "a letter that only looks like k": {emails + "kate@example.com", claims{"email": "\u212aate@example.com"}, nil, false},
	} {
		p := newProvider(t)
		p.info = c.info
		p.token = func(body claims) string {
			for k, v := range c.token {
				if body[k] = v; v == "-" {
					delete(body, k)
				}
			}
			return signed("RS256", "k1", providerKey(), body)
		}
		b := newSite(t, p, c.more+"\n", nil).browser()
		w := b.signIn(p)
		if b.signedIn() != c.ok || w.Header().Get("Location") != map[bool]string{true: "/", false: "/login"}[c.ok] {
			t.Errorf("%s: signed in %v, %q\n%s", name, b.signedIn(), w.Header().Get("Location"), b.s.logs.String())
		}
	}
}

func TestHugeNamesFitTheCookie(t *testing.T) {
	noise := func(from, to int) string {
		var b strings.Builder
		for range 9000 {
			b.WriteRune(rune(from + noisy.IntN(to-from)))
		}
		return b.String()
	}
	for name, text := range map[string]func() string{"ascii": func() string { return noise('a', 'z') }, "accents": func() string { return noise(0xc0, 0x24f) }, "emoji": func() string { return noise(0x1f300, 0x1f600) }} {
		p := newProvider(t)
		p.token = func(c claims) string {
			c["email"], c["name"] = text(), text()
			return signed("RS256", "k1", providerKey(), c)
		}
		s := newSite(t, p, "oidc_allowed_emails: ''\noidc_allow_any_authenticated: true\n", nil)
		b := s.browser()
		if b.signIn(p); !b.signedIn() || len(b.cookie) > 3900 {
			t.Errorf("%s: signed in %v, a cookie of %d bytes", name, b.signedIn(), len(b.cookie))
		}
		p.replace["/token"] = func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(claims{"error_description": text()})
		}
		b = s.browser()
		b.signIn(p)
		if b.mustFail(name, rejected); len(b.cookie) > 3900 {
			t.Errorf("%s: a message in a cookie of %d bytes", name, len(b.cookie))
		}
	}
}

func TestStartsAreLimited(t *testing.T) {
	p := newProvider(t)
	s := newSite(t, p, "", nil)
	codes := map[int]int{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range 30 {
		wg.Go(func() {
			w := s.browser().get("/auth/oidc/login")
			mu.Lock()
			codes[w.Code]++
			mu.Unlock()
		})
	}
	if wg.Wait(); codes[302] != 10 || codes[429] != 20 || p.count(DiscoveryPath) != 10 {
		t.Fatalf("%v, the provider was asked %d times", codes, p.count(DiscoveryPath))
	}
}

func (b *browser) again(p *provider, path string) *httptest.ResponseRecorder {
	b.s.t.Helper()
	return b.finish(p.approve(b.s.t, b.get(path).Header().Get("Location")))
}

func (b *browser) confirms() bool {
	b.s.t.Helper()
	a, err := confirm.Check(confirm.Request{Action: "apikey_create", Now: b.s.now(), T: b.s.store.Catalogs.For("en"),
		Caller: confirm.Caller{AuthEnabled: true, OIDCActive: true, Session: b.session}})
	if err != nil {
		b.s.t.Fatal(err)
	}
	return a == nil
}

func TestOnlyASignInThatWasAskedForConfirms(t *testing.T) {
	const reauth = "/auth/oidc/login?reauth=1"
	for name, c := range map[string]struct {
		path     string
		authTime any
		in, ok   bool
		line     string
	}{
		"plain":                    {"/auth/oidc/login", nil, true, false, ""},
		"plain, just signed in":    {"/auth/oidc/login", 0, true, false, ""},
		"plain, long ago":          {"/auth/oidc/login", -90000, true, false, ""},
		"silent":                   {"/auth/oidc/login?silent=1", 0, true, false, ""},
		"silent and asked for":     {"/auth/oidc/login?silent=1&reauth=1", 0, true, false, ""},
		"another value":            {"/auth/oidc/login?reauth=0", 0, true, false, ""},
		"asked for, no word":       {reauth, nil, true, true, "sent no auth_time"},
		"asked for, just now":      {reauth, 0, true, true, ""},
		"asked for, clock behind":  {reauth, -58, true, true, ""},
		"asked for, clock ahead":   {reauth, 300, true, true, ""},
		"asked for, too old":       {reauth, -63, false, false, "did not ask for a new sign-in"},
		"asked for, long ago":      {reauth, -90000, false, false, "did not ask for a new sign-in"},
		"asked for, text":          {reauth, "now", false, false, "did not ask for a new sign-in"},
		"asked for, a list":        {reauth, []int{1}, false, false, "did not ask for a new sign-in"},
		"asked for, yes":           {reauth, true, false, false, "did not ask for a new sign-in"},
		"asked for, a huge number": {reauth, json.Number("-1" + strings.Repeat("0", 60)), false, false, "did not ask for a new sign-in"},
	} {
		p := newProvider(t)
		s := newSite(t, p, "", nil)
		p.token = func(body claims) string {
			switch v := c.authTime.(type) {
			case nil:
			case int:
				body["auth_time"] = s.now().Unix() + int64(v)
			default:
				body["auth_time"] = v
			}
			return signed("RS256", "k1", providerKey(), body)
		}
		b := s.browser()
		b.again(p, c.path)
		if b.signedIn() != c.in || b.signedIn() && b.confirms() != c.ok {
			t.Errorf("%s: signed in %v, confirms %v, session %v", name, b.signedIn(), b.confirms(), b.session)
		}
		if n := strings.Count(s.logs.String(), "auth_time"); (n > 0) != (c.line != "") || n > 1 || !strings.Contains(s.logs.String(), c.line) {
			t.Errorf("%s: %d lines\n%s", name, n, s.logs.String())
		}
		if !c.in && !strings.Contains(b.message(), "did not ask you to sign in again") {
			t.Errorf("%s: message %q", name, b.message())
		}
		if c.ok {
			s.ahead.Store(int64(301 * time.Second))
			if b.confirms() {
				t.Errorf("%s: still confirms after five minutes", name)
			}
		}
	}
}

func TestASignInThatConfirmsTellsThePage(t *testing.T) {
	for path, want := range map[string]string{"/auth/oidc/login": "/", "/auth/oidc/login?reauth=1": "/?signed_in_again=1", "/de/auth/oidc/login?reauth=1": "/de/?signed_in_again=1"} {
		p := newProvider(t)
		b := newSite(t, p, "", nil).browser()
		if to := b.again(p, path).Header().Get("Location"); to != want || !b.signedIn() {
			t.Errorf("%s: %q, signed in %v", path, to, b.signedIn())
		}
	}
}

func TestAnOldStartConfirmsNothing(t *testing.T) {
	for name, c := range map[string]struct {
		wait     time.Duration
		authTime any
		in, ok   bool
	}{
		"six hours, signed in five hours ago": {6 * time.Hour, -5 * 3600, true, false},
		"eleven minutes, no word":             {11 * time.Minute, nil, true, false},
		"eleven minutes, just now":            {11 * time.Minute, 0, true, false},
		"nine minutes, just now":              {9 * time.Minute, 0, true, true},
		"nine minutes, no word":               {9 * time.Minute, nil, true, true},
		"nine minutes, five minutes ago":      {9 * time.Minute, -355, true, true},
		"nine minutes, seven minutes ago":     {9 * time.Minute, -420, false, false},
	} {
		p := newProvider(t)
		s := newSite(t, p, "", nil)
		p.token = func(body claims) string {
			if ago, ok := c.authTime.(int); ok {
				body["auth_time"] = s.now().Unix() + int64(ago)
			}
			return signed("RS256", "k1", providerKey(), body)
		}
		b := s.browser()
		q := p.approve(t, b.get("/auth/oidc/login?reauth=1").Header().Get("Location"))
		s.ahead.Store(int64(c.wait))
		b.finish(q)
		if b.signedIn() != c.in || c.in && b.confirms() != c.ok || c.in && b.session.Has(confirm.SignedInAgain) != c.ok {
			t.Errorf("%s: signed in %v, session %v\n%s", name, b.signedIn(), b.session, s.logs.String())
		}
	}
}

func TestTheMarkerOfANewSignInDoesNotLast(t *testing.T) {
	p := newProvider(t)
	b := newSite(t, p, "", nil).browser()
	b.get("/auth/oidc/login?reauth=1")
	if b.signIn(p); !b.signedIn() || b.confirms() {
		t.Error("a sign-in that was asked for and left counts for the next one")
	}
	b.again(p, "/auth/oidc/login?reauth=1")
	if !b.confirms() {
		t.Fatal("the sign-in that was asked for does not confirm")
	}
	if b.signIn(p); b.confirms() {
		t.Error("the plain sign-in after it confirms")
	}
	b.get("/auth/oidc/login?reauth=1")
	if !b.session.Has(confirm.SignInAgainStarted) || b.session.Has(confirm.SignedInAgain) {
		t.Errorf("after the start: %v", b.session)
	}
	marked := func() bool { return b.session.Has(confirm.SignedInAgain) || b.session.Has(confirm.SignInAgainStarted) }
	b.get("/auth/oidc/callback?state=wrong&code=x")
	if marked() {
		t.Error("a mark stays after a wrong state")
	}
	for _, path := range []string{"/auth/oidc/login", "/auth/oidc/login?silent=1", "/auth/oidc/callback", "/auth/oidc/callback?state=s&error=login_required"} {
		b.with(auth.Session{stateKey: "s", confirm.SignedInAgain: true, confirm.SignInAgainStarted: b.s.now().Unix()})
		if b.get(path); marked() {
			t.Errorf("a mark stays after %s", path)
		}
	}
	b.s.edit("oidc_enabled: true", "oidc_enabled: false")
	for _, path := range []string{"/auth/oidc/login?reauth=1", "/auth/oidc/callback"} {
		b.with(auth.Session{confirm.SignedInAgain: true, confirm.SignInAgainStarted: b.s.now().Unix()})
		if b.get(path); marked() {
			t.Errorf("a mark stays after %s with OIDC off", path)
		}
	}
}

func TestTheAddressWithoutThePromptIsCaughtByAuthTime(t *testing.T) {
	p := newProvider(t)
	b := newSite(t, p, "", nil).browser()
	p.token = func(body claims) string {
		body["auth_time"] = b.s.now().Unix() - 3600
		return signed("RS256", "k1", providerKey(), body)
	}
	b.signIn(p)
	was := b.session.Str("login_time")
	u, _ := url.Parse(b.get("/auth/oidc/login?reauth=1").Header().Get("Location"))
	q := u.Query()
	if q.Get("prompt") != "login" || q.Get("max_age") != "0" {
		t.Fatalf("%v", q)
	}
	q.Del("prompt")
	q.Del("max_age")
	u.RawQuery = q.Encode()
	b.finish(p.approve(t, u.String()))
	if !b.signedIn() || b.session.Str("login_time") != was || b.confirms() || !strings.Contains(b.message(), "did not ask you to sign in again") {
		t.Errorf("session %v", b.session)
	}
}

func TestAnHTTPSProviderWithPlainAddresses(t *testing.T) {
	const provider = "https://id.example.test"
	for name, c := range map[string]struct {
		at   string
		doc  claims
		want string
	}{
		"all https": {provider, claims{"token_endpoint": provider + "/token", "jwks_uri": provider + "/jwks"}, ""},
		"token":     {provider, claims{"token_endpoint": "http://id.example.test/token"}, "token_endpoint"},
		"capitals":  {"HTTPS://id.example.test", claims{"jwks_uri": " HTTP://id.example.test/jwks"}, "jwks_uri"},
		"several":   {provider, claims{"userinfo_endpoint": "http://a.test", "authorization_endpoint": "http://a.test"}, "authorization_endpoint, userinfo_endpoint"},
		"all http":  {"http://id.example.test", claims{"token_endpoint": "http://id.example.test/token"}, ""},
	} {
		doc := yamlrt.Map{}
		for k, v := range c.doc {
			doc = append(doc, yamlrt.Item{Key: k, Value: v})
		}
		spec := PlainAddresses(c.at, doc)
		if (spec == nil) != (c.want == "") || spec != nil && spec.Params[0].Value != c.want {
			t.Errorf("%s: %+v", name, spec)
		}
	}
	body, _ := json.Marshal(claims{"issuer": provider, "authorization_endpoint": provider + "/a", "token_endpoint": "http://id.example.test/token"})
	for _, c := range []struct {
		name, more, logged string
		sent               bool
	}{
		{"not set", "", "names http addresses: token_endpoint", false},
		{"off", "oidc_allow_http: false\n", "names http addresses: token_endpoint", false},
		{"on", "oidc_allow_http: true\n", "because oidc_allow_http is on: token_endpoint", true},
	} {
		s := openSite(t, settingsWith(provider, c.more), nil)
		s.api.Reach = &reach.Client{Getter: &scripted{answer: func(*reach.Request) *reach.Response { return &reach.Response{Status: 200, Body: body} }}, Resolver: names{}}
		w := s.browser().get("/auth/oidc/login")
		if to := w.Header().Get("Location"); w.Code != 302 || strings.HasPrefix(to, provider) != c.sent {
			t.Errorf("%s: %d %q", c.name, w.Code, to)
		}
		if !strings.Contains(s.logs.String(), c.logged) {
			t.Errorf("%s: the log does not say why\n%s", c.name, s.logs.String())
		}
	}
}

func TestCallbacksAreLimitedPerAddress(t *testing.T) {
	p := newProvider(t)
	s := newSite(t, p, "", nil)
	waiting := s.browser()
	q := waiting.start(p)
	codes := map[int]int{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			w := s.browser().get("/auth/oidc/callback?state=x&code=y")
			mu.Lock()
			codes[w.Code]++
			mu.Unlock()
		})
	}
	if wg.Wait(); codes[302] != 30 || codes[429] != 20 {
		t.Fatalf("%v", codes)
	}
	w := waiting.finish(q)
	if w.Code != 429 || waiting.signedIn() || !strings.Contains(w.Body.String(), "30 per 1 minute") || !strings.Contains(w.Header().Get("Content-Type"), "text/html") || p.count("/token") != 0 {
		t.Fatalf("%d %s, %d codes sent", w.Code, w.Body, p.count("/token"))
	}
	s.ahead.Store(int64(61 * time.Second))
	if waiting.finish(q); !waiting.signedIn() {
		t.Errorf("the sign-in that waited is lost\n%s", s.logs.String())
	}
}

func TestEntraIssuers(t *testing.T) {
	const guid, ms = "9188040d-6c67-4c5b-b112-36a304b66dad", "https://login.microsoftonline.com"
	for _, c := range []struct {
		provider string
		issuer   any
		ok       bool
	}{
		{ms + "/contoso.onmicrosoft.com/v2.0", ms + "/" + guid + "/v2.0", true}, {ms + "/contoso.com", "https://sts.windows.net/" + guid + "/", true}, {"https://LOGIN.microsoftonline.com/contoso.com", ms + "/" + guid + "/v2.0", true},
		{ms + "/common/v2.0", ms + "/{tenantid}/v2.0", false}, {"https://idp.example.com", ms + "/" + guid + "/v2.0", false}, {"https://login.microsoftonline.com.evil.test/contoso.com", ms + "/" + guid + "/v2.0", false},
		{"https://evil.test/login.microsoftonline.com", ms + "/" + guid + "/v2.0", false}, {"https://user@login.microsoftonline.com/contoso.com", ms + "/" + guid + "/v2.0", false}, {ms + ":8443/contoso.com", ms + "/" + guid + "/v2.0", false},
		{"http://login.microsoftonline.com/contoso.com", ms + "/" + guid + "/v2.0", false}, {"https://login.microsoftonline.com./contoso.com", ms + "/" + guid + "/v2.0", false}, {`https://evil.test\@login.microsoftonline.com/x`, ms + "/" + guid + "/v2.0", false},
		{ms + "/contoso.com", ms + "/" + guid[1:] + "/v2.0", false}, {ms + "/contoso.com", ms + "/" + guid + "/v2.0/extra", false}, {ms + "/contoso.com", ms + "/" + guid + "/v2.0\n", false}, {ms + "/contoso.com", strings.ToUpper(ms + "/" + guid + "/v2.0"), false},
		{ms + "/contoso.com", "https://sts.windows.net/" + guid, false}, {ms + "/contoso.com", "", false}, {ms + "/contoso.com", nil, false}, {ms + "/contoso.com", []any{ms + "/" + guid + "/v2.0"}, false},
	} {
		if got := EntraTenant(c.issuer, c.provider); (got == guid) != c.ok || !c.ok && got != "" {
			t.Errorf("%s with %v: %q", c.provider, c.issuer, got)
		}
	}
}
