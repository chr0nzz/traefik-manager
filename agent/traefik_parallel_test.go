package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newSlowTraefikStub(t *testing.T, delay time.Duration, failPath string) (*App, *int32) {
	t.Helper()
	var inFlight, peak int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&inFlight, 1)
		for {
			p := atomic.LoadInt32(&peak)
			if n <= p || atomic.CompareAndSwapInt32(&peak, p, n) {
				break
			}
		}
		time.Sleep(delay)
		atomic.AddInt32(&inFlight, -1)
		if failPath != "" && strings.HasPrefix(r.URL.Path, failPath) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]map[string]any{{"name": strings.Trim(r.URL.Path, "/") + "@file"}})
	}))
	t.Cleanup(srv.Close)
	return &App{cfg: &Config{TraefikAPIURL: srv.URL}, httpClient: srv.Client()}, &peak
}

func TestRoutersAndServicesFetchProtocolsConcurrently(t *testing.T) {
	delay := 300 * time.Millisecond
	for _, tc := range []struct {
		path    string
		handler func(*App) http.HandlerFunc
	}{
		{"/api/traefik/routers", func(a *App) http.HandlerFunc { return a.routersHandler }},
		{"/api/traefik/services", func(a *App) http.HandlerFunc { return a.servicesHandler }},
	} {
		app, peak := newSlowTraefikStub(t, delay, "")
		rec := httptest.NewRecorder()
		start := time.Now()
		tc.handler(app)(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		took := time.Since(start)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", tc.path, rec.Code, rec.Body.String())
		}
		if took >= 2*delay {
			t.Fatalf("%s took %v, want close to one delay of %v", tc.path, took, delay)
		}
		if *peak < 3 {
			t.Fatalf("%s: peak concurrent Traefik calls %d, want 3", tc.path, *peak)
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: bad body: %v", tc.path, err)
		}
		for _, proto := range []string{"http", "tcp", "udp"} {
			want := `[{"name":"api/` + proto + strings.TrimPrefix(tc.path, "/api/traefik") + `@file"}]`
			if string(body[proto]) != want {
				t.Fatalf("%s %s = %s, want %s", tc.path, proto, body[proto], want)
			}
		}
	}
}

func TestRoutersHandlerKeepsErrorsWhenFetchingConcurrently(t *testing.T) {
	app, _ := newSlowTraefikStub(t, 10*time.Millisecond, "/api/http/")
	rec := httptest.NewRecorder()
	app.routersHandler(rec, httptest.NewRequest(http.MethodGet, "/api/traefik/routers", nil))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "traefik_unavailable_at") {
		t.Fatalf("http failure: status %d body %s", rec.Code, rec.Body.String())
	}

	app, _ = newSlowTraefikStub(t, 10*time.Millisecond, "/api/tcp/")
	rec = httptest.NewRecorder()
	app.routersHandler(rec, httptest.NewRequest(http.MethodGet, "/api/traefik/routers", nil))
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("tcp failure: status %d body %s", rec.Code, rec.Body.String())
	}
	if body["complete"] != false || !strings.Contains(body["tcp_error"].(string), "status 500") || body["udp_error"] != nil {
		t.Fatalf("tcp failure not reported: %s", rec.Body.String())
	}
	if tcp, _ := json.Marshal(body["tcp"]); string(tcp) != "[]" {
		t.Fatalf("tcp rows on failure = %s, want []", tcp)
	}

	app, _ = newSlowTraefikStub(t, 10*time.Millisecond, "/api/udp/")
	rec = httptest.NewRecorder()
	app.servicesHandler(rec, httptest.NewRequest(http.MethodGet, "/api/traefik/services", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"udp":[]`) {
		t.Fatalf("udp services failure: status %d body %s", rec.Code, rec.Body.String())
	}
}
