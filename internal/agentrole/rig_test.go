package agentrole

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentcorpus"
)

const mainKey = "main-key-0123456789abcdef"

var programs struct {
	once sync.Once
	dir  string
	err  error
}

func TestMain(m *testing.M) {
	code := m.Run()
	if programs.dir != "" {
		os.RemoveAll(programs.dir)
	}
	os.Exit(code)
}

func program(t *testing.T, name string) string {
	t.Helper()
	programs.once.Do(func() {
		if programs.dir, programs.err = os.MkdirTemp("", "tm-agentrole-"); programs.err != nil {
			return
		}
		for name, from := range map[string]string{"v1": filepath.Join("..", "..", "contract", "agent-v1"), "v2": filepath.Join("..", "..", "cmd", "tma")} {
			build := exec.Command("go", "build", "-o", filepath.Join(programs.dir, name), ".")
			build.Dir = from
			if out, err := build.CombinedOutput(); err != nil {
				programs.err = fmt.Errorf("%s: %v\n%s", name, err, out)
				return
			}
		}
	})
	if programs.err != nil {
		t.Fatal(programs.err)
	}
	return filepath.Join(programs.dir, name)
}

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return fmt.Sprint(ln.Addr().(*net.TCPAddr).Port)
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

type running struct {
	t    *testing.T
	url  string
	dir  string
	out  *safeBuffer
	cmd  *exec.Cmd
	done chan struct{}
	code int
}

func start(t *testing.T, which, dir string, extra ...string) *running {
	t.Helper()
	for range 5 {
		if r := startOn(t, freePort(t), which, dir, extra...); r != nil {
			return r
		}
	}
	t.Fatalf("%s found no free port", which)
	return nil
}

func startOn(t *testing.T, port, which, dir string, extra ...string) *running {
	t.Helper()
	os.MkdirAll(filepath.Join(dir, "config"), 0o755)
	r := &running{t: t, url: "http://127.0.0.1:" + port, dir: dir, out: &safeBuffer{}, done: make(chan struct{})}
	r.cmd = exec.Command(program(t, which))
	r.cmd.Env = append(append([]string{"TMA_API_KEY=" + mainKey}, extra...), "PATH="+os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=/dev/null", "TMA_PORT="+port,
		"CONFIG_PATH="+filepath.Join(dir, "config"), "BACKUP_DIR="+filepath.Join(dir, "backups"), "TRAEFIK_API_URL=http://127.0.0.1:1")
	r.cmd.Stderr = r.out
	if err := r.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { r.cmd.Wait(); r.code = r.cmd.ProcessState.ExitCode(); close(r.done) }()
	t.Cleanup(func() { r.cmd.Process.Kill(); <-r.done })
	number, _ := strconv.Atoi(port)
	for range 500 {
		if agentcorpus.Listening(r.cmd.Process.Pid, number) {
			return r
		}
		select {
		case <-r.done:
			if strings.Contains(r.out.String(), "address already in use") {
				return nil
			}
			t.Fatalf("%s stopped: %s", which, r.out)
		case <-time.After(20 * time.Millisecond):
		}
	}
	t.Fatalf("%s did not start: %s", which, r.out)
	return nil
}

func (r *running) stop() {
	r.t.Helper()
	r.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-r.done:
	case <-time.After(15 * time.Second):
		r.t.Fatal("the agent did not stop")
	}
}

type answer struct {
	status int
	header http.Header
	body   string
}

func (r *running) ask(method, path, body string, header ...string) answer {
	r.t.Helper()
	req, err := http.NewRequest(method, r.url, strings.NewReader(body))
	if err != nil {
		r.t.Fatal(err)
	}
	u, _ := url.Parse(r.url)
	req.URL = &url.URL{Scheme: "http", Host: u.Host, Opaque: path}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Add(header[i], header[i+1])
	}
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		r.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return answer{resp.StatusCode, resp.Header, string(b)}
}

func (r *running) main(method, path, body string) answer {
	r.t.Helper()
	return r.ask(method, path, body, "X-Api-Key", mainKey)
}

type inside struct {
	*App
	out *safeBuffer
}

func within(t *testing.T, dir string, environ ...string) *inside {
	t.Helper()
	os.MkdirAll(filepath.Join(dir, "config"), 0o755)
	cfg, err := Load(append(append([]string{}, environ...), "TMA_API_KEY="+mainKey, "CONFIG_PATH="+filepath.Join(dir, "config"), "BACKUP_DIR="+filepath.Join(dir, "backups"), "TRAEFIK_API_URL=http://127.0.0.1:1"))
	if err != nil {
		t.Fatal(err)
	}
	out := &safeBuffer{}
	a := New(cfg, log.New(out, "", 0))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		a.tasks.wait(ctx)
		a.cancel()
	})
	return &inside{a, out}
}

func (a *inside) ask(method, path, body, key string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		r.Header.Set("X-Api-Key", key)
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	return w
}
