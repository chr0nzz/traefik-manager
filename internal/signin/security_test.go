package signin

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/pages"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

const (
	testKey    = "signin-security-key-0123456789abcdef"
	password   = "Right-Pass-1"
	totpSecret = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"
	apiKey     = "tm_signin_security_key"
)

var passwordHash = sync.OnceValue(func() string {
	h, _ := bcrypt.GenerateFromPassword([]byte(password), 4)
	return string(h)
})

type memoryRandom struct{ n atomic.Int64 }

func (r *memoryRandom) TokenHex(int) string     { return fmt.Sprintf("hex-%d", r.n.Add(1)) }
func (r *memoryRandom) TokenURLSafe(int) string { return fmt.Sprintf("url-%d", r.n.Add(1)) }

type site struct {
	t     *testing.T
	dir   string
	gate  *gate.Gate
	store *settings.Store
	rates *auth.RateStore
	logs  lockedBuffer
	now   atomic.Int64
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

func openSite(t *testing.T, dir, yaml string, env map[string]string) *site {
	t.Helper()
	s := &site{t: t, dir: dir}
	s.now.Store(time.Now().UnixNano())
	path := filepath.Join(dir, "manager.yml")
	if yaml != "" {
		if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	all := map[string]string{"SETTINGS_PATH": path, "SECRET_KEY": testKey, "OTP_ENCRYPTION_KEY": "H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E="}
	for k, v := range env {
		all[k] = v
	}
	getenv := func(k string) string { return all[k] }
	lookup := func(k string) (string, bool) { v, ok := all[k]; return v, ok }
	clock := func() time.Time { return time.Unix(0, s.now.Load()) }
	l := log.New(&s.logs, "", 0)
	loc := viewtest.LocaleDir(t)
	cats := i18n.Load(loc)
	s.store = &settings.Store{Path: path, Env: lookup, Secrets: &auth.Secrets{ConfigDir: dir, Getenv: getenv, Logger: l}, Catalogs: cats, Info: l, Warn: l, Error: l}
	history := &notify.Store{Path: filepath.Join(dir, "notifications.yml"), Settings: s.store, Catalogs: cats, Info: l, Warn: l, Now: clock}
	s.rates = &auth.RateStore{ConfigDir: dir, Logger: l, Now: clock}
	random := &memoryRandom{}
	api := &API{Sessions: &Sessions{Settings: s.store, Notify: history}, Pages: &pages.Pages{Random: random, AssetVersion: "1"}, Random: random,
		Failures: &ratelimit.Failures{Lookup: lookup}}
	g, err := gate.New(gate.Config{AppDir: dir, SecretKey: []byte(testKey), Getenv: getenv, LocaleDir: loc, Info: l, Warn: l, Error: l, Now: clock,
		Handlers: api.Handlers(), Rates: s.rates})
	if err != nil {
		t.Fatal(err)
	}
	s.gate = g
	return s
}

func account(more string) string {
	return "setup_complete: true\nauth_enabled: true\npassword_hash: '" + passwordHash() + "'\nsession_epoch: 2\n" + more
}

const twoFactor = "otp_enabled: true\notp_secret: " + totpSecret + "\n"

func newSite(t *testing.T, more string, env map[string]string) *site {
	return openSite(t, t.TempDir(), account(more), env)
}

type browser struct {
	s       *site
	addr    string
	cookie  string
	session auth.Session
	header  map[string]string
}

func (s *site) browser(addr string) *browser {
	return (&browser{s: s, addr: addr}).with(auth.Session{"csrf_token": "tok"})
}

func (b *browser) with(sess auth.Session) *browser {
	v, err := auth.NewSessionCodec([]byte(testKey)).Encode(sess, time.Unix(0, b.s.now.Load()))
	if err != nil {
		b.s.t.Fatal(err)
	}
	b.cookie, b.session = v, sess
	return b
}

func (b *browser) copy(addr string) *browser {
	c := *b
	c.addr = addr
	return &c
}

func (b *browser) send(method, path string, form url.Values) *httptest.ResponseRecorder {
	var body io.Reader = http.NoBody
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	r := httptest.NewRequest(method, "http://localhost"+path, body)
	r.RemoteAddr = b.addr + ":1000"
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range b.header {
		r.Header.Set(k, v)
	}
	if b.cookie != "" {
		r.AddCookie(&http.Cookie{Name: "session", Value: b.cookie})
	}
	w := httptest.NewRecorder()
	b.s.gate.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		b.cookie, b.session = c.Value, auth.Session{}
		if s, err := auth.NewSessionCodec([]byte(testKey)).Decode(c.Value, time.Unix(0, b.s.now.Load())); err == nil {
			b.session = s
		}
	}
	return w
}

func (b *browser) token() string { return b.session.Str("csrf_token") }

func (b *browser) signIn(pw string, more ...string) *httptest.ResponseRecorder {
	f := url.Values{"csrf_token": {b.token()}, "password": {pw}}
	for i := 0; i+1 < len(more); i += 2 {
		f.Set(more[i], more[i+1])
	}
	return b.send("POST", "/login", f)
}

func (b *browser) code(code string) *httptest.ResponseRecorder {
	if b.token() == "" {
		b.send("GET", "/login/otp", nil)
	}
	return b.send("POST", "/login/otp", url.Values{"csrf_token": {b.token()}, "code": {code}})
}

func (b *browser) signedIn() bool { return b.session.Bool("authenticated") }

func (s *site) rightCode() string {
	code, err := auth.TOTPAt(totpSecret, time.Unix(0, s.now.Load()))
	if err != nil {
		s.t.Fatal(err)
	}
	return code
}

func (s *site) wrongCode() string {
	taken := map[string]bool{}
	for step := -1; step <= 1; step++ {
		c, _ := auth.TOTPAt(totpSecret, time.Unix(0, s.now.Load()).Add(time.Duration(step)*30*time.Second))
		taken[c] = true
	}
	for i := 0; ; i++ {
		if c := fmt.Sprintf("%06d", i); !taken[c] {
			return c
		}
	}
}

func wantTarget(t *testing.T, w *httptest.ResponseRecorder, target string) {
	t.Helper()
	if w.Code != http.StatusFound || w.Header().Get("Location") != target {
		t.Fatalf("%d %q, want a redirect to %q", w.Code, w.Header().Get("Location"), target)
	}
}

func countCompares(t *testing.T, slow time.Duration) *atomic.Int64 {
	var n atomic.Int64
	old := compare
	compare = func(hash, pw []byte) error { n.Add(1); time.Sleep(slow); return old(hash, pw) }
	t.Cleanup(func() { compare = old })
	return &n
}

func countCodes(t *testing.T, slow time.Duration) *atomic.Int64 {
	var n atomic.Int64
	old := verifyCode
	verifyCode = func(secret, code string, now time.Time) bool {
		n.Add(1)
		time.Sleep(slow)
		return old(secret, code, now)
	}
	t.Cleanup(func() { verifyCode = old })
	return &n
}

func together(n int, call func(i int) int) map[int]int {
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes, start := map[int]int{}, make(chan struct{})
	for i := range n {
		wg.Go(func() {
			<-start
			code := call(i)
			mu.Lock()
			codes[code]++
			mu.Unlock()
		})
	}
	close(start)
	wg.Wait()
	return codes
}

func TestParallelWrongPasswordsAreLimited(t *testing.T) {
	for name, c := range map[string]struct {
		env  map[string]string
		addr func(int) string
		most int64
	}{
		"one address":    {map[string]string{"LOGIN_FAILURE_LIMIT": "off"}, func(int) string { return "203.0.113.9" }, 5},
		"many addresses": {map[string]string{"LOGIN_FAILURE_LIMIT": "3 per minute"}, func(i int) string { return fmt.Sprintf("198.51.100.%d", i+1) }, 3},
	} {
		t.Run(name, func(t *testing.T) {
			n := countCompares(t, 50*time.Millisecond)
			s := newSite(t, "", c.env)
			codes := together(30, func(i int) int { return s.browser(c.addr(i)).signIn("wrong").Code })
			if n.Load() != c.most || codes[200] != int(c.most) || codes[429] != 30-int(c.most) {
				t.Fatalf("%d passwords checked, %v, want %d", n.Load(), codes, c.most)
			}
			if w := s.browser(c.addr(1)).signIn(password); w.Code != 429 {
				t.Fatalf("the right password after the limit: %d", w.Code)
			}
		})
	}
}

func pendingBrowser(t *testing.T, s *site) *browser {
	t.Helper()
	b := s.browser("203.0.113.1")
	wantTarget(t, b.signIn(password), "/login/otp")
	b.send("GET", "/login/otp", nil)
	if b.token() == "" || !b.session.Bool("otp_pending") || b.signedIn() {
		t.Fatalf("session after the password %v", b.session)
	}
	return b
}

func TestParallelWrongCodesAreLimited(t *testing.T) {
	for name, c := range map[string]struct {
		limit string
		most  int64
	}{"five for one password": {"off", 5}, "account limit": {"3 per minute", 3}} {
		t.Run(name, func(t *testing.T) {
			n := countCodes(t, 50*time.Millisecond)
			s := newSite(t, twoFactor, map[string]string{"OTP_FAILURE_LIMIT": c.limit})
			b, wrong := pendingBrowser(t, s), s.wrongCode()
			together(30, func(i int) int { return b.copy(fmt.Sprintf("198.51.100.%d", i+1)).code(wrong).Code })
			if n.Load() != c.most {
				t.Fatalf("%d codes checked, want %d", n.Load(), c.most)
			}
			if again := b.copy("198.51.100.200"); again.code(s.rightCode()).Code == 200 || again.signedIn() {
				t.Fatal("the right code after the limit signs in")
			}
		})
	}
}

const processDir = "TM_SIGNIN_TEST_DIR"

func TestOneOfTwoProcesses(t *testing.T) {
	dir := os.Getenv(processDir)
	if dir == "" {
		t.Skip("run by TestTwoProcessesShareTheLimit")
	}
	s := openSite(t, dir, "", map[string]string{"LOGIN_FAILURE_LIMIT": "7 per minute"})
	codes := together(12, func(i int) int {
		return s.browser(fmt.Sprintf("198.51.%d.%d", os.Getpid()%250, i+1)).signIn("wrong").Code
	})
	fmt.Printf("checked=%d\n", codes[200])
}

func TestTwoProcessesShareTheLimit(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "manager.yml"), []byte(account("")), 0o600)
	out := make([]bytes.Buffer, 2)
	var cmds []*exec.Cmd
	for i := range out {
		cmd := exec.Command(os.Args[0], "-test.run=^TestOneOfTwoProcesses$", "-test.v")
		cmd.Env = append(os.Environ(), processDir+"="+dir)
		cmd.Stdout, cmd.Stderr = &out[i], &out[i]
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		cmds = append(cmds, cmd)
	}
	total := 0
	for i, cmd := range cmds {
		err := cmd.Wait()
		_, rest, found := strings.Cut(out[i].String(), "checked=")
		n, bad := strconv.Atoi(strings.SplitN(rest, "\n", 2)[0])
		if err != nil || !found || bad != nil {
			t.Fatalf("%v %s", err, out[i].String())
		}
		total += n
	}
	if total != 7 {
		t.Fatalf("%d passwords checked by two processes, the limit is 7", total)
	}
}

