package command

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/launcher"
	"github.com/chr0nzz/traefik-manager/internal/ownfile/v1form"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

const (
	testKey = "oQ0Qo3bS2lJt9C6zq0yF3xH1n6m8VvW2kq1Xb5u7Y4A="
	good    = "a-brand-new-password"
)

type run struct {
	code     int
	out, err string
}

func with(env map[string]string, stdin io.Reader, ask func(string) (string, error), args ...string) run {
	var out, errs bytes.Buffer
	c := &Command{Args: args, Stdin: stdin, Stdout: &out, Stderr: &errs, Ask: ask, Serve: func(launcher.TLSFiles) int { return 99 },
		Lookup: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}
	code := c.Run()
	return run{code, out.String(), errs.String()}
}

func folder(t *testing.T, manager *string) (map[string]string, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "manager.yml")
	if manager != nil {
		os.WriteFile(path, []byte(*manager), 0o600)
	}
	return map[string]string{"SETTINGS_PATH": path, "OTP_ENCRYPTION_KEY": testKey}, path
}

var (
	token = regexp.MustCompile(`gAAAAA[A-Za-z0-9_\-=]+`)
	hash  = regexp.MustCompile(`\$2b\$12\$[./A-Za-z0-9]{53}`)
	shown = regexp.MustCompile(`(temporary password: )(\S+)`)
)

const restartLines = "manager.yml was missing, empty or cut off. What was missing has its default value now.\nRestart Traefik Manager if it is running, or this password does not work.\n"

func TestAResetOfADamagedFileAsksForARestart(t *testing.T) {
	const whole = "auth_enabled: true\npassword_hash: x\nsetup_complete: true\nsession_epoch: 1\notp_enabled: false\n"
	for name, c := range map[string]struct {
		text string
		asks bool
	}{
		"whole": {whole, false}, "no password_hash": {strings.Replace(whole, "password_hash: x\n", "", 1), false}, "before the setup": {strings.Replace(whole, "setup_complete: true", "setup_complete: false", 1), false},
		"empty": {"", true}, "only a comment": {"# x\n", true}, "cut before the password": {"auth_enabled: true\n", true}, "from before setup_complete": {"password_hash: x\n", false},
	} {
		env, _ := folder(t, &c.text)
		if got := with(env, strings.NewReader(good), nil, "traefik-manager", "reset-password", "--stdin"); got.code != 0 || strings.Contains(got.out, restartLines) != c.asks {
			t.Errorf("%s: %+v", name, got)
		}
	}
	env, _ := folder(t, nil)
	if got := with(env, strings.NewReader(good), nil, "traefik-manager", "reset-password", "--stdin"); !strings.Contains(got.out, restartLines) {
		t.Errorf("missing: %+v", got)
	}
}

func TestResetMatchesV1(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "reset.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, _ := gzip.NewReader(f)
	var cases []struct {
		Args, Ask      []string
		Stdin, Admin   string
		Input, Manager *string
		Exit           int
		Stdout, Stderr string
	}
	if err := json.NewDecoder(zr).Decode(&cases); err != nil || len(cases) < 55 {
		t.Fatal(err, len(cases))
	}
	fernet, _ := auth.NewFernet(testKey)
	otp := fernet.Encrypt([]byte("JBSWY3DPEHPK3PXP"))
	for _, name := range []string{"flask", "/usr/local/bin/traefik-manager"} {
		for i, c := range cases {
			input := c.Input
			if input != nil {
				text := strings.ReplaceAll(*input, "@OTP@", otp)
				input = &text
			}
			env, path := folder(t, input)
			env["ADMIN_PASSWORD"] = c.Admin
			raw := make([]byte, 0, len(c.Stdin))
			for _, r := range c.Stdin {
				raw = append(raw, byte(r))
			}
			left := c.Ask
			ask := func(string) (string, error) {
				a := left[0]
				left = left[1:]
				return a, nil
			}
			got := with(env, bytes.NewReader(raw), ask, append([]string{name, "reset-password"}, c.Args...)...)
			password := ""
			if m := shown.FindStringSubmatch(got.out); m != nil {
				password = m[2]
			}
			called := strings.NewReplacer("flask reset-password", filepath.Base(name)+" reset-password")
			if fresh := input == nil || strings.TrimSpace(*input) == ""; c.Exit == 0 && strings.Contains(got.out, restartLines) != (fresh && len(c.Args)+len(got.out) > 0 && !strings.Contains(got.out, "Usage:")) {
				t.Errorf("%d %v: asks for a restart: %q", i, c.Args, got.out)
			}
			got.out = strings.Replace(got.out, restartLines, "", 1)
			if out := shown.ReplaceAllString(got.out, "${1}PASSWORD"); got.code != c.Exit || out != called.Replace(c.Stdout) || got.err != called.Replace(c.Stderr) {
				t.Errorf("%d %v: exit %d %q %q\nwant %d %q %q", i, c.Args, got.code, out, got.err, c.Exit, c.Stdout, c.Stderr)
			}
			after, readErr := os.ReadFile(path)
			if c.Exit != 0 || len(c.Args) > 0 && c.Args[0] == "--help" {
				if input == nil && readErr == nil || input != nil && string(after) != *input {
					t.Errorf("%d %v: the file changed", i, c.Args)
				}
				continue
			}
			stored := hash.FindString(string(after))
			if password != "" && !auth.CheckPassword(password, stored) {
				t.Errorf("%d %v: the shown password does not work", i, c.Args)
			}
			text := token.ReplaceAllStringFunc(string(after), func(s string) string { p, _ := fernet.Decrypt(s); return "ENC(" + string(p) + ")" })
			if text = hash.ReplaceAllString(text, "HASH"); c.Manager == nil || !v1form.Same(text, *c.Manager) {
				t.Errorf("%d %v:\n got %s\nwant %s", i, c.Args, text, *c.Manager)
			}
			if input != nil && *input != "" && !json.Valid([]byte(*input)) {
				kept, _ := os.ReadFile(path + ".before-json")
				st, err := os.Stat(path + ".before-json")
				if err != nil || st.Mode().Perm() != 0o600 || !v1form.Same(string(v1form.JSON(string(kept))), *input) && !strings.Contains(string(kept), "gAAAAA") {
					t.Errorf("%d %v: no copy of the old file: %v %q", i, c.Args, err, kept)
				}
			}
		}
	}
}

