package launcher

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/startup"
)

const fixturePassword = "Fixture-pass-123"

func upgradeFixtures(t *testing.T) map[string]string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join("..", "..", "contract", "upgrade", "fixtures", "*", "config", "manager.yml"))
	if len(files) != 18 {
		t.Fatalf("%d fixtures", len(files))
	}
	out := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(filepath.Dir(filepath.Dir(f)))] = string(b)
	}
	return out
}

type liveGate struct {
	http.Handler
	path  string
	store *settings.Store
	codec *auth.SessionCodec
}

func openGate(t *testing.T, text string) *liveGate {
	t.Helper()
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.yml")
	os.WriteFile(path, []byte(text), 0o600)
	startEnv(t, map[string]string{"SETTINGS_PATH": path, "CONFIG_PATHS": filepath.Join(dir, "dynamic.yml"), "BACKUP_DIR": filepath.Join(dir, "backups")})
	parts := goHandlers(&Config{AppDir: root}, log.New(io.Discard, "", 0))
	key := []byte(strings.Repeat("k", 64))
	g, err := gate.New(gate.Config{AppDir: root, SecretKey: key, Getenv: os.Getenv, Handlers: parts.handlers, Rates: parts.rates,
		Watch: parts.start.Settings.Watch})
	if err != nil {
		t.Fatal(err)
	}
	return &liveGate{g, path, parts.start.Settings, auth.NewSessionCodec(key)}
}

func (g *liveGate) ask(t *testing.T, path string, epoch int) int {
	t.Helper()
	r := httptest.NewRequest("GET", "http://localhost"+path, nil)
	r.RemoteAddr = "192.0.2.10:4242"
	if epoch >= 0 {
		cookie, err := g.codec.Encode(auth.Session{"authenticated": true, "epoch": epoch, "last_active": float64(time.Now().Unix())}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: cookie})
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	return w.Code
}

func TestNoCutOfAnyFixtureOpensAnything(t *testing.T) {
	files := upgradeFixtures(t)
	only := files["1.17.1"]
	for from, to := range map[string]string{"auth_enabled: true": "auth_enabled: false", "oidc_enabled: false": "oidc_enabled: true",
		"session_epoch: 1": "session_epoch: 12", "otp_enabled: true": "otp_enabled: false",
		"oidc_allowed_emails: ''": "oidc_allowed_emails: a@a.test", "oidc_allowed_groups: ''": "oidc_allowed_groups: admins"} {
		if !strings.Contains(only, from) {
			t.Fatalf("no %s", from)
		}
		only = strings.Replace(only, from, to, 1)
	}
	files["provider only"] = only
	files["no codes"] = strings.Replace(strings.Replace(files["1.17.1"], "otp_enabled: true", "otp_enabled: false", 1), "session_epoch: 1", "session_epoch: 12", 1)
	for name, text := range files {
		t.Run(name, func(t *testing.T) {
			g := openGate(t, text)
			whole, bad := g.store.LoadState()
			if bad != "" {
				t.Fatal(bad)
			}
			current, _ := whole.Get("session_epoch")
			if code := g.ask(t, "/setup", -1); code != 302 {
				t.Fatalf("/setup answers %d", code)
			}
			locked, open := 0, 0
			for n := len(text) - 1; n >= 0; n-- {
				os.WriteFile(g.path, []byte(text[:n]), 0o600)
				now, bad := g.store.LoadState()
				if setup := g.ask(t, "/setup", -1); setup != 503 && (bad != "" || setup != 302) {
					t.Fatalf("cut at %d: /setup answers %d, locked %q", n, setup, bad)
				}
				if code := g.ask(t, "/api/manager/version", -1); code != 401 {
					t.Fatalf("cut at %d: a visitor gets %d", n, code)
				}
				if settings.PyStr(current) != "0" {
					if code := g.ask(t, "/api/manager/version", 0); code != 401 {
						t.Fatalf("cut at %d: a session that is over gets %d", n, code)
					}
				}
				if bad != "" {
					locked++
					continue
				}
				open++
				for _, k := range []string{"auth_enabled", "password_hash", "setup_complete", "session_epoch", "otp_enabled", "otp_secret", "oidc_enabled",
					"oidc_allowed_emails", "oidc_allowed_groups", "oidc_allow_any_authenticated"} {
					was, _ := whole.Get(k)
					is, _ := now.Get(k)
					if settings.PyRepr(was) != settings.PyRepr(is) {
						t.Fatalf("cut at %d: %s changed and the file is used", n, k)
					}
				}
			}
			if locked < 500 || open < 5 {
				t.Errorf("%d locked, %d used", locked, open)
			}
			os.WriteFile(g.path, []byte(text), 0o600)
			if _, bad := g.store.LoadState(); bad != "" || g.ask(t, "/setup", -1) != 302 {
				t.Errorf("whole again, still locked: %s", bad)
			}
		})
	}
}

