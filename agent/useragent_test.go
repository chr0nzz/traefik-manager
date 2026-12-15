package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

type uaRecorder struct {
	mu   sync.Mutex
	seen map[string]string
}

func newUARecorder(t *testing.T) (*httptest.Server, *uaRecorder) {
	rec := &uaRecorder{seen: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.mu.Lock()
		rec.seen[r.URL.Path] = r.Header.Get("User-Agent")
		rec.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

func (r *uaRecorder) get(path string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.seen[path]
}

func TestAgentUserAgentValue(t *testing.T) {
	if userAgent != "traefik-manager-agent/"+Version {
		t.Fatalf("userAgent = %q", userAgent)
	}
}

func TestTraefikCallsSendAgentUserAgent(t *testing.T) {
	srv, rec := newUARecorder(t)
	a := &App{cfg: &Config{TraefikAPIURL: srv.URL}, httpClient: srv.Client()}
	if !a.traefikUp(context.Background()) {
		t.Fatal("traefikUp returned false")
	}
	if _, _, err := a.traefikFetchPage(context.Background(), srv.URL+"/api/http/routers"); err != nil {
		t.Fatalf("traefikFetchPage: %v", err)
	}
	for _, p := range []string{"/api/overview", "/api/http/routers"} {
		if got := rec.get(p); got != userAgent {
			t.Fatalf("%s sent User-Agent %q, want %q", p, got, userAgent)
		}
	}
}

func TestCrowdSecCallsSendAgentUserAgent(t *testing.T) {
	srv, rec := newUARecorder(t)
	a := &App{cfg: &Config{CrowdSecAPIKey: "k"}, csClient: srv.Client()}
	resp, err := a.csSend(context.Background(), http.MethodGet, srv.URL+"/v1/decisions", nil, false)
	if err != nil {
		t.Fatalf("csSend: %v", err)
	}
	resp.Body.Close()
	if got := rec.get("/v1/decisions"); got != userAgent {
		t.Fatalf("CrowdSec sent User-Agent %q, want %q", got, userAgent)
	}
}

func TestNoBareOutboundRequests(t *testing.T) {
	bare := regexp.MustCompile(`http\.NewRequest(WithContext)?\(|http\.(Get|Post|Head|PostForm)\(`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "useragent.go" {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			if bare.MatchString(line) {
				t.Errorf("%s:%d builds a request without newOutboundRequest: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}