func TestTheChosenPasswordWorksAndIsNeverWrittenOut(t *testing.T) {
	text := "password_hash: x\nsession_epoch: 4\n"
	for _, args := range [][]string{{"--stdin"}, {"--password", good}, {"--prompt"}} {
		env, path := folder(t, &text)
		got := with(env, strings.NewReader(good+"\n"), func(string) (string, error) { return good, nil }, append([]string{"traefik-manager", "reset-password"}, args...)...)
		after, _ := os.ReadFile(path)
		if got.code != 0 || !auth.CheckPassword(good, hash.FindString(string(after))) || strings.Contains(got.out+got.err+string(after), good) {
			t.Errorf("%v: %+v", args, got)
		}
		if !strings.Contains(string(after), "\"session_epoch\": 5,") {
			t.Errorf("%v: open sessions stay", args)
		}
	}
}

func TestStdinReadsOneLineWithoutWaitingForTheEnd(t *testing.T) {
	env, _ := folder(t, nil)
	r, w := io.Pipe()
	defer w.Close()
	done := make(chan run, 1)
	go func() { done <- with(env, r, nil, "flask", "reset-password", "--stdin") }()
	go io.WriteString(w, good+"\n")
	select {
	case got := <-done:
		if got.code != 0 {
			t.Errorf("%+v", got)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("waits for the end of the input")
	}
	if got := with(env, strings.NewReader(strings.Repeat("a", 1<<20)), nil, "flask", "reset-password", "--stdin"); got.code != 1 || !strings.Contains(got.err, "72 bytes") {
		t.Errorf("%+v", got)
	}
}

func TestAnUnreadableFileIsKeptAndToldApart(t *testing.T) {
	for name, text := range map[string]string{"broken": "password_hash: [x\n", "cut JSON": "{\n  \"password_hash\": \"x\",\n  \"doma", "a list": "- a\n", "not text": "a: \xff\n",
		"a number out of range": "route_check_interval: .inf\npassword_hash: x\n"} {
		env, path := folder(t, &text)
		got := with(env, strings.NewReader(good), nil, "traefik-manager", "reset-password", "--stdin")
		if now, _ := os.ReadFile(path); got.code != 1 || got.out != "" || string(now) != text || !strings.Contains(got.err, "Fix or restore the file first") {
			t.Errorf("%s: %+v %q", name, got, now)
		}
	}
	env, path := folder(t, nil)
	syscall.Mkfifo(path, 0o600)
	done := make(chan run, 1)
	go func() { done <- with(env, nil, nil, "traefik-manager", "reset-password") }()
	select {
	case got := <-done:
		if got.code != 1 || strings.Contains(got.out, "password:") {
			t.Errorf("%+v", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("waits on the pipe")
	}
}

func TestFilesV1ReadsButGoHandsOverCanBeReset(t *testing.T) {
	for name, text := range map[string]string{"a tab": "domains: [a.test] # x\ty\npassword_hash: x\n", "a tag": "domains: !!seq [a.test]\npassword_hash: x\n",
		"JSON": "{\n  \"domains\": [\n    \"a.test\"\n  ],\n  \"password_hash\": \"x\"\n}\n", "JSON and YAML": "{\n  \"domains\": [\"b.test\"]\n}\ndomains: [a.test]\n"} {
		env, path := folder(t, &text)
		got := with(env, strings.NewReader(good), nil, "traefik-manager", "reset-password", "--stdin")
		store := &settings.Store{Path: path, Env: func(string) (string, bool) { return "", false }, Secrets: &auth.Secrets{ConfigDir: filepath.Dir(path)}}
		loaded := store.Load()
		domains, _ := loaded.Get("domains")
		stored, _ := loaded.Get("password_hash")
		if got.code != 0 || settings.PyStr(domains) != "['a.test']" || !auth.CheckPassword(good, settings.PyStr(stored)) {
			t.Errorf("%s: %+v, domains %v", name, got, domains)
		}
	}
}

func TestAgentsAndTheLanguageSurviveAReset(t *testing.T) {
	text := "default_language: de\npassword_hash: x\nagents:\n- {id: a1, name: edge, url: 'http://a1:8090', api_key: k}\n"
	env, path := folder(t, &text)
	if got := with(env, strings.NewReader(good), nil, "traefik-manager", "reset-password", "--stdin"); got.code != 0 {
		t.Fatalf("%+v", got)
	}
	agents, _ := os.ReadFile(filepath.Join(filepath.Dir(path), "agents.yml"))
	after, _ := os.ReadFile(path)
	if !strings.Contains(string(agents), "edge") || !strings.Contains(string(after), "\"default_language\": \"de\"") {
		t.Errorf("agents %s\nmanager %s", agents, after)
	}
	os.WriteFile(path, []byte(text), 0o600)
	os.Remove(filepath.Join(filepath.Dir(path), "agents.yml"))
	os.Remove(filepath.Join(filepath.Dir(path), "agents.yml.lock"))
	os.Mkdir(filepath.Join(filepath.Dir(path), "agents.yml.lock"), 0o700)
	got := with(env, strings.NewReader(good), nil, "traefik-manager", "reset-password", "--stdin")
	if now, _ := os.ReadFile(path); got.code != 1 || string(now) != text {
		t.Errorf("%+v %s", got, now)
	}
}

func TestAFailedWriteIsToldAndShowsNoPassword(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	text := "password_hash: x\n"
	env, path := folder(t, &text)
	os.WriteFile(filepath.Join(filepath.Dir(path), "agents.yml"), []byte("{}\n"), 0o600)
	os.Chmod(filepath.Dir(path), 0o500)
	defer os.Chmod(filepath.Dir(path), 0o700)
	if got := with(env, nil, nil, "traefik-manager", "reset-password"); got.code != 1 || got.out != "" || !strings.Contains(got.err, "the password is unchanged") {
		t.Errorf("%+v", got)
	}
}

func TestNamesAndCommands(t *testing.T) {
	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"traefik-manager"}, 99, ""},
		{[]string{"/usr/local/bin/traefik-manager"}, 99, ""},
		{[]string{"traefik-manager", "serve"}, 2, "No such command 'serve'"},
		{[]string{"traefik-manager", "--help"}, 0, ""},
		{[]string{"traefik-manager", "healthcheck", "x"}, 2, "takes no options"},
		{[]string{"flask"}, 2, "Use 'traefik-manager reset-password'"},
		{[]string{"/usr/local/bin/flask", "run"}, 2, "Use 'traefik-manager reset-password'"},
		{[]string{"flask", "healthcheck"}, 2, "Use 'traefik-manager reset-password'"},
		{[]string{"flask", "--help"}, 2, "Use 'traefik-manager reset-password'"},
	} {
		if got := with(nil, nil, nil, c.args...); got.code != c.code || !strings.Contains(got.err, c.err) {
			t.Errorf("%v: %+v", c.args, got)
		}
	}
}

