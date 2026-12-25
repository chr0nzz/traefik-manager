package launcher

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/backupsapi"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Role != RoleHost || c.Network != "tcp" || c.Address != "0.0.0.0:5000" || c.AppDir != "/app" || c.GracefulAfter != 30*time.Second || c.TestMonitor != "" {
		t.Fatalf("defaults %+v", c)
	}
}

func TestLoadRefusesBadValues(t *testing.T) {
	for _, m := range []map[string]string{
		{"TM_ROLE": "worker"},
		{"GUNICORN_BIND": "http://0.0.0.0:5000"},
		{"GUNICORN_BIND": "0.0.0.0:99999"},
		{"GUNICORN_BIND": "unix:relative.sock"},
		{"GUNICORN_BIND": "[::1:5000"},
		{"TM_APP_DIR": "app"},
	} {
		if _, err := Load(env(m)); err == nil {
			t.Errorf("%v accepted", m)
		}
	}
}

func TestTheNewNameOfTheAddressWins(t *testing.T) {
	for _, c := range []struct{ own, old, want string }{
		{"", "", "0.0.0.0:5000"},
		{"", "127.0.0.1:5955", "127.0.0.1:5955"},
		{"127.0.0.1:6000", "", "127.0.0.1:6000"},
		{"127.0.0.1:6000", "127.0.0.1:5955", "127.0.0.1:6000"},
		{"127.0.0.1:6000", "http://x", "127.0.0.1:6000"},
		{"  ", "127.0.0.1:5955", "127.0.0.1:5955"},
		{"127.0.0.1", "", "127.0.0.1:5000"},
	} {
		if _, address, err := Bind(env(map[string]string{"TM_BIND": c.own, "GUNICORN_BIND": c.old})); err != nil || address != c.want {
			t.Errorf("%+v: %s, %v", c, address, err)
		}
	}
	for _, name := range []string{"TM_BIND", "GUNICORN_BIND"} {
		if _, _, err := Bind(env(map[string]string{name: "http://x"})); err == nil || !strings.HasPrefix(err.Error(), name+" ") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestParseBind(t *testing.T) {
	for raw, want := range map[string]string{
		"":                    "tcp 0.0.0.0:5000",
		"127.0.0.1:5001":      "tcp 127.0.0.1:5001",
		"[::]:5000":           "tcp [::]:5000",
		"0.0.0.0":             "tcp 0.0.0.0:8000",
		"unix:/run/tm/a.sock": "unix /run/tm/a.sock",
	} {
		n, a, err := ParseBind(oldBindName, raw)
		if err != nil || n+" "+a != want {
			t.Errorf("ParseBind(%q) = %s %s %v, want %s", raw, n, a, err, want)
		}
	}
}

func TestLoadRoleAndGraceful(t *testing.T) {
	c, err := Load(env(map[string]string{"TM_ROLE": "Agent", "GUNICORN_GRACEFUL_TIMEOUT": "1000"}))
	if err != nil || c.Role != RoleAgent || c.GracefulAfter != 300*time.Second {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestMain(m *testing.M) {
	if os.Getenv(serveEnv) == "1" {
		os.Exit(serveForTests())
	}
	os.Setenv("DOCKER_HOST", "tcp://127.0.0.1:1")
	os.Exit(m.Run())
}

func freeAddr(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func TestAStopWaitsForTheGitPush(t *testing.T) {
	t.Setenv("SETTINGS_PATH", filepath.Join(t.TempDir(), "manager.yml"))
	addr := freeAddr(t)
	c := &Config{Role: RoleHost, Network: "tcp", Address: addr, AppDir: t.TempDir(), GracefulAfter: 5 * time.Second}
	var pushed atomic.Bool
	defer func(old func(*backupsapi.API, context.Context) bool) { waitForPushes = old }(waitForPushes)
	waitForPushes = func(_ *backupsapi.API, ctx context.Context) bool {
		select {
		case <-time.After(500 * time.Millisecond):
			pushed.Store(true)
		case <-ctx.Done():
		}
		return pushed.Load()
	}
	code := make(chan int, 1)
	here, _ := os.Getwd()
	t.Chdir(here)
	go func() { code <- Run(c, log.New(io.Discard, "", 0)) }()
	ready := false
	for end := time.Now().Add(10 * time.Second); !ready && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if resp, err := http.Get("http://" + addr + "/api/health"); err == nil {
			resp.Body.Close()
			ready = resp.StatusCode == 200
		}
	}
	if !ready {
		t.Fatal("does not start")
	}
	syscall.Kill(os.Getpid(), syscall.SIGTERM)
	select {
	case c := <-code:
		if c != 0 || !pushed.Load() {
			t.Fatalf("exit code %d, git push finished %v", c, pushed.Load())
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Run did not stop on SIGTERM")
	}
	if _, err := http.Get("http://" + addr + "/"); err == nil {
		t.Fatal("still listening after shutdown")
	}
}

func TestVariablesOfV1WithoutEffectAreNamedOnce(t *testing.T) {
	got := WithoutEffect([]string{"WEB_CONCURRENCY=4", "GUNICORN_BIND=:5000", "GUNICORN_GRACEFUL_TIMEOUT=30", "GUNICORN_THREADS=secret-value", "GUNICORN_KEEPALIVE= ",
		"GUNICORN_CMD_ARGS=--bind :1", "PATH=/bin", "MY_GUNICORN_X=1", "GUNICORN_THREADS=8"})
	if want := []string{"GUNICORN_CMD_ARGS", "GUNICORN_THREADS", "WEB_CONCURRENCY"}; !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
	if got := WithoutEffect([]string{"GUNICORN_BIND=:5000", "GUNICORN_GRACEFUL_TIMEOUT=30"}); len(got) != 0 {
		t.Errorf("%v do work", got)
	}
}

func TestRunRefusesTheAgentRoleForNow(t *testing.T) {
	if code := Run(&Config{Role: RoleAgent}, log.New(io.Discard, "", 0)); code != 2 {
		t.Fatalf("exit code %d", code)
	}
}

func TestLogLinesMatchTheV1Format(t *testing.T) {
	var b strings.Builder
	l := log.New(pyStyle{out: &b, now: func() time.Time { return time.Date(2026, 12, 19, 16, 8, 33, 45_000_000, time.UTC) }}, "", 0)
	l.Printf("Listening")
	if b.String() != "2026-12-19 16:08:33,045 [INFO] [traefik-manager] Listening\n" {
		t.Fatalf("%q", b.String())
	}
}

func TestOneMessageIsOneLogLine(t *testing.T) {
	for given, want := range map[string]string{
		"plain":                                 "plain",
		"line\n2026-12-24 [INFO] second":        `line\n2026-12-24 [INFO] second`,
		"cr\rx tab\tx":                          `cr\rx tab\tx`,
		"esc\x1b[31m del\x7f nul\x00":           `esc\x1b[31m del\x7f nul\x00`,
		"nel\u0085 csi\u009b":                   `nel\x85 csi\x9b`,
		"separators\u2028\u2029":                `separators\u2028\u2029`,
		"bytes\x9b\xff":                         `bytes\x9b\xff`,
		"\u00fc \u65e5\u672c \U0001f7e2 \ufffd": "\u00fc \u65e5\u672c \U0001f7e2 \ufffd",
		"two at the end\n\n":                    `two at the end\n`,
		`C:\new`:                                `C:\new`,
	} {
		for _, level := range []string{"INFO", "WARNING", "ERROR"} {
			var b strings.Builder
			levelLogger(NewLogger(&b), level).Printf("%s", given)
			_, text, _ := strings.Cut(b.String(), "[traefik-manager] ")
			if text != want+"\n" || !strings.Contains(b.String(), "["+level+"]") {
				t.Errorf("%q: %q, want %q", given, b.String(), want)
			}
		}
	}
}
