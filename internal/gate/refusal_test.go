package gate

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

func TestARefusalKeepsItsFirstReasonAndIsEscaped(t *testing.T) {
	g, _ := unitGate(t, authed, nil)
	for path, ctype := range map[string]string{"/api/settings/theme": "application/json", "/login": "text/html; charset=utf-8"} {
		c := &Call{q: g.prepare(httptest.NewRequest("POST", path, nil))}
		if c.Refused() {
			t.Fatal("refused before a reason")
		}
		if r := c.Refusal(); r.Status != 503 || !strings.Contains(string(r.Body), "Try again") {
			t.Errorf("%s without a reason: %d %s", path, r.Status, r.Body)
		}
		if c.RefuseField("<b>name</b>") || c.Refuse(413, CodeTooLarge, "second") || c.RefuseWith(NotFound()) || c.RefuseObject() {
			t.Error("a refusal says it is none")
		}
		r := c.Refusal()
		if !c.Refused() || r.Status != 400 || r.Ctype != ctype || !strings.Contains(string(r.Body), "name") || strings.Contains(string(r.Body), "second") {
			t.Errorf("%s: %d %q %s", path, r.Status, r.Ctype, r.Body)
		}
		if ctype != "application/json" && strings.Contains(string(r.Body), "<b>") {
			t.Errorf("%s is not escaped: %s", path, r.Body)
		}
	}
}

func TestATokenOutsideASCIINeverFits(t *testing.T) {
	g, _ := unitGate(t, authed, nil)
	for token, want := range map[string]bool{"abc": true, "\u00e9": false} {
		r := httptest.NewRequest("POST", "/api/settings/theme", nil)
		r.Header.Set("X-CSRF-Token", token)
		r.AddCookie(sessionCookie(t, auth.Session{"csrf_token": token}))
		if got := g.prepare(r).csrfOK(); got != want {
			t.Errorf("%q: %v", token, got)
		}
	}
}
