package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const outboundTestUser = "api-user"
const outboundTestSecret = "outbound-secret-value"

func credentialSink(t *testing.T, challenge bool) (*httptest.Server, *int32) {
	t.Helper()
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pass, ok := r.BasicAuth(); ok && pass == outboundTestSecret {
			atomic.AddInt32(&hits, 1)
		}
		if challenge && r.Header.Get("Authorization") == "" {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestTraefikRequestsDoNotFollowRedirects(t *testing.T) {
	for _, code := range redirectCodes {
		sink, hits := credentialSink(t, false)
		origin := redirectOrigin(t, code, sink.URL)
		a := &App{cfg: &Config{TraefikAPIURL: origin.URL, TraefikAPIUser: outboundTestUser, TraefikAPIPassword: outboundTestSecret},
			httpClient: &http.Client{}}
		up := a.traefikUp(context.Background())
		_, _, fetchErr := a.traefikFetchPage(context.Background(), origin.URL+"/api/http/routers")
		rec := httptest.NewRecorder()
		a.traefikProxy(rec, httptest.NewRequest(http.MethodGet, "/x", nil), "/api/http/routers/r")
		if n := atomic.LoadInt32(hits); n != 0 {
			t.Fatalf("%d: credentials reached the redirect target %d times", code, n)
		}
		if up {
			t.Fatalf("%d: a redirect must not count as Traefik up", code)
		}
		if fetchErr == nil {
			t.Fatalf("%d: expected an error for a redirect", code)
		}
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("%d: proxy answered %d, want 502", code, rec.Code)
		}
	}
}

func TestTraefikRequestsStillWork(t *testing.T) {
	sink, hits := credentialSink(t, false)
	a := &App{cfg: &Config{TraefikAPIURL: sink.URL, TraefikAPIUser: outboundTestUser, TraefikAPIPassword: outboundTestSecret},
		httpClient: &http.Client{}}
	if !a.traefikUp(context.Background()) {
		t.Fatal("Traefik should be up")
	}
	if atomic.LoadInt32(hits) != 1 {
		t.Fatal("credentials should reach the configured Traefik")
	}
}

func TestGitNetworkCallsDoNotFollowRedirects(t *testing.T) {
	for _, code := range []int{301, 302, 307, 308} {
		sink, hits := credentialSink(t, true)
		origin := redirectOrigin(t, code, sink.URL)
		a := &App{cfg: &Config{BackupDir: t.TempDir()}}
		_, errOut, rc := a.gitRun([]string{"ls-remote", "--", origin.URL + "/repo.git"}, t.TempDir(),
			gitCreds{username: outboundTestUser, token: outboundTestSecret, url: origin.URL + "/repo.git"})
		if n := atomic.LoadInt32(hits); n != 0 {
			t.Fatalf("%d: credentials reached the redirect target %d times", code, n)
		}
		if rc == 0 {
			t.Fatalf("%d: expected git to fail on a redirect", code)
		}
		if strings.Contains(errOut, outboundTestSecret) {
			t.Fatalf("%d: git output carries the token", code)
		}
	}
}
