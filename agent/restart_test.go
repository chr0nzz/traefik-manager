package main

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func restrictedProxy(t *testing.T, restart int, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/containers/traefik/restart") {
			hits.Add(1)
			w.WriteHeader(restart)
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func statusOf(t *testing.T, a *App) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	a.staticStatusHandler(rec, httptest.NewRequest(http.MethodGet, "/api/static/status", nil))
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func TestRestartWorksWhenInspectIsRefused(t *testing.T) {
	var hits atomic.Int32
	srv := restrictedProxy(t, http.StatusNoContent, &hits)
	a := &App{cfg: &Config{RestartMethod: "proxy", DockerHost: srv.URL, TraefikContainer: "traefik"}}
	rec := httptest.NewRecorder()
	a.staticRestartHandler(rec, httptest.NewRequest(http.MethodPost, "/api/static/restart", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	waitFor(t, func() bool { return hits.Load() == 1 })
	if got := statusOf(t, a)["restart_error"]; got != "" {
		t.Fatalf("unexpected restart error %v", got)
	}
}

func TestFailedRestartShowsInStatusUntilTheNextOne(t *testing.T) {
	for code, want := range map[int]string{http.StatusForbidden: "ALLOW_RESTARTS", http.StatusNotFound: "not found"} {
		var hits atomic.Int32
		srv := restrictedProxy(t, code, &hits)
		a := &App{cfg: &Config{RestartMethod: "proxy", DockerHost: srv.URL, TraefikContainer: "traefik"}}
		rec := httptest.NewRecorder()
		a.staticRestartHandler(rec, httptest.NewRequest(http.MethodPost, "/api/static/restart", nil))
		waitFor(t, func() bool { return a.restart.lastError() != "" })
		got, _ := statusOf(t, a)["restart_error"].(string)
		if !strings.Contains(got, want) {
			t.Fatalf("status %d: want %q in %q", code, want, got)
		}
		a.staticRestartHandler(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/static/restart", nil))
		if a.restart.lastError() != "" {
			t.Fatal("a new restart must clear the previous error")
		}
		waitFor(t, func() bool { return hits.Load() == 2 && a.restart.lastError() != "" })
	}
}

func TestProxyTooOpenOnlyWhenListingIsAllowed(t *testing.T) {
	var lists atomic.Int32
	open := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/containers/json" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		lists.Add(1)
		w.Write([]byte("[]"))
	}))
	defer open.Close()
	var hits atomic.Int32
	closed := restrictedProxy(t, http.StatusNoContent, &hits)

	cases := []struct {
		cfg  Config
		want bool
	}{
		{Config{RestartMethod: "proxy", DockerHost: open.URL}, true},
		{Config{RestartMethod: "proxy", DockerHost: closed.URL}, false},
		{Config{RestartMethod: "proxy"}, false},
		{Config{RestartMethod: "poison-pill", DockerHost: open.URL}, false},
		{Config{RestartMethod: "socket", DockerHost: open.URL}, false},
	}
	for _, c := range cases {
		cfg := c.cfg
		a := &App{cfg: &cfg}
		for i := 0; i < 2; i++ {
			if got := statusOf(t, a)["proxy_too_open"]; got != c.want {
				t.Fatalf("%+v: want %v, got %v", c.cfg, c.want, got)
			}
		}
	}
	if lists.Load() != 1 {
		t.Fatalf("the check is cached, want 1 request, got %d", lists.Load())
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestStartupWarningFollowsWhatTheProxyAllows(t *testing.T) {
	open := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("[]")) }))
	defer open.Close()
	var hits atomic.Int32
	closed := restrictedProxy(t, http.StatusNoContent, &hits)
	for host, want := range map[string]bool{open.URL: true, closed.URL: false} {
		var out bytes.Buffer
		log.SetOutput(&out)
		(&App{cfg: &Config{RestartMethod: "proxy", DockerHost: host}}).warnIfProxyTooOpen()
		log.SetOutput(os.Stderr)
		if got := strings.Contains(out.String(), "allows more than restarting Traefik"); got != want {
			t.Fatalf("%s: want %v, got %q", host, want, out.String())
		}
	}
}