func TestWrongCodesEndTheAttemptForTenMinutes(t *testing.T) {
	s := newSite(t, twoFactor, map[string]string{"OTP_FAILURE_LIMIT": "off"})
	b := pendingBrowser(t, s)
	kept := b.copy("203.0.113.2")
	for i := range 5 {
		w := b.copy(fmt.Sprintf("198.51.100.%d", i)).code(s.wrongCode())
		if i < 4 && w.Code != 200 {
			t.Fatalf("try %d: %d", i+1, w.Code)
		}
		if i == 4 {
			wantTarget(t, w, "/login")
		}
	}
	wantTarget(t, kept.code(s.rightCode()), "/login")
	if kept.signedIn() || !kept.session.Has("_flashes") {
		t.Fatalf("session %v", kept.session)
	}
	late := pendingBrowser(t, s)
	s.now.Add(int64(601 * time.Second))
	wantTarget(t, late.code(s.rightCode()), "/login")
	if late.signedIn() {
		t.Fatal("a code after ten minutes signs in")
	}
}

func TestEveryWrongCodeCounts(t *testing.T) {
	s := newSite(t, twoFactor, map[string]string{"OTP_FAILURE_LIMIT": "10 per minute"})
	for round := range 2 {
		b := pendingBrowser(t, s)
		for i := range 5 {
			if w := b.copy(fmt.Sprintf("198.51.%d.%d", round, i)).code(s.wrongCode()); w.Code != 200 && w.Code != 302 {
				t.Fatalf("round %d, try %d: %d", round, i, w.Code)
			}
		}
		for i := range 5 * (1 - round) {
			wantTarget(t, b.copy(fmt.Sprintf("198.52.%d.%d", round, i)).code(s.wrongCode()), "/login")
		}
		if n := s.rates.Get("LIMITER/account/otp-failures/10/1/minute"); n != int64(5*(round+1)) {
			t.Errorf("%d wrong codes, %d counted", 5*(round+1), n)
		}
	}
	b := pendingBrowser(t, s)
	if w := b.copy("198.51.100.9").code(s.rightCode()); w.Code != 429 {
		t.Errorf("the code after ten wrong ones answers %d", w.Code)
	}
}

