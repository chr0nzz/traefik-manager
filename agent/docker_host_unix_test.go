package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDockerHostUnixSocketIsDialled(t *testing.T) {
	dir, err := os.MkdirTemp("", "tma")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var restarts atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/containers/traefik/restart") {
			restarts.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)

	a := &App{cfg: &Config{RestartMethod: "proxy", DockerHost: "unix://" + sock, TraefikContainer: "traefik"}}
	client, base := a.dockerClient()
	if base != "http://localhost" {
		t.Fatalf("want a local base URL for a unix socket, got %q", base)
	}
	resp, err := client.Get(base + "/containers/traefik/json")
	if err != nil {
		t.Fatalf("unix DOCKER_HOST not dialled: %v", err)
	}
	resp.Body.Close()
	if err := a.dockerRestart(t.Context()); err != nil {
		t.Fatalf("restart over unix DOCKER_HOST failed: %v", err)
	}
	if restarts.Load() != 1 {
		t.Fatalf("want 1 restart, got %d", restarts.Load())
	}
}
