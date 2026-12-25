package launcher

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/startup"
)

const serveEnv = "TM_TEST_SERVE"

func serveForTests() int {
	logger := NewLevelLogger(os.Stderr, os.Getenv("LOG_LEVEL"))
	c, err := Load(os.Getenv)
	if err != nil {
		ErrorLogger(logger).Printf("%v", err)
		return 2
	}
	return Run(c, logger)
}

type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestTheProgramRunsWithoutAnyOtherProgram(t *testing.T) {
	for _, state := range []struct{ name, settings string }{{"first start", ""}, {"used", "setup_complete: true\npassword_hash: x\n"}, {"broken", "a: [\n"}} {
		t.Run(state.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("SETTINGS_PATH", filepath.Join(dir, "manager.yml"))
			t.Setenv("CONFIG_PATHS", filepath.Join(dir, "dynamic.yml"))
			t.Setenv("BACKUP_DIR", filepath.Join(dir, "backups"))
			t.Setenv("PATH", "/nonexistent")
			t.Setenv("WEB_CONCURRENCY", "2")
			t.Setenv("GUNICORN_THREADS", "8")
			if state.settings != "" {
				os.WriteFile(filepath.Join(dir, "manager.yml"), []byte(state.settings), 0o600)
			}
			root, _ := filepath.Abs(filepath.Join("..", ".."))
			here, _ := os.Getwd()
			t.Chdir(here)
			before, _ := filepath.Glob(filepath.Join(os.TempDir(), "tm-*"))
			c := &Config{Role: RoleHost, Network: "tcp", Address: freeAddr(t), AppDir: root, GracefulAfter: 5 * time.Second}
			var logs safeBuffer
			code := make(chan int, 1)
			go func() { code <- Run(c, log.New(&logs, "", 0)) }()
			ask := func(path string) int {
				resp, err := http.DefaultTransport.RoundTrip(must(http.NewRequest("GET", "http://"+c.Address+path, nil)))
				if err != nil {
					return 0
				}
				resp.Body.Close()
				return resp.StatusCode
			}
			first := 0
			for end := time.Now().Add(10 * time.Second); first == 0 && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
				first = ask("/api/health")
			}
			if first != 200 {
				t.Errorf("the first answer of /api/health is %d\n%s", first, logs.String())
			}
			if got := ask("/"); got != 302 && got != 200 {
				t.Errorf("/ answers %d", got)
			}
			if got := ask("/nowhere"); got != 404 {
				t.Errorf("/nowhere answers %d", got)
			}
			for end := time.Now().Add(5 * time.Second); !strings.Contains(logs.String(), startup.UpAndReady) && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			}
			ran := state.name == "broken"
			for end := time.Now().Add(10 * time.Second); !ran && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
				raw, _ := os.ReadFile(filepath.Join(dir, "monitor.json"))
				ran = bytes.Contains(raw, []byte("storage"))
			}
			if !ran {
				t.Error("no background check ran")
			}
			syscall.Kill(os.Getpid(), syscall.SIGHUP)
			for end := time.Now().Add(5 * time.Second); !strings.Contains(logs.String(), "nothing to reload") && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			}
			if ask("/api/health") != 200 {
				t.Error("SIGHUP stopped the program")
			}
			syscall.Kill(os.Getpid(), syscall.SIGTERM)
			select {
			case got := <-code:
				if got != 0 {
					t.Errorf("exit code %d", got)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("did not stop")
			}
			if text := logs.String(); strings.Count(text, startup.UpAndReady) != 1 || strings.Count(text, "without effect since version 2: GUNICORN_THREADS, WEB_CONCURRENCY\n") != 1 || strings.Contains(strings.ReplaceAll(text, dir, ""), "ython") {
				t.Errorf("log\n%s", text)
			}
			if ask("/api/health") != 0 {
				t.Error("still listening")
			}
			if after, _ := filepath.Glob(filepath.Join(os.TempDir(), "tm-*")); len(after) != len(before) {
				t.Errorf("left folders behind: %v, before %v", after, before)
			}
		})
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestAnAddressInUseStopsTheProgram(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SETTINGS_PATH", filepath.Join(dir, "manager.yml"))
	here, _ := os.Getwd()
	t.Chdir(here)
	taken, err := listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	c := &Config{Role: RoleHost, Network: "tcp", Address: taken.Addr().String(), AppDir: dir, GracefulAfter: time.Second}
	var logs safeBuffer
	if code := Run(c, log.New(&logs, "", 0)); code != 1 || strings.Contains(logs.String(), startup.UpAndReady) {
		t.Errorf("exit code %d\n%s", code, logs.String())
	}
}

func TestStraysAreReaped(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { reapStrays(ctx); close(done) }()
	stray := exec.Command("sh", "-c", "exit 0")
	if err := stray.Start(); err != nil {
		t.Fatal(err)
	}
	gone := false
	for end := time.Now().Add(5 * time.Second); !gone && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		gone = syscall.Kill(stray.Process.Pid, 0) == syscall.ESRCH
	}
	cancel()
	<-done
	if !gone {
		t.Error("a stray child stays a zombie")
	}
}
