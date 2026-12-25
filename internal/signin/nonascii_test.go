package signin

import (
	"net/url"
	"testing"
)

func TestPasswordsOutsideASCIIAreCompared(t *testing.T) {
	const strange = "Pässwört-日本-1"
	for name, c := range map[string]struct {
		env, typed string
		in         bool
	}{
		"typed, not right":     {"Plain-Admin-1", strange, false},
		"set and typed":        {strange, strange, true},
		"set, another typed":   {strange, "Plain-Admin-1", false},
		"set, nearly the same": {strange, "Passwort-日本-1", false},
		"stored one, typed":    {"", strange, false},
	} {
		s := newSite(t, "", map[string]string{"ADMIN_PASSWORD": c.env})
		b := s.browser("203.0.113.1")
		if w := b.signIn(c.typed); w.Code >= 500 || b.signedIn() != c.in {
			t.Errorf("%s: %d, signed in %v", name, w.Code, b.signedIn())
		}
	}
	s := newSite(t, "must_change_password: true\n", nil)
	b := s.browser("203.0.113.1")
	b.signIn(password)
	b.send("GET", "/force-change-password", nil)
	wantTarget(t, b.send("POST", "/force-change-password", url.Values{"csrf_token": {b.token()}, "new_password": {strange}, "confirm_password": {strange}}), "/")
	if again := s.browser("203.0.113.2"); again.signIn(strange).Code != 302 || !again.signedIn() {
		t.Error("the new password does not sign in")
	}
}
