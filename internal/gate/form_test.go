package gate

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

func TestRedirectAddressLikeWerkzeug(t *testing.T) {
	for in, want := range map[string]string{
		"/x?a=1&b=2#c?d":        "/x?a=1&b=2#c?d",
		"/x?":                   "/x",
		"/x?#":                  "/x",
		"/x##a":                 "/x##a",
		"/a b\"<>\\^`{|}~[]":    "/a%20b%22%3C%3E%5C%5E%60%7B%7C%7D~%5B%5D",
		"/\u00e9?\u00e9#\u00e9": "/%C3%A9?%C3%A9#%C3%A9",
		"/%2F/%zz":              "/%2F/%zz",
		"https://id.test/a?b":   "https://id.test/a?b",
	} {
		if got := Redirect(in).Header.Get("Location"); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestFormTakesTheFirstValue(t *testing.T) {
	f, ok := formFields([]byte("a=1&a=2&b=&c=%C3%A9+x"))
	if !ok || f.Get("a") != "1" || f.Get("c") != "\u00e9 x" || f.Get("d") != "" {
		t.Fatalf("%v %v", f, ok)
	}
	if _, found := f.Lookup("b"); !found {
		t.Error("an empty field is lost")
	}
	for body, want := range map[string]string{"a=%ff": "%FF", "a=%": "%", "a=%z1": "%z1", "a=1;b=2": "1;b=2", "%61=x": "x", "a=%C3": "%C3", strings.Repeat("b&", 5000) + "a=9": "9"} {
		if f, ok := formFields([]byte(body)); !ok || f.Get("a") != want {
			t.Errorf("%.20q: %q %v, want %q", body, f.Get("a"), ok, want)
		}
	}
	if _, ok := formFields([]byte("a=\xff")); ok {
		t.Error("bytes that are not UTF-8 are read")
	}
}

type checksToken struct{}

func (checksToken) Prepare(*Call) bool    { return true }
func (checksToken) Limits(*Call) []*Limit { return nil }
func (checksToken) Serve(c *Call) Reply {
	if r := c.CSRFRefusal(); r != nil {
		return *r
	}
	return Reply{Status: http.StatusOK}
}

func TestATokenThatCannotBeReadIsRefused(t *testing.T) {
	for token, want := range map[string]int{"tok": 200, "%C3%A9": 403, "": 403} {
		dir := t.TempDir()
		path := filepath.Join(dir, "manager.yml")
		os.WriteFile(path, []byte("auth_enabled: true\n"), 0o600)
		g, err := New(Config{AppDir: dir, SecretKey: []byte("k"), Getenv: func(k string) string { return map[string]string{"SETTINGS_PATH": path}[k] },
			Rates: &auth.RateStore{ConfigDir: dir}, Handlers: map[string]Handler{"login": checksToken{}}})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/login", strings.NewReader("csrf_token="+token))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		cookie, _ := auth.NewSessionCodec([]byte("k")).Encode(auth.Session{"csrf_token": "tok"}, time.Now())
		r.AddCookie(&http.Cookie{Name: "session", Value: cookie})
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%q: %d, want %d", token, w.Code, want)
		}
	}
}
