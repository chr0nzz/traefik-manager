package setup

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/pages"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/signin"
	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	testKey  = "setup-security-key-0123456789abcdef"
	tempPass = "Temp-Pass-123"
	secret   = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"
	fresh    = "auth_enabled: true\nsetup_complete: false\notp_enabled: false\ntraefik_api_url: http://127.0.0.1:9\n"
)

var tempHash = sync.OnceValue(func() string {
	h, _ := bcrypt.GenerateFromPassword([]byte(tempPass), 4)
	return string(h)
})

func withPassword(more string) string {
	return fresh + "password_hash: '" + tempHash() + "'\nsession_epoch: 2\n" + more
}

func resetting(more string) string {
	return strings.Replace(withPassword("setup_password_reset: true\nmust_change_password: true\n"+more), "setup_complete: false", "setup_complete: true", 1)
}

func twoFactor(yaml string) string {
	return strings.Replace(yaml, "otp_enabled: false", "otp_enabled: true", 1) + "otp_secret: " + secret + "\n"
}

type safeLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *safeLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *safeLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type counter struct{ n atomic.Int64 }

func (c *counter) TokenHex(int) string     { return fmt.Sprintf("hex%d", c.n.Add(1)) }
func (c *counter) TokenURLSafe(int) string { return fmt.Sprintf("url%d", c.n.Add(1)) }

type site struct {
	t     *testing.T
	dir   string
	env   map[string]string
	gate  *gate.Gate
	api   *API
	store *settings.Store
	logs  safeLog
}

func openSite(t *testing.T, dir, yaml string, env map[string]string) *site {
	t.Helper()
	s := &site{t: t, dir: dir, env: map[string]string{}}
	path := filepath.Join(dir, "manager.yml")
	if yaml != "" {
		if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range map[string]string{"SETTINGS_PATH": path, "SECRET_KEY": testKey, "OTP_ENCRYPTION_KEY": "H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E=",
		"CONFIG_PATHS": filepath.Join(dir, "dynamic.yml"), "BACKUP_DIR": filepath.Join(dir, "backups"), "TRAEFIK_API_URL": "http://127.0.0.1:9"} {
		s.env[k] = v
	}
	for k, v := range env {
		s.env[k] = strings.ReplaceAll(v, "<DIR>", dir)
	}
	getenv := func(k string) string { return s.env[k] }
	lookup := func(k string) (string, bool) { v, ok := s.env[k]; return v, ok }
	l := log.New(&s.logs, "", 0)
	loc := viewtest.LocaleDir(t)
	cats := i18n.Load(loc)
	s.store = &settings.Store{Path: path, Env: lookup, Secrets: &auth.Secrets{ConfigDir: dir, Getenv: getenv, Logger: l}, Catalogs: cats, Info: l, Warn: l, Error: l}
	history := &notify.Store{Path: filepath.Join(dir, "notifications.yml"), Settings: s.store, Catalogs: cats, Info: l, Warn: l}
	random, client := &counter{}, reach.Default()
	sessions, failures, page := &signin.Sessions{Settings: s.store, Notify: history}, &ratelimit.Failures{Lookup: lookup}, &pages.Pages{Random: random, AssetVersion: "1"}
	s.api = &API{Sessions: sessions, Pages: page, Random: random, Failures: failures, Reach: client,
		Routes: &routesapi.API{Settings: s.store, Reach: client, Lookup: lookup, AppDir: "/nowhere", Notify: history},
		Docker: &traefikctl.Control{Lookup: lookup, AppDir: dir, Transport: &fakeDocker{}},
		Git: &gitbackup.Runner{BackupDir: s.env["BACKUP_DIR"], Author: gitbackup.Host, Info: l, Warn: l, Environ: func() []string {
			return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}
		}}}
	handlers := s.api.Handlers()
	for k, h := range (&signin.API{Sessions: sessions, Pages: page, Random: random, Failures: failures}).Handlers() {
		handlers[k] = h
	}
	g, err := gate.New(gate.Config{AppDir: dir, SecretKey: []byte(testKey), Getenv: getenv, LocaleDir: loc, Info: l, Warn: l, Error: l,
		Handlers: handlers, Rates: &auth.RateStore{ConfigDir: dir, Logger: l}})
	if err != nil {
		t.Fatal(err)
	}
	s.gate = g
	t.Cleanup(func() {
	})
	return s
}

func newSite(t *testing.T, yaml string, env map[string]string) *site {
	return openSite(t, t.TempDir(), yaml, env)
}

func (s *site) file(name string) string {
	b, _ := os.ReadFile(filepath.Join(s.dir, name))
	return string(b)
}

func (s *site) setting(key string) any { return get(s.store.Load(), key) }

func (s *site) signInWorks(password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(text(s.store.Load(), "password_hash")), []byte(password)) == nil
}

type browser struct {
	s       *site
	addr    string
	cookie  string
	session auth.Session
	header  map[string]string
}

func (s *site) browser(i int) *browser {
	return (&browser{s: s, addr: fmt.Sprintf("198.51.100.%d", i+1)}).with(auth.Session{"csrf_token": "tok"})
}

func (b *browser) with(sess auth.Session) *browser {
	v, err := auth.NewSessionCodec([]byte(testKey)).Encode(sess, time.Now())
	if err != nil {
		b.s.t.Fatal(err)
	}
	b.cookie, b.session = v, sess
	return b
}

func (b *browser) admin() *browser {
	return b.with(auth.Session{"csrf_token": "tok", "authenticated": true, "epoch": int64(2), "last_active": float64(time.Now().Unix())})
}

func (b *browser) raw(method, path, ctype string, body io.Reader) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://localhost"+path, body)
	r.RemoteAddr = b.addr + ":1000"
	r.Header.Set("Content-Type", ctype)
	for k, v := range b.header {
		r.Header.Set(k, v)
	}
	r.AddCookie(&http.Cookie{Name: "session", Value: b.cookie})
	w := httptest.NewRecorder()
	b.s.gate.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		b.cookie, b.session = c.Value, auth.Session{}
		if s, err := auth.NewSessionCodec([]byte(testKey)).Decode(c.Value, time.Now()); err == nil {
			b.session = s
		}
	}
	return w
}

