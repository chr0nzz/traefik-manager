package launcher

import (
	"bytes"
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
)

func labelDocker(t *testing.T, list string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /version":
			io.WriteString(w, `{"ApiVersion":"1.44"}`)
		case "GET /v1.44/containers/json":
			io.WriteString(w, list)
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("DOCKER_HOST", "tcp://"+srv.Listener.Addr().String())
	for _, k := range []string{"RESTART_METHOD", "STATIC_CONFIG_PATH", "TRAEFIK_CONTAINER"} {
		t.Setenv(k, "")
	}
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

func readLabels() {
	applyLabels(context.Background(), &traefikctl.Control{Lookup: os.LookupEnv}, log.New(&lockedBuffer{}, "", 0))
}

func TestLabelsReachEveryPage(t *testing.T) {
	static := filepath.Join(t.TempDir(), "traefik.yml")
	os.WriteFile(static, []byte("entryPoints:\n  web:\n    http:\n      middlewares: [from-label@file]\n"), 0o600)
	labelDocker(t, `[{"Names":["/edge"],"Labels":{"traefik-manager.role":"traefik","traefik-manager.restart-method":"socket","traefik-manager.static-config":"`+static+`"}}]`)
	readLabels()
	g, _, cookie := fallbackGate(t, "setup_complete: true\npassword_hash: x\nauth_enabled: true\n")
	dynamic := os.Getenv("CONFIG_PATHS")
	os.WriteFile(dynamic, []byte("http:\n  routers:\n    a: {rule: Host(`a`), service: a, entryPoints: [web]}\n"), 0o600)
	for path, want := range map[string]string{
		"/api/static/available": `{"available":true}`,
		"/api/static/status":    `"path":"` + static + `"`,
		"/api/traefik/runtime":  `"container":"edge"`,
		"/api/routes":           "from-label",
	} {
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(&http.Cookie{Name: "session", Value: cookie})
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s, want %s", path, w.Code, w.Body.String(), want)
		}
	}
	for name, want := range map[string]string{"RESTART_METHOD": "socket", "STATIC_CONFIG_PATH": static, "TRAEFIK_CONTAINER": "edge"} {
		if got := os.Getenv(name); got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
}

func TestADockerHostNobodyCanUseIsNamedAndAnswered(t *testing.T) {
	labelDocker(t, `[]`)
	t.Setenv("DOCKER_HOST", "ssh://user:hunter2@docker")
	os.Unsetenv("RESTART_METHOD")
	logs := &lineLog{}
	applyLabels(context.Background(), &traefikctl.Control{Lookup: os.LookupEnv}, log.New(logs, "", 0))
	if strings.Count(logs.String(), "DOCKER_HOST cannot be used") != 1 || strings.Contains(logs.String(), "hunter2") {
		t.Fatalf("%s", logs)
	}
	g, _, cookie := fallbackGate(t, "setup_complete: true\npassword_hash: x\nauth_enabled: true\n")
	for _, path := range []string{"/api/static/available", "/api/static/status", "/api/traefik/runtime", "/api/routes"} {
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(&http.Cookie{Name: "session", Value: cookie})
		w := httptest.NewRecorder()
		if g.ServeHTTP(w, r); w.Code != 200 {
			t.Errorf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
}
