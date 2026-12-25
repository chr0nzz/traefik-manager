package gate

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

const unitKey = "unit-secret-key-0123456789abcdef0123456789"

type seen struct {
	body   []byte
	called bool
}

func unitGate(t *testing.T, yaml string, env map[string]string) (*Gate, *seen) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.yml")
	os.WriteFile(path, []byte(yaml), 0o600)
	e := map[string]string{"SETTINGS_PATH": path}
	for k, v := range env {
		e[k] = v
	}
	s := &seen{}
	g, err := New(Config{AppDir: dir, SecretKey: []byte(unitKey), LocaleDir: t.TempDir(),
		Getenv:   func(k string) string { return e[k] },
		Handlers: everywhere(noting{s}), Rates: &auth.RateStore{ConfigDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	return g, s
}

func sessionCookie(t *testing.T, s auth.Session) *http.Cookie {
	v, err := auth.NewSessionCodec([]byte(unitKey)).Encode(s, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: "session", Value: v}
}

const authed = "setup_complete: true\nauth_enabled: true\npassword_hash: x\n"

func signedIn(t *testing.T) *http.Cookie {
	return sessionCookie(t, auth.Session{"authenticated": true, "csrf_token": "tok", "last_active": float64(time.Now().Unix())})
}

func TestForwardedBodyIsIntact(t *testing.T) {
	g, s := unitGate(t, authed, nil)
	for _, tc := range []struct{ ctype, body string }{
		{"application/json", `{"csrf_token":"tok","a":"` + strings.Repeat("x", 100000) + `"}`},
		{"application/x-www-form-urlencoded", "csrf_token=tok&a=" + strings.Repeat("y", 1000)},
	} {
		r := httptest.NewRequest("POST", "/api/settings/theme", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", tc.ctype)
		r.AddCookie(signedIn(t))
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != 299 || string(s.body) != tc.body {
			t.Fatalf("%s: %d, body %d bytes of %d", tc.ctype, w.Code, len(s.body), len(tc.body))
		}
	}
}

func TestOddRequestsAreAnsweredByGo(t *testing.T) {
	g, s := unitGate(t, authed, nil)
	post := func(ctype, body string, header ...string) *http.Request {
		r := httptest.NewRequest("POST", "/api/settings/theme", strings.NewReader(body))
		r.Header.Set("Content-Type", ctype)
		for i := 0; i+1 < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		return r
	}
	const form, js = "application/x-www-form-urlencoded", "application/json"
	socket := func(path string) *http.Request {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Connection", "keep-alive, Upgrade")
		r.Header.Set("Upgrade", "websocket")
		return r
	}
	for name, c := range map[string]struct {
		r    *http.Request
		want int
	}{
		"broken multipart":      {post("multipart/form-data; boundary=b", "--b\r\n\r\n--b--\r\n"), 403},
		"large form":            {post(form, "csrf_token=tok&a="+strings.Repeat("z", maxFormBytes)), 403},
		"json NaN":              {post(js, `{"csrf_token":"tok","x":NaN}`), 403},
		"json NaN, header":      {post(js, `{"x":NaN}`, "X-Csrf-Token", "tok"), 299},
		"json number token":     {post(js, `{"csrf_token":12}`), 403},
		"json surrogate token":  {post(js, `{"csrf_token":"\ud800"}`), 403},
		"json list":             {post(js, `[{"csrf_token":"tok"}]`), 403},
		"json twice":            {post(js, `{"csrf_token":"bad","csrf_token":"tok"}`), 299},
		"json utf-16":           {post(js, "\xff\xfe{\x00\"\x00c\x00s\x00r\x00f\x00_\x00t\x00o\x00k\x00e\x00n\x00\"\x00:\x00\"\x00t\x00o\x00k\x00\"\x00}\x00"), 299},
		"other case":            {post(js, `{"CSRF_TOKEN":"tok"}`), 403},
		"many fields":           {post(form, strings.Repeat("a=1&", 5000)+"csrf_token=tok"), 299},
		"non-ascii token":       {post("", "", "X-CSRF-Token", "t\u00f6k"), 403},
		"web socket":            {socket("/nope"), 404},
		"web socket, no method": {socket("/api/settings/theme"), 400},
		"odd method":            {httptest.NewRequest("get", "/nope", nil), 400},
		"connect":               {httptest.NewRequest("CONNECT", "/nope", nil), 404},
		"not UTF-8":             {httptest.NewRequest("GET", "/nope%ff", nil), 404},
	} {
		c.r.AddCookie(signedIn(t))
		s.called = false
		w := httptest.NewRecorder()
		g.ServeHTTP(w, c.r)
		if w.Code != c.want || s.called != (c.want == 299) {
			t.Errorf("%s: %d, want %d", name, w.Code, c.want)
		}
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("OPTIONS", "/x", nil)
	r.URL.Path = "*"
	if g.ServeHTTP(w, r); w.Code != 400 {
		t.Errorf("OPTIONS *: %d", w.Code)
	}
}

func TestASessionNobodyMadeIsOver(t *testing.T) {
	g, s := unitGate(t, authed, nil)
	for name, sess := range map[string]auth.Session{
		"epoch": {"authenticated": true, "epoch": "x", "last_active": float64(time.Now().Unix())}, "visit": {"authenticated": true, "last_active": "x"},
		"epoch list": {"authenticated": true, "epoch": []any{1}, "last_active": float64(time.Now().Unix())},
	} {
		r := httptest.NewRequest("GET", "/api/routes", nil)
		r.AddCookie(sessionCookie(t, sess))
		w := httptest.NewRecorder()
		if g.ServeHTTP(w, r); w.Code != 401 || s.called || !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
			t.Errorf("%s: %d, forwarded %v, cookie %q", name, w.Code, s.called, w.Header().Get("Set-Cookie"))
		}
	}
}

func TestRefusalBasics(t *testing.T) {
	g, s := unitGate(t, authed, map[string]string{"COOKIE_SECURE": "true"})
	r := httptest.NewRequest("POST", "/api/settings/theme", strings.NewReader("{}"))
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(sessionCookie(t, auth.Session{"authenticated": true, "csrf_token": "tok", "_permanent": true,
		"last_active": float64(time.Now().Unix())}))
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	if s.called || w.Code != 403 {
		t.Fatalf("%d", w.Code)
	}
	ck := w.Header().Get("Set-Cookie")
	if !strings.Contains(ck, "; Expires=") || !strings.Contains(ck, "; Secure; HttpOnly; Path=/; SameSite=Lax") {
		t.Fatalf("cookie %q", ck)
	}
	if w.Header().Get("Strict-Transport-Security") == "" || w.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatal("security headers")
	}
	h := httptest.NewRequest("HEAD", "/api/routes", nil)
	w = httptest.NewRecorder()
	g.ServeHTTP(w, h)
	if w.Code != 401 || w.Body.Len() != 0 || w.Header().Get("Content-Length") == "0" {
		t.Fatalf("HEAD %d %q %q", w.Code, w.Body.String(), w.Header().Get("Content-Length"))
	}
}

func TestBasePath(t *testing.T) {
	g, s := unitGate(t, authed, map[string]string{"BASE_PATH": "/tm/"})
	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("GET", "/tm/", nil))
	if w.Code != 302 || w.Header().Get("Location") != "/tm/login?next=/" {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Location"))
	}
	r := httptest.NewRequest("POST", "/tm/api/settings/theme", strings.NewReader("{}"))
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(sessionCookie(t, auth.Session{"authenticated": true, "epoch": 5, "csrf_token": "tok"}))
	w = httptest.NewRecorder()
	g.ServeHTTP(w, r)
	if ck := w.Header().Get("Set-Cookie"); !strings.Contains(ck, "Path=/tm;") || !strings.Contains(ck, "Max-Age=0") {
		t.Fatalf("cookie %q", ck)
	}
	w = httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("GET", "/other", nil))
	if s.called || w.Code != 404 {
		t.Fatalf("path outside the base path: %d", w.Code)
	}
	for _, bad := range []string{"tm", "//tm", "http://x/tm"} {
		if basePath(bad) != "" {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestClientIPAndLogs(t *testing.T) {
	var info, warn bytes.Buffer
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.yml")
	os.WriteFile(path, []byte(authed), 0o600)
	env := map[string]string{"SETTINGS_PATH": path}
	g, err := New(Config{AppDir: dir, SecretKey: []byte(unitKey), LocaleDir: dir, Getenv: func(k string) string { return env[k] },
		Info: log.New(&info, "", 0), Warn: log.New(&warn, "", 0), Handlers: everywhere(sentinel{}), Rates: &auth.RateStore{ConfigDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/api/settings/theme", strings.NewReader("{}"))
	r.RemoteAddr = "172.18.0.2:5000"
	r.Header.Set("X-Forwarded-For", "203.0.113.9, 198.51.100.7")
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(signedIn(t))
	g.ServeHTTP(httptest.NewRecorder(), r)
	if !strings.Contains(warn.String(), "CSRF check failed from 198.51.100.7") {
		t.Fatalf("warn %q", warn.String())
	}
	r.RemoteAddr = "203.0.113.50:5000"
	warn.Reset()
	g.ServeHTTP(httptest.NewRecorder(), r)
	if !strings.Contains(warn.String(), "from 203.0.113.50") {
		t.Fatalf("untrusted peer used X-Forwarded-For: %q", warn.String())
	}
	if !strings.Contains(warn.String(), "Forwarding headers from 203.0.113.50 were ignored because it is not in TRUSTED_PROXIES") {
		t.Fatalf("untrusted forwarding not reported: %q", warn.String())
	}
	if strings.Contains(info.String()+warn.String(), "tok") {
		t.Fatal("token in logs")
	}
}

func TestBadInactivity(t *testing.T) {
	_, err := New(Config{SecretKey: []byte(unitKey), Getenv: func(k string) string {
		if k == "INACTIVITY_TIMEOUT_MINUTES" {
			return "soon"
		}
		return ""
	}})
	if err == nil {
		t.Fatal("bad INACTIVITY_TIMEOUT_MINUTES accepted")
	}
}

func TestAPIKeyCache(t *testing.T) {
	h, _ := auth.HashPassword("legacy-key")
	g, s := unitGate(t, authed+"api_keys: [{name: a, hash: '"+h+"', preview: p}]\n", nil)
	for i := 0; i < 3; i++ {
		r := httptest.NewRequest("GET", "/api/routes", nil)
		r.Header.Set("X-Api-Key", "legacy-key")
		s.called = false
		g.ServeHTTP(httptest.NewRecorder(), r)
		if !s.called {
			t.Fatal("legacy bcrypt key refused")
		}
	}
	r := httptest.NewRequest("GET", "/api/routes", nil)
	r.Header.Set("X-Api-Key", "other")
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("wrong key: %d", w.Code)
	}
}

func TestQuotePlus(t *testing.T) {
	for in, want := range map[string]string{
		"/delete/a b": "/delete/a+b", "/delete/café": "/delete/caf%C3%A9", "/delete/x?y": "/delete/x?y",
		"/delete/x&y=1": "/delete/x%26y%3D1", "/delete/!$'()*,:;@~+=": "/delete/!$'()*,:;@~%2B%3D", "/%": "/%25",
	} {
		if got := quotePlus(in); got != want {
			t.Errorf("%q: %q want %q", in, got, want)
		}
	}
}
