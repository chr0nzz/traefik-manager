package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPreflightRefusesDockerErrors(t *testing.T) {
	for _, code := range []int{http.StatusUnauthorized, http.StatusInternalServerError, http.StatusBadGateway, http.StatusBadRequest} {
		var restarts atomic.Int32
		docker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				restarts.Add(1)
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.WriteHeader(code)
		}))
		a := &App{cfg: &Config{RestartMethod: "proxy", DockerHost: docker.URL, TraefikContainer: "traefik"}}
		rec := httptest.NewRecorder()
		a.staticRestartHandler(rec, httptest.NewRequest(http.MethodPost, "/api/static/restart", nil))
		docker.Close()
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("inspect %d: want 500, got %d: %s", code, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), `"restarting":true`) {
			t.Fatalf("inspect %d: must not report restarting", code)
		}
		if !strings.Contains(rec.Body.String(), http.StatusText(code)) {
			t.Fatalf("inspect %d: want the status in the error, got %s", code, rec.Body.String())
		}
		if restarts.Load() != 0 {
			t.Fatalf("inspect %d: restart must not be sent", code)
		}
	}
}