func TestOnlyCheckedCodesCount(t *testing.T) {
	countCodes(t, 50*time.Millisecond)
	s := newSite(t, twoFactor, map[string]string{"OTP_FAILURE_LIMIT": "100 per minute"})
	b, wrong := pendingBrowser(t, s), s.wrongCode()
	together(30, func(i int) int { return b.copy(fmt.Sprintf("198.51.100.%d", i+1)).code(wrong).Code })
	if n := s.rates.Get("LIMITER/account/otp-failures/100/1/minute"); n != 5 {
		t.Errorf("5 codes checked, %d counted", n)
	}
}

func TestNoCodeIsRightWithoutASecret(t *testing.T) {
	s := newSite(t, "otp_enabled: true\n", nil)
	empty, _ := auth.TOTPAt("", time.Unix(0, s.now.Load()))
	for _, code := range []string{"", empty} {
		b := s.browser("203.0.113.1").with(auth.Session{"otp_pending": true, "otp_nonce": "n", "otp_started": s.now.Load() / 1e9, "otp_epoch": int64(2), "csrf_token": "tok"})
		if b.code(code); b.signedIn() {
			t.Fatalf("code %q signs in without a secret", code)
		}
	}
}

func TestPasswordChangedBetweenPasswordAndCode(t *testing.T) {
	s := newSite(t, twoFactor, nil)
	b := pendingBrowser(t, s)
	if _, err := s.store.BumpSessionEpoch(nil); err != nil {
		t.Fatal(err)
	}
	wantTarget(t, b.code(s.rightCode()), "/login")
	if b.signedIn() || b.session.Has("otp_pending") {
		t.Fatalf("session %v", b.session)
	}
}

