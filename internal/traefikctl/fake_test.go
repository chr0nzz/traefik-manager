package traefikctl

import (
	"bytes"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeDocker struct {
	mu      sync.Mutex
	seen    []string
	answers map[string]func(w http.ResponseWriter, r *http.Request)
}

func (f *fakeDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.seen = append(f.seen, r.Method+" "+r.RequestURI)
	h := f.answers[r.Method+" "+r.URL.EscapedPath()]
	f.mu.Unlock()
	if h == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	h(w, r)
}

func (f *fakeDocker) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.seen...)
}

func say(code int, body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(code)
		if code != http.StatusNoContent {
			io.WriteString(w, body)
		}
	}
}

const (
	versionURL = "GET /version"
	restartURL = "POST /v1.44/containers/traefik/restart"
	listURL    = "GET /v1.44/containers/json"
	inspectURL = "GET /v1.44/containers/traefik/json"
)

func newFake(extra map[string]func(http.ResponseWriter, *http.Request)) *fakeDocker {
	f := &fakeDocker{answers: map[string]func(http.ResponseWriter, *http.Request){versionURL: say(200, `{"ApiVersion":"1.44","Version":"25"}`)}}
	for k, v := range extra {
		f.answers[k] = v
	}
	return f
}

func overTCP(t *testing.T, f *fakeDocker) string {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return "tcp://" + srv.Listener.Addr().String()
}

func overSocket(t *testing.T, f *fakeDocker) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "tmd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, "d.sock"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(f)
	srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	return "unix://" + filepath.Join(dir, "d.sock")
}

func control(env map[string]string) *Control {
	return &Control{AppDir: "/nonexistent", Lookup: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}
}

type logged struct {
	bytes.Buffer
	mu sync.Mutex
}

func (l *logged) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.Buffer.Write(p)
}

func (l *logged) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.Buffer.String()
}

func (l *logged) at(level string) *log.Logger { return log.New(l, level+" ", 0) }

func short(t *testing.T, d *time.Duration, v time.Duration) {
	t.Helper()
	old := *d
	*d = v
	t.Cleanup(func() { *d = old })
}

func joined(l []string) string { return strings.Join(l, "\n") }