func TestTmFindsTheOptionItLooksFor(t *testing.T) {
	got := with(nil, strings.NewReader(""), nil, "flask", "reset-password", "--help")
	if got.code != 0 || !strings.Contains(got.out, "--stdin") {
		t.Errorf("%+v", got)
	}
}

func TestHealthcheck(t *testing.T) {
	healthLimit = 500 * time.Millisecond
	defer func() { healthLimit = 3 * time.Second }()
	status, wait := 200, time.Duration(0)
	var asked []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.Host+" "+r.URL.String())
		time.Sleep(wait)
		w.Header().Set("Location", "/elsewhere")
		w.WriteHeader(status)
	})
	srv := httptest.NewServer(handler)
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	short, err := os.MkdirTemp("/tmp", "tm-health-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(short)
	sock := filepath.Join(short, "tm.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	unix := &http.Server{Handler: handler}
	go unix.Serve(ln)
	defer unix.Close()
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	for _, bind := range []string{"0.0.0.0:" + port, "127.0.0.1:" + port, ":" + port, "[::]:" + port, "unix:" + sock} {
		for _, c := range []struct{ status, code int }{{200, 0}, {302, 0}, {404, 1}, {500, 1}, {503, 1}} {
			status, asked = c.status, nil
			got := with(map[string]string{"GUNICORN_BIND": bind}, nil, nil, "traefik-manager", "healthcheck")
			if got.code != c.code || got.out != "" || len(asked) != 1 || !strings.HasPrefix(asked[0], "GET localhost") || !strings.HasSuffix(asked[0], " /") {
				t.Errorf("%s %d: %+v, asked %v", bind, c.status, got, asked)
			}
		}
	}
	status = 200
	if got := with(map[string]string{"TM_BIND": "127.0.0.1:" + port, "GUNICORN_BIND": "127.0.0.1:1"}, nil, nil, "traefik-manager", "healthcheck"); got.code != 0 {
		t.Errorf("TM_BIND: %+v", got)
	}
	status, wait = 200, 2*time.Second
	began := time.Now()
	if got := with(map[string]string{"GUNICORN_BIND": "127.0.0.1:" + port}, nil, nil, "traefik-manager", "healthcheck"); got.code != 1 || time.Since(began) > 1500*time.Millisecond {
		t.Errorf("%+v after %v", got, time.Since(began))
	}
	for _, bind := range []string{"127.0.0.1:1", "unix:/nowhere/tm.sock", "http://x"} {
		if got := with(map[string]string{"GUNICORN_BIND": bind}, nil, nil, "traefik-manager", "healthcheck"); got.code != 1 || got.err == "" {
			t.Errorf("%s: %+v", bind, got)
		}
	}
}

func TestAResetThatCannotEncryptKeepsTheFile(t *testing.T) {
	text := "password_hash: x\noidc_client_secret: hand-written\n"
	env, path := folder(t, &text)
	env["OTP_ENCRYPTION_KEY"] = "not-a-key"
	got := with(env, strings.NewReader(good), nil, "traefik-manager", "reset-password", "--stdin")
	copies, _ := filepath.Glob(path + ".before-json*")
	if now, _ := os.ReadFile(path); got.code != 1 || string(now) != text || len(copies) != 0 || strings.Contains(got.out+got.err, "hand-written") {
		t.Errorf("%+v %q %v", got, now, copies)
	}
	env["OTP_ENCRYPTION_KEY"] = testKey
	got = with(env, strings.NewReader(good), nil, "traefik-manager", "reset-password", "--stdin")
	now, _ := os.ReadFile(path)
	kept, err := os.ReadFile(path + ".before-json")
	if got.code != 0 || !json.Valid(now) || err != nil || strings.Contains(string(now)+string(kept), "hand-written") {
		t.Errorf("with a key: %+v %v\n%s\n%s", got, err, now, kept)
	}
}

func TestAResetByRootKeepsTheOwnerOfTheProgram(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	text := "password_hash: x\notp_secret: plain\nagents:\n- {id: a1, name: edge, url: 'http://a1:8090', api_key: k}\n"
	for _, withFile := range []bool{true, false} {
		input := &text
		if !withFile {
			input = nil
		}
		env, path := folder(t, input)
		delete(env, "OTP_ENCRYPTION_KEY")
		os.Chown(filepath.Dir(path), 1000, 1001)
		if withFile {
			os.Chown(path, 1000, 1001)
			os.Chmod(path, 0o400)
		}
		if got := with(env, strings.NewReader(good), nil, "flask", "reset-password", "--stdin"); got.code != 0 {
			t.Fatalf("%+v", got)
		}
		entries, _ := os.ReadDir(filepath.Dir(path))
		if len(entries) < 2 {
			t.Fatalf("%v", entries)
		}
		for _, e := range entries {
			info, _ := e.Info()
			sys := info.Sys().(*syscall.Stat_t)
			if sys.Uid != 1000 || sys.Gid != 1001 {
				t.Errorf("%v: %s belongs to %d:%d", withFile, e.Name(), sys.Uid, sys.Gid)
			}
		}
		want := os.FileMode(0o600)
		if withFile {
			want = 0o400
		}
		if st, _ := os.Stat(path); st.Mode().Perm() != want {
			t.Errorf("mode %o, want %o", st.Mode().Perm(), want)
		}
	}
}