func (b *browser) post(form url.Values) *httptest.ResponseRecorder {
	return b.raw("POST", "/setup", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
}

func (b *browser) ask(path string, body any) (int, map[string]any) {
	raw, _ := json.Marshal(body)
	b.header = map[string]string{"X-CSRF-Token": "tok"}
	w := b.raw("POST", path, "application/json", bytes.NewReader(raw))
	out := map[string]any{}
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (b *browser) signedIn() bool { return b.session.Bool("authenticated") }

func wizardForm(password string, more ...string) url.Values {
	f := url.Values{"csrf_token": {"tok"}, "domains": {"a.test"}, "cert_resolver": {"le"}, "traefik_api_url": {"http://127.0.0.1:9"},
		"password": {password}, "confirm": {password}, "self_route_entry_point": {"web"}}
	for i := 0; i+1 < len(more); i += 2 {
		f.Set(more[i], more[i+1])
	}
	return f
}

func resetForm(current, password string, more ...string) url.Values {
	f := url.Values{"csrf_token": {"tok"}, "current": {current}, "password": {password}, "confirm": {password}}
	for i := 0; i+1 < len(more); i += 2 {
		f.Set(more[i], more[i+1])
	}
	return f
}

func wantTarget(t *testing.T, w *httptest.ResponseRecorder, target string) {
	t.Helper()
	if w.Code != http.StatusFound || w.Header().Get("Location") != target {
		t.Fatalf("%d %q, want a redirect to %q: %.200s", w.Code, w.Header().Get("Location"), target, w.Body)
	}
}

func together(n int, call func(i int)) {
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Go(func() { <-start; call(i) })
	}
	close(start)
	wg.Wait()
}

func TestManyPeopleFinishAtOnceAndOneOwnsIt(t *testing.T) {
	s := newSite(t, fresh, nil)
	browsers := make([]*browser, 8)
	together(len(browsers), func(i int) {
		browsers[i] = s.browser(i)
		browsers[i].post(wizardForm(fmt.Sprintf("Owner-Pass-%d", i), "self_route_domain", fmt.Sprintf("owner%d.test", i)))
	})
	owners := 0
	for i, b := range browsers {
		if !b.signedIn() {
			if s.signInWorks(fmt.Sprintf("Owner-Pass-%d", i)) {
				t.Fatalf("browser %d has the password but no session", i)
			}
			continue
		}
		owners++
		host := fmt.Sprintf("owner%d.test", i)
		if !s.signInWorks(fmt.Sprintf("Owner-Pass-%d", i)) || !strings.Contains(s.file("dynamic.yml"), "Host(`"+host+"`)") || text(s.setting("self_route").(yamlrt.Map), "domain") != host {
			t.Errorf("browser %d is signed in, the files belong to someone else: %s", i, s.file("dynamic.yml"))
		}
	}
	if owners != 1 || strings.Count(s.logs.String(), "Self-route updated") != 1 {
		t.Fatalf("%d owners\n%s", owners, s.logs.String())
	}
}

const processDir = "TM_SETUP_TEST_DIR"

func TestOneOfTwoProcesses(t *testing.T) {
	dir := os.Getenv(processDir)
	if dir == "" {
		t.Skip("run by TestTwoProcessesMakeOneOwner")
	}
	mode, n := os.Getenv("TM_SETUP_TEST_MODE"), atomic.Int64{}
	s := openSite(t, dir, "", map[string]string{"LOGIN_FAILURE_LIMIT": "7 per minute"})
	os.WriteFile(filepath.Join(dir, fmt.Sprintf("ready.%d", os.Getpid())), nil, 0o600)
	for {
		if found, _ := filepath.Glob(filepath.Join(dir, "ready.*")); len(found) == 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	together(10, func(i int) {
		b := s.browser(i)
		b.addr = fmt.Sprintf("198.51.%d.%d", os.Getpid()%250, i+1)
		password := fmt.Sprintf("Owner-%d-%d", os.Getpid(), i)
		switch mode {
		case "finish":
			b.post(wizardForm(password))
		case "reset":
			if i < 3 {
				b.post(resetForm(tempPass, password))
			}
		case "wrong":
			if b.post(resetForm("wrong", password)).Code == http.StatusOK {
				n.Add(1)
			}
		}
		if b.signedIn() {
			n.Add(1)
		}
	})
	fmt.Printf("count=%d.\n", n.Load())
}

func TestTwoProcessesMakeOneOwner(t *testing.T) {
	for mode, c := range map[string]struct {
		yaml string
		want int
	}{"finish": {fresh, 1}, "reset": {resetting(""), 1}, "wrong": {resetting(""), 7}} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			os.WriteFile(filepath.Join(dir, "manager.yml"), []byte(c.yaml), 0o600)
			out := make([]bytes.Buffer, 2)
			var cmds []*exec.Cmd
			for i := range out {
				cmd := exec.Command(os.Args[0], "-test.run=^TestOneOfTwoProcesses$", "-test.v")
				cmd.Env = append(os.Environ(), processDir+"="+dir, "TM_SETUP_TEST_MODE="+mode)
				cmd.Stdout, cmd.Stderr = &out[i], &out[i]
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				cmds = append(cmds, cmd)
			}
			total := 0
			for i, cmd := range cmds {
				err := cmd.Wait()
				_, rest, found := strings.Cut(out[i].String(), "count=")
				n := 0
				if _, bad := fmt.Sscanf(rest, "%d.", &n); err != nil || !found || bad != nil {
					t.Fatalf("%v %s", err, out[i].String())
				}
				total += n
			}
			if total != c.want {
				t.Fatalf("%d in two processes, want %d", total, c.want)
			}
		})
	}
}

