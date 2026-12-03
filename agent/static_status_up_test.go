package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStaticStatusReportsTraefikUp(t *testing.T) {
	traefik := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/overview" {
			w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	a := &App{cfg: &Config{TraefikAPIURL: traefik.URL}, httpClient: &http.Client{}}
	if got := statusOf(t, a)["up"]; got != true {
		t.Fatalf("want up=true, got %v", got)
	}
	traefik.Close()
	if got := statusOf(t, a)["up"]; got != false {
		t.Fatalf("want up=false once Traefik is gone, got %v", got)
	}
}