type program struct {
	t    *testing.T
	dir  string
	path string
	addr string
	cmd  *exec.Cmd
	logs *safeBuffer
}

func newProgram(t *testing.T, text string) *program {
	dir := t.TempDir()
	p := &program{t: t, dir: dir, path: filepath.Join(dir, "manager.yml")}
	key, err := os.ReadFile(filepath.Join("..", "..", "contract", "upgrade", "fixtures", "1.17.1", "config", ".otp_key"))
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, ".otp_key"), key, 0o600)
	p.write(text)
	return p
}

func (p *program) env() []string {
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + p.dir, "SETTINGS_PATH=" + p.path, "CONFIG_PATHS=" + filepath.Join(p.dir, "dynamic.yml"),
		"BACKUP_DIR=" + filepath.Join(p.dir, "backups"), "TM_APP_DIR=" + root, "DOCKER_HOST=tcp://127.0.0.1:9", "GUNICORN_BIND=" + p.addr}
}

func (p *program) write(text string) { os.WriteFile(p.path, []byte(text), 0o600) }

func (p *program) read() string {
	b, _ := os.ReadFile(p.path)
	return string(b)
}

func (p *program) start() {
	p.t.Helper()
	p.addr, p.logs = freeAddr(p.t), &safeBuffer{}
	p.cmd = exec.Command(os.Args[0])
	p.cmd.Env, p.cmd.Stderr, p.cmd.Stdout = append(p.env(), serveEnv+"=1"), p.logs, p.logs
	if err := p.cmd.Start(); err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(p.stop)
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if resp, err := http.Get("http://" + p.addr + "/api/health"); err == nil {
			resp.Body.Close()
			if strings.Contains(p.logs.String(), startup.UpAndReady) {
				return
			}
		}
	}
	p.t.Fatalf("does not start\n%s", p.logs)
}

func (p *program) stop() {
	if p.cmd != nil && p.cmd.ProcessState == nil {
		p.cmd.Process.Signal(os.Interrupt)
		p.cmd.Wait()
	}
}

type person struct {
	p *program
	c *http.Client
}