type slowRoutes struct {
	Routes
	meanwhile func()
}

func (r *slowRoutes) BestEntrypoint(c *gate.Call) string {
	if f := r.meanwhile; f != nil {
		r.meanwhile = nil
		f()
	}
	return "web"
}

func TestNothingIsSavedWhenTheStateChangedMeanwhile(t *testing.T) {
	change := func(changes settings.Changes) func(*site) {
		return func(s *site) {
			if err := s.store.Update(changes); err != nil {
				s.t.Error(err)
			}
		}
	}
	for name, c := range map[string]struct {
		yaml      string
		admin     bool
		meanwhile func(*site)
		target    string
	}{
		"someone finished":   {fresh, false, func(s *site) { s.browser(50).post(wizardForm("The-Owner-1")) }, "/setup"},
		"a password was set": {fresh, false, change(settings.Changes{{Key: "password_hash", Value: tempHash()}, {Key: "must_change_password", Value: true}}), "/setup"},
		"a reset began":      {withPassword("must_change_password: true\n"), true, change(settings.Changes{{Key: "setup_password_reset", Value: true}}), "/setup"},
		"sessions ended":     {withPassword("must_change_password: true\n"), true, func(s *site) { s.store.BumpSessionEpoch(nil) }, "/setup"},
		"the file broke":     {fresh, false, func(s *site) { os.WriteFile(s.store.Path, []byte("domains: [\n"), 0o600) }, "/setup"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, c.yaml, nil)
			var before string
			s.api.Routes = &slowRoutes{Routes: s.api.Routes, meanwhile: func() { c.meanwhile(s); before = s.file("manager.yml") }}
			b := s.browser(1)
			if c.admin {
				b.admin()
			}
			form := wizardForm("Late-Comer-1", "self_route_domain", "late.test", "self_route_entry_point", "")
			was := b.signedIn()
			w := b.post(form)
			if before == "" || s.file("manager.yml") != before || s.file("dynamic.yml") != "" || b.signedIn() != was {
				t.Fatalf("the late form was saved: %s %s", s.file("manager.yml"), s.file("dynamic.yml"))
			}
			wantTarget(t, w, c.target)
		})
	}
}

func TestSetupIsClosed(t *testing.T) {
	done := strings.Replace(withPassword(""), "setup_complete: false", "setup_complete: true", 1)
	admin := map[string]string{"ADMIN_PASSWORD": "env-Pass-1"}
	for name, c := range map[string]struct {
		yaml   string
		env    map[string]string
		admin  bool
		status int
		target string
	}{
		"after setup":                     {done, nil, false, 302, "/"},
		"after setup, signed in":          {done, nil, true, 302, "/"},
		"after setup, change due":         {done + "must_change_password: true\n", nil, true, 302, "/force-change-password"},
		"password, visitor":               {withPassword(""), nil, false, 302, "/login"},
		"temporary, visitor":              {withPassword("must_change_password: true\n"), nil, false, 302, "/login"},
		"ADMIN_PASSWORD, visitor":         {fresh, admin, false, 302, "/login"},
		"unreadable":                      {"domains: [\n", nil, false, 503, ""},
		"unreadable, signed in":           {"domains: [\n", nil, true, 503, ""},
		"sign-in off":                     {strings.Replace(fresh, "auth_enabled: true", "auth_enabled: false", 1), nil, false, 302, "/"},
		"sign-in off by env":              {fresh, map[string]string{"AUTH_ENABLED": "false"}, false, 302, "/"},
		"identity provider only":          {strings.Replace(withPassword("oidc_enabled: true\n"), "auth_enabled: true", "auth_enabled: false", 1), nil, false, 302, "/login"},
		"old file without setup_complete": {"password_hash: '" + tempHash() + "'\n", nil, false, 302, "/"},
	} {
		s := newSite(t, c.yaml, c.env)
		for _, send := range []func(b *browser) *httptest.ResponseRecorder{
			func(b *browser) *httptest.ResponseRecorder { return b.raw("GET", "/setup", "", http.NoBody) },
			func(b *browser) *httptest.ResponseRecorder {
				return b.post(wizardForm("Take-Over-1", "self_route_domain", "x.test"))
			},
			func(b *browser) *httptest.ResponseRecorder { return b.post(resetForm(tempPass, "Take-Over-1")) },
		} {
			b := s.browser(1)
			if c.admin {
				b.admin()
			}
			w := send(b)
			if w.Code != c.status || w.Header().Get("Location") != c.target || s.file("manager.yml") != c.yaml || s.file("dynamic.yml") != "" {
				t.Errorf("%s: %d %q, want %d %q\n%s", name, w.Code, w.Header().Get("Location"), c.status, c.target, s.file("manager.yml"))
			}
		}
	}
}