func TestPasswordChangedWhileThePasswordIsChecked(t *testing.T) {
	s := newSite(t, "", nil)
	old := compare
	t.Cleanup(func() { compare = old })
	compare = func(hash, pw []byte) error {
		if _, err := s.store.BumpSessionEpoch(nil); err != nil {
			t.Error(err)
		}
		return old(hash, pw)
	}
	b := s.browser("203.0.113.1")
	b.signIn(password)
	b.send("GET", "/force-change-password", nil)
	if b.signedIn() {
		t.Fatal("a sign-in with the old password outlives the change")
	}
}

func TestASignInStartsANewSession(t *testing.T) {
	planted := auth.Session{"csrf_token": "tok", "planted": "x", "oidc_auto_tried": true, "auth_method": "oidc", "login_time": "old", "epoch": int64(99)}
	check := func(b *browser) {
		t.Helper()
		if !b.signedIn() || b.session.Has("planted") || b.session.Has("csrf_token") || b.session.Has("auth_method") || b.session.Str("login_time") == "old" || b.session.Has("otp_nonce") {
			t.Fatalf("session after the sign-in %v", b.session)
		}
	}
	b := newSite(t, "", nil).browser("203.0.113.1").with(planted)
	b.signIn(password)
	check(b)
	s := newSite(t, twoFactor, nil)
	b = s.browser("203.0.113.1").with(planted)
	b.signIn(password)
	if b.session.Has("planted") || b.session.Has("csrf_token") {
		t.Fatalf("session after the password %v", b.session)
	}
	b.code(s.rightCode())
	check(b)
}

