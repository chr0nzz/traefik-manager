package traefikapi

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

func TestPing(t *testing.T) {
	var elsewhere []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere = append(elsewhere, r.Header.Get("Authorization"))
	}))
	defer other.Close()
	mode, user := "ok", ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, _ := r.BasicAuth()
		user = u + ":" + p + "@" + r.URL.Path
		switch mode {
		case "redirect":
			http.Redirect(w, r, other.URL+"/ping", http.StatusFound)
		case "down":
			w.WriteHeader(503)
		case "endless":
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.yml")
	os.WriteFile(path, []byte("traefik_api_url: "+srv.URL+"\ntraefik_api_user: admin\ntraefik_api_password: pw\n"), 0o600)
	getenv := func(string) string { return "" }
	c := &Client{Settings: &settings.Store{Path: path, Env: func(string) (string, bool) { return "", false }, Secrets: &auth.Secrets{ConfigDir: dir, Getenv: getenv}},
		Reach: reach.Default(), Getenv: getenv}
	step := 0.0
	clock := func() float64 { step += 0.0375; return step }
	for m, want := range map[string]bool{"ok": true, "endless": true, "down": false, "redirect": false} {
		mode = m
		ms, up, err := c.Ping(context.Background(), clock)
		if err != nil || up != want || (up && ms != 37 && ms != 38) || (!up && ms != 0) {
			t.Errorf("%s: %d %v %v", m, ms, up, err)
		}
		if user != "admin:pw@/ping" {
			t.Errorf("%s: asked as %s", m, user)
		}
	}
	os.WriteFile(path, []byte("setup_complete: true\n"), 0o600)
	c.Settings = &settings.Store{Path: path, Env: func(k string) (string, bool) { return "ftp://traefik", k == "TRAEFIK_API_URL" },
		Secrets: &auth.Secrets{ConfigDir: dir, Getenv: getenv}}
	var logged bytes.Buffer
	c.Error, user = log.New(&logged, "", 0), "none"
	if _, up, err := c.Ping(context.Background(), clock); up || err != nil || !strings.Contains(logged.String(), "safety check") {
		t.Errorf("unsafe address: %v %v, log %q", up, err, logged.String())
	}
	if len(elsewhere) != 0 {
		t.Errorf("the redirect was followed, credentials %q", elsewhere)
	}
}