func TestProbesAreClosed(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.Write([]byte("{}")) }))
	defer srv.Close()
	done := strings.Replace(withPassword(""), "setup_complete: false", "setup_complete: true", 1)
	for name, c := range map[string]struct {
		yaml  string
		sess  auth.Session
		env   map[string]string
		want  int
		login int
	}{
		"after setup":            {done, auth.Session{"authenticated": true}, nil, 404, 403},
		"password, visitor":      {withPassword(""), nil, nil, 404, 401},
		"ADMIN_PASSWORD":         {fresh, nil, map[string]string{"ADMIN_PASSWORD": "x-y-z-1-2"}, 404, 401},
		"unreadable":             {"domains: [\n", nil, nil, 503, 401},
		"reset after setup":      {resetting(""), nil, nil, 404, 401},
		"session of an old life": {withPassword(""), auth.Session{"authenticated": true, "epoch": int64(1)}, nil, 404, 401},
		"session left alone":     {withPassword(""), auth.Session{"authenticated": true, "last_active": float64(1)}, nil, 404, 401},
	} {
		s := newSite(t, c.yaml, c.env)
		for path, want := range map[string]int{"/setup/test-crowdsec": c.want, "/setup/test-git": c.want, "/api/setup/test-connection": c.login} {
			sess := auth.Session{"csrf_token": "tok"}
			if c.sess != nil {
				sess["epoch"], sess["last_active"] = int64(2), float64(time.Now().Unix())
				for k, v := range c.sess {
					sess[k] = v
				}
			}
			if code, out := s.browser(1).with(sess).ask(path, map[string]any{"url": srv.URL, "repo_url": srv.URL + "/r", "key": "k"}); code != want {
				t.Errorf("%s: %s answers %d %v, want %d", name, path, code, out, want)
			}
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("%d requests were sent for people who may not ask", hits.Load())
	}
	s := newSite(t, fresh, nil)
	if code, out := s.browser(1).ask("/setup/test-crowdsec", map[string]any{"url": srv.URL}); code != 200 || out["ok"] != true || hits.Load() != 1 {
		t.Fatalf("an open setup: %d %v", code, out)
	}
	s.browser(2).post(wizardForm("The-Owner-1"))
	if code, _ := s.browser(1).ask("/setup/test-crowdsec", map[string]any{"url": srv.URL}); code != 404 || hits.Load() != 1 {
		t.Fatalf("after the wizard: %d, %d requests", code, hits.Load())
	}
}

func TestASessionThatIsOverDoesNotFinishSetup(t *testing.T) {
	for name, change := range map[string]auth.Session{"old password": {"epoch": int64(1)}, "idle": {"last_active": float64(1)}, "odd epoch": {"epoch": "x"}, "odd time": {"last_active": "x"}} {
		yaml := withPassword("must_change_password: true\n")
		s := newSite(t, yaml, nil)
		b := s.browser(1).admin()
		for k, v := range change {
			b.session[k] = v
		}
		b.with(b.session)
		wantTarget(t, b.post(wizardForm("Take-Over-1")), "/login")
		if s.file("manager.yml") != yaml || b.signedIn() {
			t.Errorf("%s: setup was finished", name)
		}
	}
}

func TestResetWindow(t *testing.T) {
	code := func() string { c, _ := auth.TOTPAt(secret, time.Now()); return c }
	kept := func(s *site) bool { return on(s.store.Load(), "setup_password_reset") && s.signInWorks(tempPass) }
	s := newSite(t, resetting(""), nil)
	for i, current := range []string{"", "wrong", tempPass + " ", tempHash()} {
		b := s.browser(i)
		if w := b.post(resetForm(current, "Brand-New-1")); w.Code != 200 || b.signedIn() || !kept(s) {
			t.Fatalf("temporary password %q: %d", current, w.Code)
		}
	}
	b := s.browser(9).with(auth.Session{"csrf_token": "tok", "planted": "x"})
	wantTarget(t, b.post(resetForm(tempPass, "Brand-New-1")), "/")
	if !b.signedIn() || b.session.Has("planted") || b.session.Has("csrf_token") || fmt.Sprint(b.session["epoch"]) != "3" || !s.signInWorks("Brand-New-1") {
		t.Fatalf("after the reset: %v", b.session)
	}
	if strings.Contains(s.logs.String(), "window closed after a successful sign-in") {
		t.Fatal("the reset itself left the window open")
	}
	again := s.browser(10)
	wantTarget(t, again.post(resetForm(tempPass, "Take-Over-1")), "/")
	wantTarget(t, again.post(resetForm("Brand-New-1", "Take-Over-1")), "/")
	if again.signedIn() || !s.signInWorks("Brand-New-1") {
		t.Fatal("the reset window works twice")
	}
	s = newSite(t, twoFactor(resetting("")), nil)
	for i, c := range []string{"", "000000x", "abc"} {
		if b := s.browser(i); b.post(resetForm(tempPass, "Brand-New-1", "code", c)).Code != 200 || b.signedIn() || !kept(s) {
			t.Fatalf("code %q accepted", c)
		}
	}
	b = s.browser(9)
	wantTarget(t, b.post(resetForm(tempPass, "Brand-New-1", "code", code())), "/")
	for name, c := range map[string]struct {
		yaml string
		env  map[string]string
	}{"ADMIN_PASSWORD": {resetting(""), map[string]string{"ADMIN_PASSWORD": "env-Pass-1"}},
		"provider only": {strings.Replace(resetting("oidc_enabled: true\n"), "auth_enabled: true", "auth_enabled: false", 1), nil}} {
		s := newSite(t, c.yaml, c.env)
		b := s.browser(1)
		wantTarget(t, b.post(resetForm(tempPass, "Brand-New-1")), "/login")
		if b.signedIn() || !s.signInWorks(tempPass) || on(s.store.Load(), "setup_password_reset") {
			t.Errorf("%s: the reset went through", name)
		}
	}
}

func TestResetWithoutAReadableTwoFactorSecretIsRefused(t *testing.T) {
	for name, stored := range map[string]string{"encrypted with another key": "gAAAAABnotarealtoken==", "damaged": "'0189!!'", "missing": "''"} {
		s := newSite(t, strings.Replace(twoFactor(resetting("")), "otp_secret: "+secret, "otp_secret: "+stored, 1), nil)
		wrong := s.browser(1)
		if w := wrong.post(resetForm("wrong", "Brand-New-1")); strings.Contains(w.Body.String(), "--disable-otp") {
			t.Errorf("%s: shown without the temporary password", name)
		}
		b := s.browser(2)
		w := b.post(resetForm(tempPass, "Brand-New-1", "code", "123456"))
		if w.Code != 200 || b.signedIn() || !strings.Contains(w.Body.String(), "--disable-otp") {
			t.Errorf("%s: %d, signed in %v", name, w.Code, b.signedIn())
		}
		if !on(s.store.Load(), "setup_password_reset") || !s.signInWorks(tempPass) {
			t.Errorf("%s: the refused reset changed something", name)
		}
		if !strings.Contains(s.logs.String(), "Run reset-password again with --disable-otp") {
			t.Errorf("%s: nothing in the log: %s", name, s.logs.String())
		}
	}
}