func TestEveryFormNeedsItsToken(t *testing.T) {
	signedIn := auth.Session{"authenticated": true, "epoch": int64(2), "last_active": float64(time.Now().Unix()), "csrf_token": "tok"}
	pending := auth.Session{"otp_pending": true, "otp_nonce": "n", "otp_started": time.Now().Unix(), "otp_epoch": int64(2), "csrf_token": "tok"}
	for _, c := range []struct {
		path, more string
		sess       auth.Session
		form       func(*site) url.Values
	}{
		{"/login", "", auth.Session{"csrf_token": "tok"}, func(*site) url.Values { return url.Values{"password": {password}} }},
		{"/login/otp", twoFactor, pending, func(s *site) url.Values { return url.Values{"code": {s.rightCode()}} }},
		{"/logout", "", signedIn, func(*site) url.Values { return url.Values{} }},
		{"/force-change-password", "must_change_password: true\n", signedIn, func(*site) url.Values {
			return url.Values{"new_password": {"Brand-new-1"}, "confirm_password": {"Brand-new-1"}}
		}},
	} {
		for _, token := range []string{"", "wrong", "to", "tokk"} {
			s := newSite(t, c.more, nil)
			before, _ := os.ReadFile(s.store.Path)
			b, form := s.browser("203.0.113.1").with(c.sess), c.form(s)
			form.Set("csrf_token", token)
			w := b.send("POST", c.path, form)
			after, _ := os.ReadFile(s.store.Path)
			if w.Code != 403 || !bytes.Equal(before, after) || b.signedIn() != c.sess.Bool("authenticated") ||
				b.session.Has("otp_pending") != c.sess.Has("otp_pending") || b.token() != "tok" {
				t.Errorf("%s with token %q: %d, session %v", c.path, token, w.Code, b.session)
			}
		}
		s := newSite(t, c.more, nil)
		form := c.form(s)
		form.Set("csrf_token", "tok")
		if w := s.browser("203.0.113.1").with(c.sess).send("POST", c.path, form); w.Code != 302 {
			t.Errorf("%s with its token: %d", c.path, w.Code)
		}
		empty := auth.Session{}
		for k, v := range c.sess {
			if k != "csrf_token" {
				empty[k] = v
			}
		}
		form.Set("csrf_token", "")
		if w := newSite(t, c.more, nil).browser("203.0.113.1").with(empty).send("POST", c.path, form); w.Code != 403 {
			t.Errorf("%s without a token anywhere: %d", c.path, w.Code)
		}
	}
}

func TestNextStaysOnThisAddress(t *testing.T) {
	parts := []string{"/", "\\", "\t", "\n", "\r", "\x00", "\x1f", "\x7f", " ", "\u00a0", "\u2028", "\ufeff", "%2f", "%5c", ".", "tm", "de", "https:", "@", "evil.test"}
	here, _ := url.Parse("https://tm.test/tm/de/login")
	try := func(root, next string) {
		location := gate.Redirect(safeNext(root, next)).Header.Get("Location")
		for _, r := range location {
			if r <= ' ' || r > '~' {
				t.Fatalf("root %q next %q: %q", root, next, location)
			}
		}
		target, err := url.Parse(strings.ReplaceAll(location, "\\", "/"))
		if err != nil {
			target = &url.URL{Path: "/unreadable"}
		}
		if !strings.HasPrefix(location, "/") || strings.HasPrefix(strings.ReplaceAll(location, "\\", "/"), "//") || here.ResolveReference(target).Host != "tm.test" {
			t.Fatalf("root %q next %q leaves the site: %q", root, next, location)
		}
		if root != "" && location != root && !strings.HasPrefix(location, root+"/") {
			t.Fatalf("root %q next %q leaves the prefix: %q", root, next, location)
		}
	}
	for _, root := range []string{"", "/tm", "/tm/de", "/de"} {
		for _, a := range parts {
			for _, b := range parts {
				for _, c := range parts {
					for _, d := range parts {
						try(root, a+b+c+d)
						try(root, a+b+c+d+"evil.test/x")
					}
				}
			}
		}
	}
}

