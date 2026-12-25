package auth

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var sessionNow = time.Unix(1766100000, 0)

func encoded(t *testing.T, key []byte, s Session, at time.Time) string {
	t.Helper()
	out, err := NewSessionCodec(key).Encode(s, at)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func rawCookie(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestASessionKeepsItsTypes(t *testing.T) {
	in := Session{"authenticated": true, "epoch": int64(4), "last_active": 1766099880.25, "whole": 3.0, "tiny": 1e-07, "big": json.Number("12345678901234567890"),
		"otp_next": "/routes?q=caf\u00e9 \u2603 \U0001F600\"\\\n", "none": nil, "list": []any{"a", int64(1), 2.0, []any{}}, "_flashes": []any{[]any{"error", "<b>"}}}
	out, err := NewSessionCodec(testKey).Decode(encoded(t, testKey, in, sessionNow), sessionNow)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := PyJSON(in)
	got, _ := PyJSON(out)
	if !bytes.Equal(got, want) || !strings.Contains(string(got), `"whole":3.0`) || !strings.Contains(string(got), `"epoch":4,`) {
		t.Errorf("%s\nwant %s", got, want)
	}
	if n, ok := out.Int("epoch"); !ok || n != 4 {
		t.Errorf("epoch %v %v", n, ok)
	}
	if _, ok := out.Int("whole"); ok {
		t.Error("a float is a whole number now")
	}
	if f, ok := out.Number("last_active"); !ok || f != 1766099880.25 {
		t.Errorf("last_active %v", f)
	}
}

func TestACookieShowsNothingAndIsNewEveryTime(t *testing.T) {
	s := Session{"authenticated": true, "csrf_token": strings.Repeat("c", 64), "otp_pending_secret": "JBSWY3DPEHPK3PXP"}
	a, b := encoded(t, testKey, s, sessionNow), encoded(t, testKey, s, sessionNow)
	if a == b {
		t.Error("the same session gives the same cookie")
	}
	for _, c := range []string{a, b} {
		raw := string(rawCookie(t, c))
		for _, part := range []string{"JBSWY", "csrf", "ccccc", "authenticated", "{"} {
			if part != "{" && strings.Contains(raw, part) || strings.Contains(c, part) {
				t.Errorf("%q can be read in the cookie", part)
			}
		}
		if strings.ContainsAny(c, ".+/=; ") {
			t.Errorf("letters v1 or a browser could take apart: %s", c)
		}
	}
}

func TestEveryChangedCookieIsRefused(t *testing.T) {
	c := NewSessionCodec(testKey)
	good := encoded(t, testKey, Session{"authenticated": true}, sessionNow)
	other := encoded(t, testKey, Session{"authenticated": false, "csrf_token": "x"}, sessionNow)
	raw, second := rawCookie(t, good), rawCookie(t, other)
	enc := base64.RawURLEncoding.EncodeToString
	bad := map[string]string{"empty": "", "of another key": encoded(t, []byte(strings.Repeat("x", 64)), Session{"authenticated": true}, sessionNow),
		"start of one, end of another": enc(append(append([]byte{}, raw[:13]...), second[13:]...)), "tag of another": enc(append(append([]byte{}, raw[:len(raw)-16]...), second[len(second)-16:]...)),
		"padding": good + "=", "a line": good[:10] + "\n" + good[10:], "a byte more": enc(append(append([]byte{}, raw...), 0)), "not base64": "%%%", "too long": strings.Repeat("A", 1<<20),
		"of Flask": "eyJhdXRoZW50aWNhdGVkIjp0cnVlfQ.aUR2YA.c2lnbmF0dXJlLXNpZ25hdHVyZQ"}
	for i := range raw {
		for _, bit := range []byte{1, 128} {
			changed := bytes.Clone(raw)
			changed[i] ^= bit
			bad["byte "+string(rune('0'+i%10))+enc([]byte{byte(i), bit})] = enc(changed)
		}
		bad["cut "+enc([]byte{byte(i)})] = enc(raw[:i])
	}
	for i := range good {
		bad["text cut "+enc([]byte{byte(i)})] = good[:i]
	}
	for name, cookie := range bad {
		if s, err := c.Decode(cookie, sessionNow); err == nil || s != nil {
			t.Errorf("%s: %v", name, s)
		}
	}
	if len(bad) < 150 {
		t.Errorf("%d cookies", len(bad))
	}
}

func TestTheLastLetterOfACookieIsChecked(t *testing.T) {
	for n := range 4 {
		good := encoded(t, testKey, Session{"a": strings.Repeat("x", n)}, sessionNow)
		same := 0
		for _, last := range "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_" {
			if _, err := NewSessionCodec(testKey).Decode(good[:len(good)-1]+string(last), sessionNow); err == nil {
				same++
			}
		}
		if same != 1 {
			t.Errorf("%d cookies are one session", same)
		}
	}
}

func TestASessionEnds(t *testing.T) {
	c := NewSessionCodec(testKey)
	cookie := encoded(t, testKey, Session{"a": 1}, sessionNow)
	for after, ok := range map[time.Duration]bool{0: true, SessionLifetime: true, SessionLifetime + time.Second: false, -time.Second: false, 1000 * SessionLifetime: false} {
		if _, err := c.Decode(cookie, sessionNow.Add(after)); (err == nil) != ok {
			t.Errorf("after %v: %v", after, err)
		}
	}
}

func TestTwoProcessesWithOneKeyShareSessions(t *testing.T) {
	cookie := encoded(t, testKey, Session{"a": "b"}, sessionNow)
	if s, err := NewSessionCodec(bytes.Clone(testKey)).Decode(cookie, sessionNow); err != nil || !reflect.DeepEqual(s, Session{"a": "b"}) {
		t.Errorf("%v %v", s, err)
	}
}

func TestTheVersionOfACookieIsPartOfWhatIsSigned(t *testing.T) {
	label := sessionLabel
	defer func() { sessionLabel = label }()
	cookie := encoded(t, testKey, Session{"a": "b"}, sessionNow)
	sessionLabel = []byte{sessionVersion + 1}
	if _, err := NewSessionCodec(testKey).Decode(cookie, sessionNow); err == nil {
		t.Error("the version is not part of what is signed")
	}
}

func TestACookieMadeOutsideThisCodeIsRead(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "cookie.json"))
	if err != nil {
		t.Fatal(err)
	}
	var made struct {
		Key    string `json:"secret_key"`
		At     int64  `json:"at"`
		Values string `json:"values"`
		Cookie string `json:"cookie"`
	}
	if err := json.Unmarshal(b, &made); err != nil {
		t.Fatal(err)
	}
	s, err := NewSessionCodec([]byte(made.Key)).Decode(made.Cookie, time.Unix(made.At, 0))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := PyJSON(s); string(got) != made.Values {
		t.Errorf("%s, want %s", got, made.Values)
	}
	if _, err := NewSessionCodec([]byte(made.Key)).Decode(made.Cookie, time.Unix(made.At-1, 0)); err == nil {
		t.Error("the time in the cookie is not read")
	}
}

func TestASessionThatIsTooLargeIsAnError(t *testing.T) {
	c := NewSessionCodec(testKey)
	size := 0
	for n := 2800; n < 3100; n++ {
		cookie, err := c.Encode(Session{"a": strings.Repeat("x", n)}, sessionNow)
		if err == nil {
			size = len(cookie)
			if _, err := c.Decode(cookie, sessionNow); err != nil {
				t.Fatalf("%d letters: sent, but not read: %v", n, err)
			}
			continue
		}
		if !errors.Is(err, ErrSessionTooLarge) {
			t.Fatal(err)
		}
	}
	if size < maxSessionCookie-4 || size > maxSessionCookie {
		t.Errorf("the largest cookie has %d letters", size)
	}
}