func TestParallelResets(t *testing.T) {
	s := newSite(t, resetting(""), nil)
	browsers := make([]*browser, 6)
	together(len(browsers), func(i int) {
		browsers[i] = s.browser(i)
		browsers[i].post(resetForm(tempPass, fmt.Sprintf("Brand-New-%d", i)))
	})
	owners := 0
	for i, b := range browsers {
		if b.signedIn() {
			owners++
			if !s.signInWorks(fmt.Sprintf("Brand-New-%d", i)) {
				t.Error("signed in with a password of someone else")
			}
		}
	}
	if owners != 1 {
		t.Fatalf("one temporary password reset %d times", owners)
	}
	for name, c := range map[string]struct {
		yaml  string
		env   string
		form  url.Values
		addr  func(int) int
		limit int64
	}{
		"password": {resetting(""), "LOGIN_FAILURE_LIMIT", resetForm("wrong", "Brand-New-1"), func(i int) int { return i }, 3},
		"code":     {twoFactor(resetting("")), "OTP_FAILURE_LIMIT", resetForm(tempPass, "Brand-New-1", "code", "abcdef"), func(i int) int { return i }, 3},
		"address":  {resetting(""), "OTP_FAILURE_LIMIT", resetForm("wrong", "Brand-New-1"), func(int) int { return 1 }, 5},
	} {
		s := newSite(t, c.yaml, map[string]string{c.env: "3 per minute"})
		var tried atomic.Int64
		together(20, func(i int) {
			if s.browser(c.addr(i)).post(c.form).Code == 200 {
				tried.Add(1)
			}
		})
		if tried.Load() != c.limit {
			t.Errorf("%s: %d tries, the limit is %d", name, tried.Load(), c.limit)
		}
	}
}

func TestFormsNeedTheirToken(t *testing.T) {
	for _, c := range []struct {
		yaml string
		form url.Values
	}{{fresh, wizardForm("Brand-New-1")}, {resetting(""), resetForm(tempPass, "Brand-New-1")}} {
		for _, token := range []string{"", "wrong", "to", "tokk", "é"} {
			s := newSite(t, c.yaml, nil)
			form := url.Values{}
			for k, v := range c.form {
				form[k] = v
			}
			form.Set("csrf_token", token)
			b := s.browser(1)
			if w := b.post(form); w.Code != 403 && !(token == "é" && w.Code == 400) || s.file("manager.yml") != c.yaml || b.signedIn() {
				t.Errorf("token %q: %d", token, w.Code)
			}
		}
	}
	s := newSite(t, fresh, nil)
	for _, path := range []string{"/setup/test-crowdsec", "/setup/test-git", "/api/setup/test-connection"} {
		b := s.browser(1)
		if w := b.raw("POST", path, "application/json", strings.NewReader(`{"url": "http://127.0.0.1:9", "repo_url": "http://127.0.0.1:9/r"}`)); w.Code != 403 {
			t.Errorf("%s without a token: %d", path, w.Code)
		}
	}
}

