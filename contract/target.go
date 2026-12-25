package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"
)

const (
	contractPassword = "contract-pass-1"
	contractAPIKey   = "tm_contract_key_0123456789abcdef"
	contractSecret   = "contract-secret-key-0123456789abcdef0123456789abcdef"
)

type Env struct {
	Dir     string
	Port    int
	Base    string
	stub    *Stub
	cmd     *exec.Cmd
	logFile *os.File
	session *http.Client
	anon    *http.Client
	guest   *http.Client
	csrf    string
	caught  map[string]string
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

func copyTemplated(src, dst string, vars map[string]string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		out := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(out, 0o700)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for k, v := range vars {
			data = bytes.ReplaceAll(data, []byte("{{"+k+"}}"), []byte(v))
		}
		return os.WriteFile(out, data, 0o600)
	})
}

func expandVars(v any, vars map[string]string) any {
	switch t := v.(type) {
	case string:
		for k, x := range vars {
			t = strings.ReplaceAll(t, "{{"+k+"}}", x)
		}
		return t
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = expandVars(x, vars)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = expandVars(x, vars)
		}
		return out
	}
	return v
}

func mergeSettings(path string, extra map[string]any) error {
	if len(extra) == 0 {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	for k, v := range extra {
		if v == nil {
			delete(doc, k)
			continue
		}
		doc[k] = v
	}
	out, err := yaml.Marshal(doc)
	if err != nil {
		return err
	}
	return os.WriteFile(path, out, 0o600)
}

func startEnv(o *Options, cf *CaseFile, stub *Stub) (*Env, error) {
	dir, err := os.MkdirTemp("", "tm-contract-")
	if err != nil {
		return nil, err
	}
	e := &Env{Dir: dir, stub: stub}
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	e.Port = port
	e.Base = fmt.Sprintf("http://127.0.0.1:%d", port)
	vars := map[string]string{
		"CONFIG":  filepath.Join(dir, "config"),
		"LOGS":    filepath.Join(dir, "logs"),
		"TRAEFIK": stub.URL(),
		"STUB":    stub.URL(),
	}
	if err := copyTemplated(filepath.Join(o.Fixture, "config"), vars["CONFIG"], vars); err != nil {
		return nil, err
	}
	if err := copyTemplated(filepath.Join(o.Fixture, "logs"), vars["LOGS"], vars); err != nil {
		return nil, err
	}
	settings, _ := expandVars(cf.Settings, vars).(map[string]any)
	if err := mergeSettings(filepath.Join(vars["CONFIG"], "manager.yml"), settings); err != nil {
		return nil, err
	}
	home := filepath.Join(dir, "home")
	os.MkdirAll(home, 0o700)
	gitcfg := filepath.Join(dir, "gitconfig")
	os.WriteFile(gitcfg, []byte("[user]\n\tname = TM Contract\n\temail = contract@localhost\n[init]\n\tdefaultBranch = main\n"), 0o600)
	env := map[string]string{
		"PATH":                os.Getenv("PATH"),
		"HOME":                home,
		"LANG":                "C.UTF-8",
		"TZ":                  "UTC",
		"TM_PORT":             strconv.Itoa(port),
		"TM_REPO":             o.Repo,
		"SETTINGS_PATH":       filepath.Join(vars["CONFIG"], "manager.yml"),
		"CONFIG_PATHS":        filepath.Join(vars["CONFIG"], "dynamic.yml"),
		"STATIC_CONFIG_PATH":  filepath.Join(vars["CONFIG"], "traefik.yml"),
		"BACKUP_DIR":          filepath.Join(dir, "backups"),
		"TRAEFIK_API_URL":     stub.URL(),
		"SECRET_KEY":          contractSecret,
		"COOKIE_SECURE":       "false",
		"TRUSTED_PROXIES":     "127.0.0.1/32",
		"DOCKER_HOST":         "tcp://127.0.0.1:1",
		"RESTART_METHOD":      "proxy",
		"HTTP_PROXY":          stub.URL(),
		"HTTPS_PROXY":         stub.URL(),
		"http_proxy":          stub.URL(),
		"https_proxy":         stub.URL(),
		"NO_PROXY":            "127.0.0.1,localhost",
		"no_proxy":            "127.0.0.1,localhost",
		"REQUESTS_CA_BUNDLE":  stub.CAFile,
		"SSL_CERT_FILE":       stub.CAFile,
		"GIT_CONFIG_GLOBAL":   gitcfg,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_TERMINAL_PROMPT": "0",
	}
	for _, k := range []string{"GOCACHE", "GOMODCACHE", "GOPATH", "GOFLAGS", "GOTOOLCHAIN", "TM_GO_BIN"} {
		if v := os.Getenv(k); v != "" {
			env[k] = v
		}
	}
	if env["GOCACHE"] == "" {
		if d, err := os.UserCacheDir(); err == nil {
			env["GOCACHE"] = filepath.Join(d, "go-build")
		}
	}
	for k, v := range cf.Env {
		for vk, vv := range vars {
			v = strings.ReplaceAll(v, "{{"+vk+"}}", vv)
		}
		env[k] = v
	}
	if o.Venv != "" {
		env["PATH"] = o.Venv + string(os.PathListSeparator) + env["PATH"]
	}
	logPath := filepath.Join(dir, "target.log")
	lf, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}
	e.logFile = lf
	cmd := exec.Command(o.Start)
	cmd.Dir = o.Repo
	cmd.Stdout, cmd.Stderr = lf, lf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	e.cmd = cmd
	if err := e.waitReady(30 * time.Second); err != nil {
		e.Close(true)
		return nil, fmt.Errorf("%w (log: %s)", err, tail(logPath, 20))
	}
	jar, _ := cookiejar.New(nil)
	e.session = &http.Client{Jar: jar, Timeout: 60 * time.Second, CheckRedirect: noRedirect}
	e.anon = &http.Client{Timeout: 60 * time.Second, CheckRedirect: noRedirect}
	guestJar, _ := cookiejar.New(nil)
	e.guest = &http.Client{Jar: guestJar, Timeout: 60 * time.Second, CheckRedirect: noRedirect}
	if cf.Login != nil && !*cf.Login {
		return e, nil
	}
	if err := e.login(); err != nil {
		e.Close(true)
		return nil, err
	}
	return e, nil
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func tail(path string, n int) string {
	data, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func (e *Env) waitReady(limit time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	c := &http.Client{Timeout: 2 * time.Second}
	for {
		resp, err := c.Get(e.Base + "/api/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode != http.StatusServiceUnavailable {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return errors.New("target did not answer /api/health")
		case <-time.After(150 * time.Millisecond):
		}
	}
}

var csrfInput = regexp.MustCompile(`name="csrf_token"\s+value="([^"]+)"`)
var csrfMeta = regexp.MustCompile(`<meta name="csrf-token" content="([^"]+)"`)

func findCSRF(body string) string {
	if m := csrfMeta.FindStringSubmatch(body); m != nil {
		return m[1]
	}
	if m := csrfInput.FindStringSubmatch(body); m != nil {
		return m[1]
	}
	return ""
}

func (e *Env) login() error {
	resp, err := e.session.Get(e.Base + "/login")
	if err != nil {
		return err
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	token := findCSRF(string(body))
	if token == "" {
		return errors.New("login page has no csrf_token")
	}
	form := url.Values{"password": {contractPassword}, "csrf_token": {token}}
	resp, err = e.session.PostForm(e.Base+"/login", form)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusSeeOther {
		return fmt.Errorf("login returned %d", resp.StatusCode)
	}
	resp, err = e.session.Get(e.Base + "/")
	if err != nil {
		return err
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	e.csrf = findCSRF(string(body))
	if e.csrf == "" {
		return fmt.Errorf("no csrf token after login (GET / returned %d)", resp.StatusCode)
	}
	return nil
}

func (e *Env) Close(keep bool) {
	if e.cmd != nil && e.cmd.Process != nil {
		syscall.Kill(-e.cmd.Process.Pid, syscall.SIGTERM)
		done := make(chan struct{})
		go func() { e.cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			syscall.Kill(-e.cmd.Process.Pid, syscall.SIGKILL)
			<-done
		}
	}
	if e.logFile != nil {
		e.logFile.Close()
	}
	if !keep {
		os.RemoveAll(e.Dir)
	}
}
