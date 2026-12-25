package gate

import (
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

type cleanupDecider struct {
	stubHandler
	goServes bool
	released *int
}

func (h *cleanupDecider) Decide(c *Call) bool {
	c.OnDone(func() { *h.released++ })
	return h.goServes
}

type panicWriter struct{}

func (panicWriter) Write(p []byte) (int, error) { panic("log write failed") }

func cleanupGate(t *testing.T, h Handler, info *log.Logger) *Gate {
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.yml")
	os.WriteFile(path, []byte(authed), 0o600)
	g, err := New(Config{AppDir: dir, SecretKey: []byte(unitKey), LocaleDir: t.TempDir(),
		Getenv: func(k string) string { return map[string]string{"SETTINGS_PATH": path}[k] }, Info: info,
		Handlers: map[string]Handler{"api_otp_status": h}, Rates: &auth.RateStore{ConfigDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestDecidedCleanupRunsWhenLoggingPanics(t *testing.T) {
	released := 0
	g := cleanupGate(t, &cleanupDecider{goServes: true, released: &released}, log.New(panicWriter{}, "", 0))
	r := httptest.NewRequest("GET", "/api/auth/otp/status", nil)
	r.AddCookie(signedIn(t))
	func() {
		defer func() {
			if recover() == nil {
				t.Error("logging did not panic")
			}
		}()
		g.ServeHTTP(httptest.NewRecorder(), r)
	}()
	if released != 1 {
		t.Fatalf("cleanup ran %d times, want 1", released)
	}
}

func TestRefusedCleanupRunsOnce(t *testing.T) {
	released := 0
	g := cleanupGate(t, &cleanupDecider{goServes: false, released: &released}, nil)
	r := httptest.NewRequest("GET", "/api/auth/otp/status", nil)
	r.AddCookie(signedIn(t))
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable || released != 1 {
		t.Fatalf("%d, released %d times, want once", w.Code, released)
	}
}

func TestDecidedCleanupRunsOnceAfterServe(t *testing.T) {
	released := 0
	g := cleanupGate(t, &cleanupDecider{goServes: true, released: &released}, nil)
	r := httptest.NewRequest("GET", "/api/auth/otp/status", nil)
	r.AddCookie(signedIn(t))
	g.ServeHTTP(httptest.NewRecorder(), r)
	if released != 1 {
		t.Fatalf("cleanup ran %d times, want 1", released)
	}
}
