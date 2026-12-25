package launcher

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/gate"
)

func TestHealthIs503UntilEverythingRuns(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SETTINGS_PATH", filepath.Join(dir, "manager.yml"))
	os.WriteFile(filepath.Join(dir, "manager.yml"), []byte("setup_complete: true\npassword_hash: x\n"), 0o600)
	var started atomic.Bool
	quiet := log.New(io.Discard, "", 0)
	parts := goHandlers(&Config{AppDir: dir, started: &started}, quiet)
	g, err := gate.New(gate.Config{AppDir: dir, SecretKey: []byte("launcher-secret-key-0123456789abcdef"), Getenv: os.Getenv, Info: quiet, Warn: quiet, Error: quiet,
		Handlers: parts.handlers, Rates: parts.rates})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{http.StatusServiceUnavailable, http.StatusOK} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "http://localhost/api/health", nil)
		r.RemoteAddr = "127.0.0.1:4242"
		if g.ServeHTTP(w, r); w.Code != want {
			t.Fatalf("%d %s, want %d", w.Code, w.Body, want)
		}
		started.Store(true)
	}
}
