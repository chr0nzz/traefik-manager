package confirm

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

func TestSilentFlagTruthiness(t *testing.T) {
	now := time.Unix(1766100000, 0)
	recent := now.Add(-time.Minute).UTC().Format("2006-01-02T15:04:05.000000+00:00")
	cases := []struct {
		v      any
		silent bool
	}{
		{nil, false}, {false, false}, {true, true}, {"", false}, {"x", true},
		{[]any{}, false}, {[]any{1}, true}, {map[string]any{}, false}, {map[string]any{"a": 1}, true},
		{json.Number("0"), false}, {json.Number("0.0"), false}, {json.Number("2"), true},
		{float64(0), false}, {1.5, true}, {0, false}, {3, true}, {int64(0), false}, {int64(7), true},
		{struct{}{}, true},
	}
	for _, c := range cases {
		sess := auth.Session{"oidc_silent": c.v, "login_time": recent, SignedInAgain: true}
		if got := signedInRecently(sess, now, time.UTC); got == c.silent {
			t.Errorf("oidc_silent=%#v: recent %v", c.v, got)
		}
	}
}

func TestOnlyASignInThatWasAskedForConfirms(t *testing.T) {
	now := time.Unix(1766100000, 0)
	for name, c := range map[string]struct {
		more auth.Session
		ok   bool
	}{
		"plain": {nil, false}, "finished": {auth.Session{SignedInAgain: true}, true}, "off": {auth.Session{SignedInAgain: false}, false}, "started": {auth.Session{SignInAgainStarted: int64(1766099990)}, false},
		"a time": {auth.Session{SignedInAgain: json.Number("1766099990")}, false}, "a text": {auth.Session{SignedInAgain: "true"}, false}, "silent": {auth.Session{SignedInAgain: true, "oidc_silent": true}, false},
	} {
		sess := auth.Session{"auth_method": "oidc", "login_time": now.Add(-time.Minute).UTC().Format("2006-01-02T15:04:05.000000+00:00")}
		for k, v := range c.more {
			sess[k] = v
		}
		a, err := Check(Request{Action: "apikey_create", Caller: Caller{OIDCActive: true, Session: sess}, Now: now, Location: time.UTC, T: nullT{}})
		if err != nil || (a == nil) != c.ok {
			t.Errorf("%s: %+v %v", name, a, err)
		}
	}
}

func TestRefusalUsesMessageCode(t *testing.T) {
	a := Refusal("confirm_unavailable", Info{Required: true}, nullT{}, "confirm_secret_unreadable")
	var body map[string]any
	if err := json.Unmarshal(a.Body, &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != "confirm_unavailable" || body["error"] == "" || a.Status != 403 || a.Failure != "" {
		t.Errorf("%d %s", a.Status, a.Body)
	}
}

func TestNilLoggersAreQuiet(t *testing.T) {
	a, err := Check(Request{Action: "otp_disable", Caller: Caller{AuthEnabled: true}, T: nullT{}})
	if err != nil || a == nil || a.Status != 403 {
		t.Fatalf("%v %v", a, err)
	}
}

type nullT struct{}

func (nullT) Gettext(s string) string { return s }