func TestOddRequestsAreReadLikeV1OrRefused(t *testing.T) {
	good := wizardForm("Take-Over-1").Encode()
	for name, c := range map[string]struct {
		body string
		want int
	}{"large": {good + "&x=" + strings.Repeat("x", 70000), 302}, "not UTF-8": {good + "&x=%FF", 302}, "many fields": {good + strings.Repeat("&a=1", 1200), 302},
		"over the limit": {good + "&x=" + strings.Repeat("x", 500_000), 413}, "raw bytes": {good + "&x=\xff", 403}} {
		s := newSite(t, fresh, nil)
		w := s.browser(1).raw("POST", "/setup", "application/x-www-form-urlencoded", strings.NewReader(c.body))
		if w.Code != c.want || (s.file("manager.yml") == fresh) != (c.want >= 400) {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	s := newSite(t, fresh, nil)
	for _, path := range []string{"/setup/test-crowdsec", "/setup/test-git", "/api/setup/test-connection"} {
		for _, body := range []string{strings.Repeat("[", 5000), `{"url": NaN}`, "\xff", strings.Repeat(" ", 70000) + "{}"} {
			b := s.browser(1)
			b.header = map[string]string{"X-CSRF-Token": "tok"}
			if w := b.raw("POST", path, "application/json", strings.NewReader(body)); w.Code != 400 && w.Code != 401 && w.Code != 413 && w.Code != 429 {
				t.Errorf("%s with %.10q: %d", path, body, w.Code)
			}
		}
	}
}

func TestASessionNobodyMadeIsNotSignedIn(t *testing.T) {
	s := newSite(t, withPassword(""), nil)
	for _, odd := range []auth.Session{{"epoch": "x"}, {"last_active": "x"}} {
		b := s.browser(1).admin()
		for k, v := range odd {
			b.session[k] = v
		}
		if code, _ := b.with(b.session).ask("/api/setup/test-connection", map[string]any{"url": "http://127.0.0.1:9"}); code != 401 {
			t.Fatalf("%v: %d", odd, code)
		}
	}
}

func TestFinishingStartsANewSession(t *testing.T) {
	s := newSite(t, fresh, nil)
	b := s.browser(1).with(auth.Session{"csrf_token": "tok", "planted": "x", "auth_method": "oidc", "epoch": int64(99)})
	wantTarget(t, b.post(wizardForm("The-Owner-1")), "/")
	if !b.signedIn() || b.session.Has("planted") || b.session.Has("csrf_token") || b.session.Has("auth_method") || fmt.Sprint(b.session["epoch"]) != "0" {
		t.Fatalf("session %v", b.session)
	}
	if !s.signInWorks("The-Owner-1") {
		t.Fatal("the password does not work")
	}
}

func TestSecretsStaySecret(t *testing.T) {
	secrets := map[string]string{"password": "S3cret-Owner-Pw", "traefik_api_password": "S3cret-Traefik", "crowdsec_api_key": "S3cret-Lapi", "crowdsec_machine_password": "S3cret-Machine",
		"git_backup_token": "S3cret-Git", "notify_token": "S3cret-Bot"}
	more := []string{"crowdsec_lapi_url", "http://l:1", "git_backup_repo", "https://g.test/r", "notify_kind", "telegram", "notify_token2", "42", "traefik_api_user", "u"}
	for k, v := range secrets {
		more = append(more, k, v)
	}
	for _, broken := range []bool{true, false} {
		s := newSite(t, fresh, nil)
		form := wizardForm(secrets["password"], more...)
		if broken {
			form.Set("domains", "")
		}
		w := s.browser(1).post(form)
		if broken != (w.Code == 200) {
			t.Fatal(w.Code)
		}
		w2 := s.browser(2).raw("GET", "/setup", "", http.NoBody)
		all := map[string]string{"page": w.Body.String(), "next page": w2.Body.String(), "log": s.logs.String(), "notifications": s.file("notifications.yml"),
			"counters": s.file(".rate_limits.json"), "manager.yml": s.file("manager.yml"), "dynamic.yml": s.file("dynamic.yml")}
		for where, content := range all {
			if strings.Contains(content, "S3cret") {
				t.Errorf("a secret is in %s", where)
			}
		}
		if st, err := os.Stat(s.store.Path); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("manager.yml %v %v", st, err)
		}
	}
	yaml := fresh + "traefik_api_password: S3cret-a\ncrowdsec_api_key: S3cret-b\ngit_backup_token: S3cret-c\noidc_client_secret: S3cret-d\nwebhook_url: http://S3cret-e\n"
	if body := newSite(t, yaml, nil).browser(1).raw("GET", "/setup", "", http.NoBody).Body.String(); strings.Contains(body, "S3cret") || !strings.Contains(body, "panel-0") {
		t.Error("a visitor sees a saved secret")
	}
}

var hostile = []string{"a\nsetup_complete: false\nauth_enabled: false", "a\r\nb: c", "'", `"`, `'"\`, "{a: b}", "[x", "a: b", "- a", "#x", "x #y", "&a", "*a", "!!python/x", "|", ">", "%TAG", "@", "`",
	"{{ env \"HOME\" }}", "__TM_TEMPLATE_0__", "\u2028x", "\u0085x", "true", "null", "~", "1e3", "0x1f", "2026-12-24", "<<", "---", "...", "é😀", "a\tb", "\x01", "${HOME}", "</script>"}

func TestValuesStayValuesInManagerYML(t *testing.T) {
	fields := map[string]string{"cert_resolver": "cert_resolver", "traefik_api_user": "traefik_api_user", "traefik_api_password": "traefik_api_password", "crowdsec_machine_id": "crowdsec_machine_id",
		"crowdsec_api_key": "crowdsec_api_key", "git_backup_username": "git_backup_username", "git_backup_token": "git_backup_token", "git_backup_branch": "git_backup_branch", "git_backup_repo": "git_backup_repo"}
	for _, v := range hostile {
		s := newSite(t, withPassword("must_change_password: true\n"), nil)
		form := wizardForm("", "crowdsec_lapi_url", "http://l:1", "git_backup_repo", "https://g.test/r", "notify_kind", "ntfy", "notify_url", v)
		for field := range fields {
			form.Set(field, v)
		}
		wantTarget(t, s.browser(1).admin().post(form), "/force-change-password")
		other := &settings.Store{Path: s.store.Path, Env: s.store.Env, Secrets: s.store.Secrets, Catalogs: s.store.Catalogs}
		now, unreadable := other.LoadState()
		for field, key := range fields {
			want := settings.PyStrip(v)
			if field == "traefik_api_password" {
				want = v
			}
			if got := text(now, key); got != want && !(field == "cert_resolver" && want == "null") {
				t.Errorf("%s: %q became %q", key, v, got)
			}
		}
		list, _ := get(now, "notification_channels").([]any)
		if unreadable != "" || !on(now, "setup_complete") || !on(now, "auth_enabled") || text(now, "password_hash") != tempHash() ||
			len(list) != 1 || text(list[0].(yamlrt.Map), "url") != settings.PyStrip(v) {
			t.Errorf("%q changed other settings: %s", v, s.file("manager.yml"))
		}
	}
}

func parsed(t *testing.T, content string) any {
	doc, err := ownfile.ParseConfig(content, 1<<20)
	if err != nil {
		t.Fatalf("%v in %s", err, content)
	}
	return doc.Value
}

func TestValuesStayValuesInTheRouteFile(t *testing.T) {
	const before = "http:\n  routers:\n    keep:\n      rule: Host(`keep.test`)\n      service: keep\n"
	for _, inDir := range []bool{false, true} {
		for _, v := range hostile {
			env := map[string]string{}
			name := "dynamic.yml"
			if inDir {
				env["CONFIG_DIR"], name = "<DIR>/dyn", "dyn/"+routes.SelfRouteFile
			}
			s := newSite(t, fresh, env)
			if !inDir {
				os.WriteFile(filepath.Join(s.dir, name), []byte(before), 0o644)
			}
			domain := settings.PyStrip("x" + v)
			w := s.browser(1).post(wizardForm("The-Owner-1", "self_route_domain", domain, "self_route_service", domain, "self_route_entry_point", domain, "cert_resolver", domain))
			if !plainValue(domain) {
				if w.Code != 200 || s.file(name) != map[bool]string{false: before}[inDir] || on(s.store.Load(), "setup_complete") {
					t.Errorf("%q: %d, %s", v, w.Code, s.file(name))
				}
				continue
			}
			wantTarget(t, w, "/")
			router := yamlrt.Map{{Key: "rule", Value: "Host(`" + domain + "`)"}, {Key: "entryPoints", Value: []any{domain}}, {Key: "service", Value: "traefik-manager"},
				{Key: "tls", Value: yamlrt.Map{{Key: "certResolver", Value: domain}}}}
			root, _ := parsed(t, s.file(name)).(yamlrt.Map)
			http, _ := get(root, "http").(yamlrt.Map)
			routers, _ := get(http, "routers").(yamlrt.Map)
			got, want := settings.PyRepr(get(routers, "traefik-manager")), settings.PyRepr(router)
			if got != want || len(root) != 1 || (len(routers) != 2) != inDir {
				t.Errorf("%q in the file:\n got %s\nwant %s\n%s", v, got, want, s.file(name))
			}
		}
	}
}

func TestTheRouteIsNeverWrittenOverOwnFiles(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"manager.yml":       {"CONFIG_PATHS": "<DIR>/manager.yml"},
		"agents.yml":        {"CONFIG_PATHS": "<DIR>/agents.yml"},
		"notifications.yml": {"CONFIG_PATHS": "<DIR>/link.yml"},
	} {
		s := newSite(t, fresh, env)
		os.WriteFile(filepath.Join(s.dir, "notifications.yml"), []byte("[]\n"), 0o600)
		os.Symlink(filepath.Join(s.dir, "notifications.yml"), filepath.Join(s.dir, "link.yml"))
		before := s.file(name)
		if w := s.browser(1).post(wizardForm("The-Owner-1", "self_route_domain", "a.test")); w.Code != 200 || s.file(name) != before || on(s.store.Load(), "setup_complete") {
			t.Errorf("%s: %d %s", name, w.Code, s.file(name))
		}
	}
	s := newSite(t, fresh, map[string]string{"CONFIG_DIR": "<DIR>"})
	own := filepath.Join(s.dir, routes.SelfRouteFile)
	os.WriteFile(filepath.Join(s.dir, "agents.yml"), []byte("agents: []\n"), 0o600)
	os.Symlink(filepath.Join(s.dir, "agents.yml"), own)
	wantTarget(t, s.browser(1).post(wizardForm("The-Owner-1", "self_route_domain", "a.test")), "/")
	if s.file("agents.yml") != "agents: []\n" || !strings.Contains(s.file(routes.SelfRouteFile), "a.test") {
		t.Errorf("a link was followed: %s", s.file("agents.yml"))
	}
}

