package authapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"golang.org/x/crypto/bcrypt"
)

const (
	firstSecret = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"
	rightPass   = "Right-Pass-1"
	replaceKey  = "replace-secret-key-0123456789abcd"
)

type browser struct {
	t      *testing.T
	gate   *gate.Gate
	store  *settings.Store
	cookie string
	header map[string]string
}

func newBrowser(t *testing.T, more string, env map[string]string) *browser {
	t.Helper()
	dir := t.TempDir()
	hash, _ := bcrypt.GenerateFromPassword([]byte(rightPass), 4)
	os.WriteFile(filepath.Join(dir, "manager.yml"), []byte("setup_complete: true\nauth_enabled: true\npassword_hash: '"+string(hash)+"'\nsession_epoch: 0\n"+more), 0o600)
	all := map[string]string{"SETTINGS_PATH": filepath.Join(dir, "manager.yml"), "SECRET_KEY": replaceKey, "OTP_ENCRYPTION_KEY": "H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E="}
	for k, v := range env {
		all[k] = v
	}
	getenv := func(k string) string { return all[k] }
	lookup := func(k string) (string, bool) { v, ok := all[k]; return v, ok }
	loc := localeDir(t)
	cats := i18n.Load(loc)
	store := &settings.Store{Path: all["SETTINGS_PATH"], Env: lookup, Secrets: &auth.Secrets{ConfigDir: dir, Getenv: getenv}, Catalogs: cats}
	api := &API{Settings: store, Notify: &notify.Store{Path: filepath.Join(dir, "notifications.yml"), Settings: store, Catalogs: cats}, Random: CryptoRandom{}, Lookup: lookup}
	g, err := gate.New(gate.Config{AppDir: dir, SecretKey: []byte(replaceKey), Getenv: getenv, LocaleDir: loc, Handlers: api.Handlers(), Rates: &auth.RateStore{ConfigDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	b := &browser{t: t, gate: g, store: store}
	b.signIn(nil)
	return b
}

func (b *browser) signIn(more auth.Session) {
	s := auth.Session{"authenticated": true, "epoch": int64(0), "last_active": float64(time.Now().Unix()), "csrf_token": "tok"}
	for k, v := range more {
		s[k] = v
	}
	b.cookie, _ = auth.NewSessionCodec([]byte(replaceKey)).Encode(s, time.Now())
}

func (b *browser) post(path, body string) (int, map[string]any) {
	b.t.Helper()
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.RemoteAddr = "203.0.113.9:1000"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-CSRF-Token", "tok")
	for k, v := range b.header {
		r.Header.Set(k, v)
	}
	r.AddCookie(&http.Cookie{Name: "session", Value: b.cookie})
	w := httptest.NewRecorder()
	b.gate.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.Name == "session" {
			b.cookie = c.Value
		}
	}
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (b *browser) stored() (any, any) {
	s := b.store.Load()
	return get(s, "otp_secret", nil), get(s, "otp_enabled", nil)
}

func (b *browser) enable(secret string) int {
	code, _ := b.post("/api/auth/otp/enable", `{"code":"`+codeOf(secret)+`"}`)
	return code
}

func codeOf(secret string) string {
	code, _ := auth.TOTPAt(secret, time.Now())
	return code
}

func confirmed(password, code string) string {
	b, _ := json.Marshal(map[string]string{"confirm_password": password, "confirm_otp": code})
	return string(b)
}

const withOTP = "otp_enabled: true\notp_secret: " + firstSecret + "\n"

func TestTheFirstSetupOf2FAAsksNothing(t *testing.T) {
	for _, body := range []string{"", "{}", "{", `{"a":NaN}`, `[1]`, confirmed("wrong", "1")} {
		b := newBrowser(t, "", nil)
		code, out := b.post("/api/auth/otp/setup", body)
		secret, _ := out["secret"].(string)
		if code != 200 || secret == "" {
			t.Fatalf("%q: %d %v", body, code, out)
		}
		if code := b.enable(secret); code != 200 {
			t.Errorf("%q: enable %d", body, code)
		}
		if now, on := b.stored(); now != secret || on != true {
			t.Errorf("%q: stored %v %v", body, now, on)
		}
	}
}

func TestAnother2FASecretNeedsTheConfirmation(t *testing.T) {
	for name, c := range map[string]struct {
		more, body, code string
		env              map[string]string
		session          auth.Session
		header           map[string]string
	}{
		"nothing":               {withOTP, "{}", "confirm_required", nil, nil, nil},
		"no body":               {withOTP, "", "confirm_required", nil, nil, nil},
		"not json":              {withOTP, "{", "confirm_required", nil, nil, nil},
		"password only":         {withOTP, confirmed(rightPass, ""), "confirm_otp_required", nil, nil, nil},
		"wrong password":        {withOTP, confirmed("Wrong-Pass-9", codeOf(firstSecret)), "confirm_invalid", nil, nil, nil},
		"wrong code":            {withOTP, confirmed(rightPass, "abcdef"), "confirm_invalid", nil, nil, nil},
		"ADMIN_PASSWORD":        {withOTP, confirmed(rightPass, codeOf(firstSecret)), "confirm_invalid", map[string]string{"ADMIN_PASSWORD": "Admin-Pass-1"}, nil, nil},
		"unreadable secret":     {"otp_enabled: true\notp_secret: ''\n", confirmed(rightPass, "123456"), "confirm_unavailable", nil, nil, nil},
		"old single sign-on":    {withOTP + "oidc_enabled: true\n", "{}", "confirm_required", nil, auth.Session{"auth_method": "oidc", "oidc_reauth": true, "login_time": "2020-01-01T00:00:00+00:00"}, nil},
		"an own pending secret": {withOTP, "{}", "confirm_required", nil, auth.Session{pendingSecret: "KRSXG5CTMVRXEZLUKRSXG5CTMVRXEZLU"}, nil},
	} {
		b := newBrowser(t, c.more, c.env)
		b.signIn(c.session)
		b.header = c.header
		before, _ := b.stored()
		status, out := b.post("/api/auth/otp/setup", c.body)
		if status != 403 || out["code"] != c.code || out["secret"] != nil {
			t.Errorf("%s: %d %v", name, status, out)
		}
		disable, asked := newBrowser(t, c.more, c.env).same(c.session).post("/api/auth/otp/disable", c.body)
		if disable != status || asked["code"] != out["code"] || asked["error"] != out["error"] {
			t.Errorf("%s: switching off answers %d %v, setting up %d %v", name, disable, asked, status, out)
		}
		if code := b.enable("KRSXG5CTMVRXEZLUKRSXG5CTMVRXEZLU"); code != 400 {
			t.Errorf("%s: enable %d", name, code)
		}
		if now, on := b.stored(); now != before || on != true {
			t.Errorf("%s: stored %v %v", name, now, on)
		}
	}
}

func (b *browser) same(s auth.Session) *browser {
	b.signIn(s)
	return b
}

func TestAnAPIKeyCannotStartAnother2FASecret(t *testing.T) {
	key := "tm_test_key_0123456789abcdef"
	b := newBrowser(t, withOTP+"api_keys:\n- {id: a, name: a, hash: '"+auth.HashAPIKey(key)+"', preview: tm_t}\n", nil)
	b.header = map[string]string{"X-Api-Key": key}
	if status, out := b.post("/api/auth/otp/setup", confirmed(rightPass, codeOf(firstSecret))); status != 403 || out["secret"] != nil {
		t.Errorf("%d %v", status, out)
	}
}

func TestAConfirmedSecretReplacesTheOldOneOnce(t *testing.T) {
	b := newBrowser(t, withOTP, nil)
	status, out := b.post("/api/auth/otp/setup", confirmed(rightPass, codeOf(firstSecret)))
	second, _ := out["secret"].(string)
	if status != 200 || second == "" {
		t.Fatalf("%d %v", status, out)
	}
	if now, _ := b.stored(); now != firstSecret {
		t.Fatalf("stored before the code: %v", now)
	}
	kept := b.cookie
	if code := b.enable(second); code != 200 {
		t.Fatalf("enable %d", code)
	}
	if now, on := b.stored(); now != second || on != true {
		t.Fatalf("stored %v %v", now, on)
	}
	status, out = b.post("/api/auth/otp/setup", confirmed(rightPass, codeOf(second)))
	third, _ := out["secret"].(string)
	if status != 200 || b.enable(third) != 200 {
		t.Fatalf("a third secret: %d %v", status, out)
	}
	b.cookie = kept
	if code := b.enable(second); code != 400 {
		t.Errorf("an old cookie brings its secret back: %d", code)
	}
	if now, _ := b.stored(); now != third {
		t.Errorf("stored %v", now)
	}
}

func TestASetupFromBefore2FAWasOnDoesNotReplaceIt(t *testing.T) {
	b := newBrowser(t, "", nil)
	_, mine := b.post("/api/auth/otp/setup", "")
	early := b.cookie
	b.signIn(nil)
	_, other := b.post("/api/auth/otp/setup", "")
	if code := b.enable(other["secret"].(string)); code != 200 {
		t.Fatalf("enable %d", code)
	}
	b.cookie = early
	if code := b.enable(mine["secret"].(string)); code != 400 {
		t.Errorf("enable %d", code)
	}
	if now, _ := b.stored(); now != other["secret"] {
		t.Errorf("stored %v", now)
	}
}

func TestGuessesAtTheSetupCountLikeTheOnesAtSwitchingOff(t *testing.T) {
	b := newBrowser(t, withOTP, nil)
	var got []int
	for i := range 7 {
		path := []string{"/api/auth/otp/setup", "/api/auth/otp/disable"}[i%2]
		code, _ := b.post(path, confirmed("Wrong-Pass-9", "000000"))
		got = append(got, code)
	}
	for i, code := range got {
		if want := map[bool]int{true: 403, false: 429}[i < 5]; code != want {
			t.Fatalf("answers %v", got)
		}
	}
}

func (b *browser) tryCode(code string) (int, string) {
	status, out := b.post("/api/auth/otp/enable", `{"code":"`+code+`"}`)
	text, _ := out["error"].(string)
	return status, text
}

const (
	setupGone  = "This setup is no longer valid. Start again to get a new QR code."
	clocksOff  = "The clocks of this server and your device differ. Correct the time and enter a new code."
	wrongCode  = "Invalid code - please try again."
	neverRight = "abcdef"
)

func TestASetupCanBeTriedAgainAfterAWrongCode(t *testing.T) {
	b := newBrowser(t, "", nil)
	_, out := b.post("/api/auth/otp/setup", "")
	secret, _ := out["secret"].(string)
	for i := 0; i < 3; i++ {
		if status, text := b.tryCode(neverRight); status != 400 || text != wrongCode {
			t.Errorf("%d %q", status, text)
		}
	}
	if _, on := b.stored(); on == true {
		t.Fatal("a wrong code switched two-factor authentication on")
	}
	if status := b.enable(secret); status != 200 {
		t.Fatalf("the right code after wrong ones: %d", status)
	}
	if status, text := b.tryCode(codeOf(secret)); status != 400 || text != setupGone {
		t.Errorf("after the setup is finished: %d %q", status, text)
	}
}

func TestACodeWithoutASetupSaysSo(t *testing.T) {
	b := newBrowser(t, "", nil)
	b.signIn(nil)
	if status, text := b.tryCode("123456"); status != 400 || text != setupGone {
		t.Errorf("%d %q", status, text)
	}
}

func TestACodeOfAnotherTimeNamesTheClocks(t *testing.T) {
	b := newBrowser(t, "", nil)
	_, out := b.post("/api/auth/otp/setup", "")
	secret, _ := out["secret"].(string)
	for _, off := range []time.Duration{-9 * time.Minute, -2 * time.Minute, 2 * time.Minute, 9 * time.Minute} {
		code, _ := auth.TOTPAt(secret, time.Now().Add(off))
		if status, text := b.tryCode(code); status != 400 || text != clocksOff {
			t.Errorf("%s: %d %q", off, status, text)
		}
	}
	code, _ := auth.TOTPAt(secret, time.Now().Add(-30*time.Minute))
	if status, text := b.tryCode(code); status != 400 || text != wrongCode {
		t.Errorf("half an hour: %d %q", status, text)
	}
	if _, on := b.stored(); on == true {
		t.Error("a code of another time switched two-factor authentication on")
	}
}

func TestARefusedReplacementEndsItsSetup(t *testing.T) {
	b := newBrowser(t, withOTP, nil)
	other := "KRSXG5CTMVRXEZLUKRSXG5CTMVRXEZLU"
	b.signIn(auth.Session{pendingSecret: other, pendingReplaces: "x"})
	for i := 0; i < 2; i++ {
		if status, text := b.tryCode(codeOf(other)); status != 400 || text != setupGone {
			t.Errorf("%d: %d %q", i, status, text)
		}
	}
	if now, on := b.stored(); now != firstSecret || on != true {
		t.Errorf("stored %v %v", now, on)
	}
}

func TestAnOpenSetupEndsAfterTenMinutes(t *testing.T) {
	const secret = "KRSXG5CTMVRXEZLUKRSXG5CTMVRXEZLU"
	for age, want := range map[int64]int{590: 200, 610: 400} {
		b := newBrowser(t, "", nil)
		b.signIn(auth.Session{pendingSecret: secret, pendingSince: time.Now().Unix() - age})
		status, text := b.tryCode(codeOf(secret))
		if status != want || want == 400 && text != setupGone {
			t.Errorf("%d s: %d %q", age, status, text)
		}
		if _, on := b.stored(); (on == true) != (want == 200) {
			t.Errorf("%d s: two-factor authentication is %v", age, on)
		}
		if status, text := b.tryCode(codeOf(secret)); status != 400 || text != setupGone {
			t.Errorf("%d s, once more: %d %q", age, status, text)
		}
	}
}
