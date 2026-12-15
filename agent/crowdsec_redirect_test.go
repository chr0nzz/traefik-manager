package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const redirectTestKey = "bouncer-key-value"
const redirectTestPassword = "machine-password-value"

func redirectSink(t *testing.T) (*httptest.Server, *int32) {
	t.Helper()
	var leaks int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("X-Api-Key") != "" || strings.Contains(string(body), redirectTestPassword) {
			atomic.AddInt32(&leaks, 1)
		}
		json.NewEncoder(w).Encode(map[string]any{"token": "t", "expire": "2099-01-01T00:00:00Z"})
	}))
	t.Cleanup(srv.Close)
	return srv, &leaks
}

func redirectOrigin(t *testing.T, code int, target string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target+r.URL.RequestURI(), code)
	}))
	t.Cleanup(srv.Close)
	return srv
}

var redirectCodes = []int{301, 302, 303, 307, 308}

func TestCrowdSecRequestsDoNotFollowRedirects(t *testing.T) {
	for _, code := range redirectCodes {
		sink, leaks := redirectSink(t)
		origin := redirectOrigin(t, code, sink.URL)
		a := &App{cfg: &Config{CrowdSecLAPIURL: origin.URL, CrowdSecAPIKey: redirectTestKey}, csClient: origin.Client()}
		resp, err := a.csRequest(context.Background(), http.MethodGet, "/v1/decisions", nil, false)
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		if atomic.LoadInt32(leaks) != 0 {
			t.Fatalf("%d: request reached the redirect target", code)
		}
		if err == nil {
			t.Fatalf("%d: expected an error for a redirect", code)
		}
	}
}

func TestCrowdSecLoginDoesNotFollowRedirects(t *testing.T) {
	for _, code := range redirectCodes {
		csJWTReset()
		sink, leaks := redirectSink(t)
		origin := redirectOrigin(t, code, sink.URL)
		a := &App{cfg: &Config{CrowdSecLAPIURL: origin.URL, CrowdSecMachineID: "m", CrowdSecMachinePassword: redirectTestPassword}}
		_, err := a.csGetJWT(context.Background())
		if atomic.LoadInt32(leaks) != 0 {
			t.Fatalf("%d: login reached the redirect target", code)
		}
		if err == nil {
			t.Fatalf("%d: expected login to fail on a redirect", code)
		}
	}
	csJWTReset()
}

func TestCrowdSecRequestsStillWorkWithoutRedirect(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Api-Key")
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	a := &App{cfg: &Config{CrowdSecLAPIURL: srv.URL, CrowdSecAPIKey: redirectTestKey}}
	resp, err := a.csRequest(context.Background(), http.MethodGet, "/v1/decisions", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || got != redirectTestKey {
		t.Fatalf("status %d key %q", resp.StatusCode, got)
	}
}