func TestProbesDoNotCarrySecretsElsewhere(t *testing.T) {
	var mu sync.Mutex
	var elsewhere []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		elsewhere = append(elsewhere, r.URL.Path+fmt.Sprint(r.Header))
		mu.Unlock()
	}))
	defer other.Close()
	var seen atomic.Value
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") == "S3cret" {
			seen.Store("key")
		}
		if u, p, ok := r.BasicAuth(); ok {
			seen.Store(u + p)
		} else if strings.Contains(r.URL.Path, "info/refs") && r.URL.Query().Get("ask") == "" && strings.HasPrefix(r.URL.Path, "/ask") {
			w.Header().Set("WWW-Authenticate", `Basic realm="g"`)
			w.WriteHeader(401)
			return
		}
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	defer first.Close()
	s := newSite(t, withPassword(""), nil)
	b := s.browser(1).admin()
	for path, body := range map[string]map[string]any{
		"/setup/test-crowdsec":       {"url": first.URL, "key": "S3cret"},
		"/setup/test-git":            {"repo_url": first.URL + "/ask/r.git", "username": "u", "token": "S3cret"},
		"/api/setup/test-connection": {"url": first.URL, "user": "u", "password": "S3cret"},
	} {
		seen.Store("")
		code, out := b.ask(path, body)
		if seen.Load() == "" {
			t.Errorf("%s: the server never got the secret: %d %v", path, code, out)
		}
		if strings.Contains(fmt.Sprint(out), "S3cret") || strings.Contains(fmt.Sprint(out), base64.StdEncoding.EncodeToString([]byte("u:S3cret"))) {
			t.Errorf("%s: %v", path, out)
		}
	}
	if len(elsewhere) != 0 || strings.Contains(s.logs.String(), "S3cret") {
		t.Fatalf("followed %v\n%s", elsewhere, s.logs.String())
	}
}

func TestProbeErrorsHideWhatWasTyped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer srv.Close()
	s := newSite(t, withPassword(""), nil)
	b := s.browser(1).admin()
	inURL := strings.Replace(srv.URL, "http://", "http://u:S3cret@", 1)
	gone := "http://u:S3cret@127.0.0.1:1"
	for _, address := range []string{inURL, gone} {
		for path, body := range map[string]map[string]any{"/setup/test-crowdsec": {"url": address, "key": "S3cret"},
			"/setup/test-git": {"repo_url": address + "/r.git"}, "/api/setup/test-connection": {"url": address}} {
			if code, out := b.ask(path, body); code != 200 || out["ok"] != false || strings.Contains(fmt.Sprint(out), "S3cret") {
				t.Errorf("%s %s: %d %v", path, address, code, out)
			}
		}
	}
	if strings.Contains(s.logs.String(), "S3cret") {
		t.Error(s.logs.String())
	}
}

func TestProbeAddresses(t *testing.T) {
	s := newSite(t, withPassword(""), nil)
	n := 0
	for _, host := range []string{"169.254.169.254", "[fe80::1]", "0.0.0.0", "[::]", "224.0.0.1", "255.255.255.255", "[::ffff:169.254.169.254]", "0xa9fea9fe", "2852039166"} {
		for path, key := range map[string]string{"/setup/test-crowdsec": "url", "/setup/test-git": "repo_url", "/api/setup/test-connection": "url"} {
			for _, scheme := range []string{"http://", "https://", "file://", "gopher://", "ftp://", "ext::", ""} {
				n++
				b := s.browser(n % 200).admin()
				b.addr = fmt.Sprintf("203.0.%d.%d", n/200, n%200)
				if code, out := b.ask(path, map[string]any{key: scheme + host + "/x"}); code != 400 || out["ok"] != false {
					t.Errorf("%s %s%s: %d %v", path, scheme, host, code, out)
				}
			}
		}
	}
}