func (p *program) person() *person {
	jar, _ := cookiejar.New(nil)
	return &person{p, &http.Client{Jar: jar, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

var tokenField = regexp.MustCompile(`name="csrf_token"[^>]*value="([^"]+)"`)

func (v *person) get(path string) (int, string, string) {
	v.p.t.Helper()
	resp, err := v.c.Get("http://" + v.p.addr + path)
	if err != nil {
		v.p.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Location"), string(b)
}

func (v *person) signIn(password string) (int, string) {
	v.p.t.Helper()
	os.Remove(filepath.Join(v.p.dir, auth.RateStoreFile))
	_, _, page := v.get("/login")
	m := tokenField.FindStringSubmatch(page)
	if m == nil {
		v.p.t.Fatalf("no form\n%s", page)
	}
	resp, err := v.c.PostForm("http://"+v.p.addr+"/login", url.Values{"csrf_token": {m[1]}, "password": {password}})
	if err != nil {
		v.p.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("Location")
}

func (p *program) wantClosed(what string) {
	p.t.Helper()
	if code, _, body := p.person().get("/setup"); code != 503 || strings.Contains(body, "password_hash") {
		p.t.Errorf("%s: /setup answers %d %s", what, code, body)
	}
	if code, _, _ := p.person().get("/api/routes"); code != 401 {
		p.t.Errorf("%s: a visitor gets %d", what, code)
	}
	if code, to := p.person().signIn(fixturePassword); code != 200 {
		p.t.Errorf("%s: the password signs in: %d %s", what, code, to)
	}
}

func (p *program) wantSignIn(what, password, to string) *person {
	p.t.Helper()
	v := p.person()
	if code, got := v.signIn(password); code != 302 || got != to {
		p.t.Fatalf("%s: %d %q, want %q\n%s", what, code, got, to, p.logs)
	}
	return v
}

func without(text, key string) string {
	return regexp.MustCompile(`(?m)^(?:  ")?`+key+`"?:.*\n`).ReplaceAllString(text, "")
}

func with(text, key, value string) string {
	line := regexp.MustCompile(`(?m)^((?:  ")?` + key + `"?: ).*?(,?)$`)
	return line.ReplaceAllString(text, "${1}"+strings.ReplaceAll(value, "$", "$$")+"${2}")
}

func TestTheRunningProgramKeepsADamagedFileClosed(t *testing.T) {
	text := upgradeFixtures(t)["1.17.1"]
	p := newProgram(t, text)
	p.start()
	noCodes := with(p.read(), "otp_enabled", "false")
	p.write(noCodes)
	v := p.wantSignIn("before", fixturePassword, "/")
	if code, _, _ := v.get("/api/routes"); code != 200 {
		t.Fatalf("signed in, but %d", code)
	}
	p.write(with(noCodes, "otp_enabled", "true"))
	whole := p.read()
	for name, damaged := range map[string]string{"empty": "", "cut before otp_enabled": whole[:strings.Index(whole, "  \"otp_enabled\"")],
		"no password_hash": without(whole, "password_hash"), "a broken part": whole + "---\na: [\n"} {
		p.write(damaged)
		p.wantClosed(name)
		code, _, body := v.get("/api/routes")
		if code != 503 || !strings.Contains(body, "settings_unreadable") || strings.Contains(body, "restart Traefik Manager") == (name == "a broken part" || strings.HasPrefix(name, "cut")) {
			t.Errorf("%s: who is signed in gets %d %s", name, code, body)
		}
		if p.read() != damaged {
			t.Errorf("%s: the file was written", name)
		}
	}
	p.write(whole)
	os.Remove(p.path)
	p.person().get("/")
	p.wantClosed("missing")
	if code, _, body := v.get("/api/routes"); code != 503 || !strings.Contains(body, "the file is gone") {
		t.Errorf("missing: who is signed in gets %d %s", code, body)
	}
	if _, err := os.Lstat(p.path); err == nil {
		t.Error("the missing file is back")
	}
	p.write(whole)
	p.wantSignIn("whole again", fixturePassword, "/login/otp")
	if strings.Contains(p.logs.String(), "AUTO-GENERATED") {
		t.Error("a password was made while the program ran")
	}
}

func TestTheDocumentedRecoveryWorks(t *testing.T) {
	text := upgradeFixtures(t)["1.17.1"]
	made := regexp.MustCompile(`Password: (\S+)`)
	t.Run("method 3", func(t *testing.T) {
		p := newProgram(t, text)
		p.start()
		p.person().get("/")
		p.write(with(without(p.read(), "password_hash"), "otp_enabled", "false"))
		p.wantClosed("between the edit and the restart")
		p.stop()
		p.start()
		m := made.FindStringSubmatch(p.logs.String())
		if m == nil {
			t.Fatalf("no password in the log\n%s", p.logs)
		}
		if code, to, _ := p.person().get("/setup"); code != 302 || to != "/login" && to != "/force-change-password" {
			t.Errorf("/setup: %d %s", code, to)
		}
		p.wantSignIn("temporary password", m[1], "/force-change-password")
	})
	t.Run("method 4", func(t *testing.T) {
		hash, _ := auth.HashPassword("a-brand-new-password")
		for _, restart := range []bool{false, true} {
			p := newProgram(t, text)
			p.start()
			p.person().get("/")
			p.write(with(p.read(), "password_hash", `"`+hash+`"`))
			if restart {
				p.stop()
				p.start()
			}
			p.wantSignIn("the new hash", "a-brand-new-password", "/login/otp")
		}
	})
	t.Run("codes off", func(t *testing.T) {
		for _, restart := range []bool{false, true} {
			p := newProgram(t, text)
			p.start()
			p.wantSignIn("before", fixturePassword, "/login/otp")
			p.write(with(p.read(), "otp_enabled", "false"))
			if restart {
				p.stop()
				p.start()
			}
			p.wantSignIn("after", fixturePassword, "/")
		}
	})
	t.Run("an old copy comes back", func(t *testing.T) {
		p := newProgram(t, text)
		p.start()
		copied := with(p.read(), "otp_enabled", "false")
		p.write(with(p.read(), "session_epoch", "9"))
		p.wantSignIn("before", fixturePassword, "/login/otp")
		p.write(copied)
		p.wantSignIn("after", fixturePassword, "/")
	})
	t.Run("a deleted file", func(t *testing.T) {
		p := newProgram(t, text)
		p.start()
		p.person().get("/")
		os.Remove(p.path)
		p.wantClosed("deleted")
		p.stop()
		p.start()
		m := made.FindStringSubmatch(p.logs.String())
		if m == nil {
			t.Fatal("no password in the log")
		}
		if code, to, _ := p.person().get("/setup"); code != 302 || to != "/login" {
			t.Errorf("/setup: %d %s", code, to)
		}
	})
}

func TestTheResetCommandInAnotherProcess(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "tm")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/traefik-manager").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	text := upgradeFixtures(t)["1.17.1"]
	for _, c := range []struct {
		name   string
		args   []string
		damage bool
		to     string
	}{
		{"keeps codes", []string{"--stdin"}, false, "/login/otp"},
		{"codes off", []string{"--stdin", "--disable-otp"}, false, "/"},
		{"after the hash was deleted", []string{"--stdin", "--disable-otp"}, true, "/"},
		{"temporary", nil, false, "/login/otp"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newProgram(t, text)
			p.start()
			p.wantSignIn("before", fixturePassword, "/login/otp")
			if c.damage {
				p.write(without(p.read(), "password_hash"))
				p.wantClosed("deleted")
			}
			cmd := exec.Command(bin, append([]string{"reset-password"}, c.args...)...)
			cmd.Env, cmd.Stdin = p.env(), strings.NewReader("a-brand-new-password\n")
			var out bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &out
			if err := cmd.Run(); err != nil {
				t.Fatalf("%v\n%s", err, &out)
			}
			password := "a-brand-new-password"
			if m := regexp.MustCompile(`temporary password: (\S+)`).FindStringSubmatch(out.String()); m != nil {
				password = m[1]
			}
			p.wantSignIn("after", password, c.to)
		})
	}
}

func TestAResetOfAnEmptiedFileWorksAfterARestart(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "tm")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/traefik-manager").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	p := newProgram(t, upgradeFixtures(t)["1.17.1"])
	p.start()
	p.person().get("/")
	p.write("")
	cmd := exec.Command(bin, "reset-password", "--stdin")
	cmd.Env, cmd.Stdin = p.env(), strings.NewReader("a-brand-new-password\n")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "Restart Traefik Manager if it is running, or this password does not work.") {
		t.Fatalf("%v\n%s", err, out)
	}
	if code, _ := p.person().signIn("a-brand-new-password"); code != 200 {
		t.Errorf("before the restart: %d", code)
	}
	p.stop()
	p.start()
	if code, to := p.person().signIn("a-brand-new-password"); code != 302 || to == "/login" {
		t.Errorf("after the restart: %d %s", code, to)
	}
}

func TestTheProgramsOwnChangesAreNoDamage(t *testing.T) {
	g := openGate(t, upgradeFixtures(t)["1.17.1"])
	for _, change := range []settings.Changes{
		{{Key: "otp_secret", Value: ""}, {Key: "otp_enabled", Value: false}},
		{{Key: "auth_enabled", Value: false}, {Key: "oidc_enabled", Value: true}},
		{{Key: "auth_enabled", Value: true}, {Key: "oidc_enabled", Value: false}},
		{{Key: "must_change_password", Value: true}, {Key: "setup_password_reset", Value: true}},
	} {
		if _, err := g.store.BumpSessionEpoch(change); err != nil {
			t.Fatal(err)
		}
		if _, bad := g.store.LoadState(); bad != "" || g.ask(t, "/api/manager/version", -1) == 503 {
			t.Errorf("%v: locked: %s", change, bad)
		}
	}
	b, _ := json.Marshal(g.store.Unreadable())
	if string(b) != `""` {
		t.Error(string(b))
	}
}

func TestARequestIsOneLogLine(t *testing.T) {
	p := newProgram(t, upgradeFixtures(t)["1.17.1"])
	p.start()
	for _, name := range []string{"%0A2026-12-24%2000:00:00,000%20[INFO]%20[traefik-manager]%20second", "%E2%80%A8second", "%C2%85second", "%0D%1B[2Jsecond"} {
		resp, err := http.Post("http://"+p.addr+"/api/agents/proxy/x"+name+"/api/health", "application/json", strings.NewReader("{}"))
		if err != nil || resp.StatusCode != 403 {
			t.Fatal(resp, err)
		}
		resp.Body.Close()
	}
	p.stop()
	text := p.logs.String()
	if strings.Count(text, "second") != 4 || strings.ContainsAny(text, "\r\x1b\u0085\u2028") {
		t.Errorf("%q", text)
	}
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if !lineHead.MatchString(line) {
			t.Errorf("a line of its own: %q", line)
		}
	}
}