func TestEveryRefusedPasswordTakesOneCompare(t *testing.T) {
	n := countCompares(t, 0)
	for name, c := range map[string]struct{ hash, given string }{
		"wrong":          {passwordHash(), "wrong"},
		"empty":          {passwordHash(), ""},
		"too long":       {passwordHash(), strings.Repeat("x", 73)},
		"no password":    {"", "wrong"},
		"damaged hash":   {"$2b$12$short", "wrong"},
		"not a password": {"12345", "wrong"},
	} {
		before := n.Load()
		if PasswordMatches(c.given, c.hash, "") {
			t.Errorf("%s: accepted", name)
		}
		if n.Load() != before+1 {
			t.Errorf("%s: %d compares", name, n.Load()-before)
		}
	}
	if cost, err := bcrypt.Cost([]byte(nobodysHash)); err != nil || cost != auth.BcryptCost {
		t.Fatalf("the stand-in hash has cost %d: %v", cost, err)
	}
	longest := strings.Repeat("x", 72)
	hash, _ := bcrypt.GenerateFromPassword([]byte(longest), 4)
	if !PasswordMatches(longest, string(hash), "") || PasswordMatches(longest+"y", string(hash), "") {
		t.Fatal("bytes after the 72nd are ignored")
	}
	if PasswordMatches("", "", "") || PasswordMatches("nobody signs in with this", "", "") {
		t.Fatal("an account without a password lets someone in")
	}
}

func TestSecretsStayOutOfLogsAndNotifications(t *testing.T) {
	const typed, fresh = "Typed-Wrong-Pass-77", "Brand-New-Pass-88"
	var texts strings.Builder
	keep := func(s *site) {
		texts.WriteString(s.logs.String())
		b, _ := os.ReadFile(filepath.Join(s.dir, "notifications.yml"))
		texts.Write(b)
		b, _ = os.ReadFile(filepath.Join(s.dir, auth.RateStoreFile))
		texts.Write(b)
	}
	s := newSite(t, twoFactor+"must_change_password: true\n", nil)
	right, wrong := s.rightCode(), s.wrongCode()
	b := s.browser("203.0.113.1")
	b.signIn(typed)
	b.signIn(password)
	b.code(wrong)
	b.code(right)
	b.send("GET", "/force-change-password", nil)
	b.send("POST", "/force-change-password", url.Values{"csrf_token": {b.token()}, "new_password": {fresh}, "confirm_password": {fresh}})
	keep(s)
	s = newSite(t, "", map[string]string{"ADMIN_PASSWORD": "Env-Pass-99"})
	s.browser("203.0.113.1").signIn("Env-Pass-99")
	s.browser("203.0.113.1").signIn(typed)
	keep(s)
	s = newSite(t, "otp_enabled: true\notp_secret: gAAAAABnotarealtoken==\n", nil)
	s.browser("203.0.113.1").signIn(password)
	keep(s)
	got := texts.String()
	for _, want := range []string{"Failed login attempt", "Failed OTP attempt", "Successful OTP login", "Forced password change completed", "Login from", "Login refused"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %s", want, got)
		}
	}
	for _, secret := range []string{typed, fresh, password, right, wrong, "Env-Pass-99", totpSecret, passwordHash()} {
		if strings.Contains(got, secret) {
			t.Errorf("%q is in the logs, notifications or counters", secret)
		}
	}
}

func TestAdminPasswordReplacesTheStoredOne(t *testing.T) {
	for _, admin := range []string{"Env-Pass-99", "p\u00e4ssw\u00f6rt"} {
		s := newSite(t, twoFactor+"must_change_password: true\n", map[string]string{"ADMIN_PASSWORD": admin})
		b := s.browser("203.0.113.1")
		for _, wrong := range []string{password, "", "wr\u00f6ng", admin + "x"} {
			if w := b.signIn(wrong); w.Code != 200 || b.signedIn() {
				t.Fatalf("%q with ADMIN_PASSWORD %q: %d", wrong, admin, w.Code)
			}
		}
		if w := b.signIn(admin, "next", "/x"); w.Header().Get("Location") != "/x" || !b.signedIn() {
			t.Fatalf("ADMIN_PASSWORD %q: %d %v", admin, w.Code, b.session)
		}
	}
}