func TestProbesEndWithEndlessServers(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/silent") {
			select {
			case <-stop:
			case <-r.Context().Done():
			}
			return
		}
		for r.Context().Err() == nil {
			if _, err := w.Write(bytes.Repeat([]byte("x"), 1<<16)); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	defer close(stop)
	s := newSite(t, withPassword(""), nil)
	together(4, func(i int) {
		path := []string{"/setup/test-crowdsec", "/api/setup/test-connection"}[i%2]
		start := time.Now()
		_, out := s.browser(i).admin().ask(path, map[string]any{"url": srv.URL + []string{"", "/silent"}[i/2]})
		if took := time.Since(start); took > 12*time.Second || (out["ok"] == true) != (i == 0) {
			t.Errorf("%s: %v after %v", path, out, took)
		}
	})
}

func TestOnlyOurOwnLabels(t *testing.T) {
	const id = "f00dcafe00010000000000000000000000000000000000000000000000000001"
	labels := func(host string) map[string]string {
		return map[string]string{"traefik.http.routers.r.rule": "Host(`" + host + "`)"}
	}
	list := []container{{"aaaaaaaaaaaaaaaa", "traefik-manager-old", labels("other.test")}, {id, "tm", labels("mine.test")}, {"bbbbbbbbbbbbbbbb", "traefik-manager", labels("third.test")}}
	mount := "1 2 0:1 /var/lib/docker/containers/" + id + "/hostname /etc/hostname rw - ext4 /dev/x rw\n"
	for _, c := range []struct{ hostname, mounts, want string }{
		{"", "", ""}, {"tm", "", ""}, {"f", "", ""}, {"f00dcafe", "", ""}, {"f00dcafe0001", "", "mine.test"}, {id, "", "mine.test"}, {"f00dcafe0002", "", ""},
		{"", mount, "mine.test"}, {"myhost", mount, "mine.test"}, {"", strings.Replace(mount, "/etc/hostname", "/data", 1), ""},
		{"", strings.Replace(mount, "/docker/containers/", "/docker/volumes/", 1), ""},
	} {
		control := &traefikctl.Control{Lookup: func(k string) (string, bool) { return map[string]string{"HOSTNAME": c.hostname}[k], true },
			Transport: &fakeDocker{list: &list}, Mounts: func() string { return c.mounts }}
		got, err := control.OwnLabels(context.Background())
		domain, _ := routes.OwnRouteFromLabels(got)
		if err != nil || domain != c.want {
			t.Errorf("HOSTNAME %q, mounts %.40q: %q %v, want %q", c.hostname, c.mounts, domain, err, c.want)
		}
	}
}

func TestUpgradeFixturesKeepSetupClosed(t *testing.T) {
	root := filepath.Join("..", "..", "contract", "upgrade", "fixtures")
	versions, err := os.ReadDir(root)
	if err != nil || len(versions) != 18 {
		t.Fatalf("%d fixtures, %v", len(versions), err)
	}
	for _, v := range versions {
		raw, err := os.ReadFile(filepath.Join(root, v.Name(), "config", "manager.yml"))
		if err != nil {
			t.Fatal(err)
		}
		s := newSite(t, string(raw), nil)
		otpKey, _ := os.ReadFile(filepath.Join(root, v.Name(), "config", ".otp_key"))
		s.env["OTP_ENCRYPTION_KEY"] = strings.TrimSpace(string(otpKey))
		for i, form := range []url.Values{wizardForm("Take-Over-1"), resetForm("Fixture-pass-123", "Take-Over-1")} {
			wantTarget(t, s.browser(i).post(form), "/")
			wantTarget(t, s.browser(i).raw("GET", "/setup", "", http.NoBody), "/")
		}
		for _, path := range []string{"/setup/test-crowdsec", "/setup/test-git"} {
			if code, _ := s.browser(3).ask(path, map[string]any{}); code != 404 {
				t.Errorf("%s: %s answers %d", v.Name(), path, code)
			}
		}
		if !reflect.DeepEqual(s.file("manager.yml"), string(raw)) {
			t.Errorf("%s: manager.yml changed", v.Name())
		}
	}
}

type onFirstRead struct {
	io.Reader
	do func()
}

func (r *onFirstRead) Read(p []byte) (int, error) {
	if r.do != nil {
		r.do()
		r.do = nil
	}
	return r.Reader.Read(p)
}

func TestTheFileBreaksWhileTheFormArrives(t *testing.T) {
	const broken = "domains: [\n"
	s := newSite(t, fresh, nil)
	for i, path := range []string{"/setup", "/setup/test-crowdsec", "/setup/test-git"} {
		os.WriteFile(s.store.Path, []byte(fresh), 0o600)
		body, ctype, want := wizardForm("Take-Over-1", "self_route_domain", "x.test").Encode(), "application/x-www-form-urlencoded", 503
		if i > 0 {
			body, ctype, want = `{"url": "http://127.0.0.1:9", "repo_url": "http://127.0.0.1:9/r"}`, "application/json", 404
		}
		b := s.browser(i)
		b.header = map[string]string{"X-CSRF-Token": "tok"}
		w := b.raw("POST", path, ctype, &onFirstRead{strings.NewReader(body), func() { os.WriteFile(s.store.Path, []byte(broken), 0o600) }})
		if w.Code != want || b.signedIn() || s.file("manager.yml") != broken || s.file("dynamic.yml") != "" || strings.Contains(w.Body.String(), s.dir) {
			t.Errorf("%s: %d %.200s", path, w.Code, w.Body)
		}
	}
}
