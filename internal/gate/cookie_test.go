package gate

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

type setter map[string]any

func (setter) Prepare(*Call) bool    { return true }
func (setter) Limits(*Call) []*Limit { return nil }
func (s setter) Serve(c *Call) Reply {
	for k, v := range s {
		c.Set(k, v)
	}
	return Reply{Status: 200}
}

func TestCookiesNobodyCanReadAreAVisitorWithoutAWord(t *testing.T) {
	g, s := unitGate(t, authed, nil)
	var logs bytes.Buffer
	g.info, g.warn, g.errl = log.New(&logs, "", 0), log.New(&logs, "", 0), log.New(&logs, "", 0)
	good := signedIn(t).Value
	stale, _ := auth.NewSessionCodec([]byte(unitKey)).Encode(auth.Session{"authenticated": true}, time.Now().Add(-auth.SessionLifetime-time.Hour))
	rekeyed, _ := auth.NewSessionCodec([]byte("the key before SECRET_KEY changed")).Encode(auth.Session{"authenticated": true}, time.Now())
	for name, value := range map[string]string{"v1": "eyJhdXRoZW50aWNhdGVkIjp0cnVlfQ.aUR2YA.c2lnbmF0dXJlLXNpZ25hdHVyZQ", "cut": good[:len(good)-3], "expired": stale, "another key": rekeyed, "text": "hello"} {
		r := httptest.NewRequest("GET", "/api/auth/otp/status", nil)
		r.RemoteAddr = "127.0.0.1:1"
		r.AddCookie(&http.Cookie{Name: "session", Value: value})
		w := httptest.NewRecorder()
		if g.ServeHTTP(w, r); w.Code != 401 || s.called {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	if logs.Len() > 0 {
		t.Errorf("logged: %s", logs.String())
	}
}

func TestASessionThatDoesNotFitLosesTheSparePartsFirst(t *testing.T) {
	g, _ := unitGate(t, authed, nil)
	var warn bytes.Buffer
	g.warn = log.New(&warn, "", 0)
	long := strings.Repeat("/long", 700)
	for name, c := range map[string]struct {
		set        setter
		kept, gone []string
		sent       bool
	}{
		"messages": {setter{"_flashes": []any{[]any{"error", long}}, "otp_next": "/x"}, []string{"otp_next", "authenticated"}, []string{"_flashes"}, true},
		"target":   {setter{"_flashes": []any{[]any{"error", "x"}}, "otp_next": long}, []string{"authenticated", "csrf_token"}, []string{"otp_next"}, true},
		"other":    {setter{"something": long}, nil, nil, false},
	} {
		warn.Reset()
		g.handlers["api_otp_status"] = c.set
		r := httptest.NewRequest("GET", "/api/auth/otp/status", nil)
		r.AddCookie(signedIn(t))
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		cookies := w.Result().Cookies()
		if len(cookies) > 0 != c.sent || strings.Contains(warn.String(), "was not sent") == c.sent {
			t.Errorf("%s: %d cookies, %s", name, len(cookies), warn.String())
			continue
		}
		if !c.sent {
			continue
		}
		s, err := g.codec.Decode(cookies[0].Value, time.Now())
		for _, k := range c.kept {
			if err != nil || !s.Has(k) {
				t.Errorf("%s: %s is gone, %v", name, k, err)
			}
		}
		for _, k := range c.gone {
			if s.Has(k) {
				t.Errorf("%s: %s is still there", name, k)
			}
		}
	}
}

func TestACookieIsValidUntilItExpiresOrTheEpochGoesUp(t *testing.T) {
	g, s := unitGate(t, authed, nil)
	kept := signedIn(t)
	for range 2 {
		r := httptest.NewRequest("GET", "/api/auth/otp/status", nil)
		r.AddCookie(kept)
		s.called = false
		if g.ServeHTTP(httptest.NewRecorder(), r); !s.called {
			t.Error("refused")
		}
	}
}