func TestSignInTurnedOff(t *testing.T) {
	s := openSite(t, t.TempDir(), strings.Replace(account(""), "auth_enabled: true", "auth_enabled: false", 1), nil)
	b := s.browser("203.0.113.1")
	wantTarget(t, b.signIn(password), "/")
	if b.signedIn() {
		t.Fatal("a session although sign-in is off")
	}
	s = openSite(t, t.TempDir(), strings.Replace(account("oidc_enabled: true\n"), "auth_enabled: true", "auth_enabled: false", 1), nil)
	n := countCompares(t, 0)
	b = s.browser("203.0.113.1")
	if w := b.signIn(password); w.Code != 200 || b.signedIn() || n.Load() != 0 {
		t.Fatalf("the local password with only a provider: %d %v", w.Code, b.session)
	}
}

func TestForcedChangeKeepsTheBrowserThere(t *testing.T) {
	s := newSite(t, "must_change_password: true\n", nil)
	other := s.browser("203.0.113.2")
	other.signIn(password)
	b := s.browser("203.0.113.1")
	wantTarget(t, b.signIn(password, "next", "/x"), "/force-change-password")
	b.send("GET", "/force-change-password", nil)
	wantTarget(t, b.send("POST", "/force-change-password", url.Values{"csrf_token": {b.token()}, "new_password": {"Brand-new-1"}, "confirm_password": {"Brand-new-1"}}), "/")
	b.send("GET", "/force-change-password", nil)
	if !b.signedIn() {
		t.Fatal("the one who changed the password is signed out")
	}
	wantTarget(t, other.send("GET", "/force-change-password", nil), "/login?next=/force-change-password")
	if other.signedIn() {
		t.Fatal("another session outlives the change")
	}
	if w := s.browser("203.0.113.3").signIn(password); w.Code != 200 {
		t.Fatalf("the old password: %d", w.Code)
	}
}

func TestASignInClosesTheResetWindow(t *testing.T) {
	for name, more := range map[string]string{"password": "", "code": twoFactor} {
		s := newSite(t, more+"setup_password_reset: true\n", nil)
		b := s.browser("203.0.113.1")
		b.signIn("wrong")
		if !on(s.store.Load(), "setup_password_reset") {
			t.Fatalf("%s: a wrong password closes the window", name)
		}
		b.signIn(password)
		if more != "" {
			if !on(s.store.Load(), "setup_password_reset") {
				t.Fatal("the password alone closes the window")
			}
			b.code(s.rightCode())
		}
		if !b.signedIn() || on(s.store.Load(), "setup_password_reset") {
			t.Fatalf("%s: the window is open after the sign-in", name)
		}
	}
}

func TestOddSignInsAreCountedOnceAndNeverHandedOver(t *testing.T) {
	for name, c := range map[string]struct {
		form           url.Values
		code, compares int
	}{
		"large body":         {url.Values{"csrf_token": {"tok"}, "password": {strings.Repeat("x", 70000)}}, 200, 1},
		"too large":          {url.Values{"csrf_token": {"tok"}, "password": {strings.Repeat("x", 600_000)}}, 413, 0},
		"token not in ASCII": {url.Values{"csrf_token": {"\u00e9"}, "password": {password}}, 403, 0},
	} {
		n := countCompares(t, 0)
		s := openSite(t, t.TempDir(), account(""), nil)
		w := s.browser("203.0.113.1").send("POST", "/login", c.form)
		if w.Code != c.code || int(n.Load()) != c.compares {
			t.Errorf("%s: %d, %d compares", name, w.Code, n.Load())
		}
	}
}

func TestSettingsNobodyCanRead(t *testing.T) {
	keys := "api_keys:\n- {id: k1, name: a, hash: '" + auth.HashAPIKey(apiKey) + "', preview: p}\n"
	oidc := map[string]string{"OIDC_ENABLED": "true", "OIDC_AUTO_LOGIN": "true", "OIDC_PROVIDER_URL": "https://id.test", "OIDC_DISPLAY_NAME": "Example ID"}
	for name, text := range map[string]string{
		"syntax": account(keys) + "x: [\n", "key twice": account(keys) + "auth_enabled: false\n", "sign-in off": "auth_enabled: false\nx: [\n",
		"odd value": account(keys) + "route_check_interval: .inf\n", "reset window": account("setup_password_reset: true\n") + "x: [\n",
	} {
		for _, admin := range []string{"", "Env-Pass-99"} {
			env := map[string]string{"ADMIN_PASSWORD": admin}
			for k, v := range oidc {
				env[k] = v
			}
			s := openSite(t, t.TempDir(), text, env)
			w := s.browser("203.0.113.1").send("GET", "/login", nil)
			body := w.Body.String()
			if w.Code != 200 || strings.Contains(body, "Example ID") || strings.Contains(body, "manager.yml") || strings.Contains(body, s.dir) || !strings.Contains(body, `name="password"`) {
				t.Errorf("%s: the page answers %d, provider shown %v", name, w.Code, strings.Contains(body, "Example ID"))
			}
			for i, wrong := range []string{password, "", apiKey, "x"} {
				b := s.browser(fmt.Sprintf("203.0.113.%d", i+2))
				b.header = map[string]string{"X-Api-Key": apiKey}
				if w := b.signIn(wrong); w.Code != 200 || b.signedIn() {
					t.Errorf("%s: %q gets %d", name, wrong, w.Code)
				}
			}
			b := s.browser("203.0.113.9").with(auth.Session{"otp_pending": true, "otp_nonce": "n", "otp_started": s.now.Load() / 1e9, "otp_epoch": int64(0), "csrf_token": "tok"})
			if w := b.code(s.rightCode()); w.Code != 200 || b.signedIn() {
				t.Errorf("%s: a code gets %d", name, w.Code)
			}
			b = s.browser("203.0.113.10")
			b.signIn("Env-Pass-99")
			if b.signedIn() != (admin != "") {
				t.Errorf("%s: ADMIN_PASSWORD %q, signed in %v", name, admin, b.signedIn())
			}
			if now, _ := os.ReadFile(s.store.Path); string(now) != text {
				t.Errorf("%s: the file changed", name)
			}
		}
	}
}

func TestAnAPIKeyNeverMakesASession(t *testing.T) {
	keys := "api_keys:\n- {id: k1, name: a, hash: '" + auth.HashAPIKey(apiKey) + "', preview: p}\n"
	s := newSite(t, keys+"must_change_password: true\n", nil)
	for _, path := range []string{"/login", "/login/otp", "/logout", "/force-change-password"} {
		for _, method := range []string{"GET", "POST"} {
			b := &browser{s: s, addr: "203.0.113.1", header: map[string]string{"X-Api-Key": apiKey}}
			var form url.Values
			if method == "POST" {
				form = url.Values{"password": {apiKey}, "code": {"000000"}, "new_password": {"Brand-new-1"}, "confirm_password": {"Brand-new-1"}}
			}
			b.send(method, path, form)
			if b.signedIn() || b.session.Has("otp_pending") {
				t.Errorf("%s %s: %v", method, path, b.session)
			}
		}
	}
	if auth.CheckPassword("Brand-new-1", text(s.store.Load(), "password_hash")) {
		t.Fatal("an API key changed the password")
	}
}

func TestACodeIsValidForItsTimeWindow(t *testing.T) {
	s := newSite(t, twoFactor, nil)
	b := pendingBrowser(t, s)
	again, code := b.copy("203.0.113.2"), s.rightCode()
	b.code(code)
	again.code(code)
	if !b.signedIn() || !again.signedIn() {
		t.Fatal("a code of this time window was refused")
	}
}

func TestRememberMeAndCookieFlags(t *testing.T) {
	for _, secure := range []bool{false, true} {
		for _, remember := range []bool{false, true} {
			s := newSite(t, "", map[string]string{"COOKIE_SECURE": strconv.FormatBool(secure), "INACTIVITY_TIMEOUT_MINUTES": "30"})
			b, answer := s.browser("203.0.113.1"), ""
			if remember {
				answer = "on"
			}
			c := b.signIn(password, "remember", answer).Result().Cookies()[0]
			if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure != secure || c.Path != "/" || c.Expires.IsZero() == remember {
				t.Fatalf("remember %v: %v", remember, c)
			}
			s.now.Add(int64(31 * time.Minute))
			b.send("GET", "/force-change-password", nil)
			if b.signedIn() != remember {
				t.Fatalf("remember %v, signed in after half an hour: %v", remember, b.signedIn())
			}
			s.now.Add(int64(13 * time.Hour))
			b.send("GET", "/force-change-password", nil)
			if b.signedIn() {
				t.Fatal("still signed in after 13 hours without use")
			}
		}
	}
}
