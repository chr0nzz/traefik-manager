package monitorapi

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/monitor"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

func TestViewsMatchV1(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write everywhere")
	}
	viewtest.Run(t, filepath.Join("testdata", "views.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		return newAPI(d.Settings, d.Lookup, d.Dir, 4242).Handlers()
	})
}

func newAPI(store *settings.Store, lookup func(string) (string, bool), dir string, pid int) *API {
	return &API{Storage: &monitor.Storage{Paths: &settings.Paths{Store: store, AppDir: dir}, Lookup: lookup, Pid: pid},
		Configs: func() (configpaths.List, bool) {
			return configpaths.Current(configpaths.Env{Lookup: lookup, AppDir: dir})
		}}
}

func TestTheProbeRunsOncePerHalfMinute(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"SETTINGS_PATH": filepath.Join(dir, "manager.yml"), "BACKUP_DIR": filepath.Join(dir, "backups"), "CONFIG_PATHS": filepath.Join(dir, "dynamic.yml"),
		"SECRET_KEY": "monitor-secret-key-0123456789abcdef0", "OTP_ENCRYPTION_KEY": "H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E="}
	os.WriteFile(env["SETTINGS_PATH"], []byte("setup_complete: true\nauth_enabled: false\nauth_external_ack: true\npassword_hash: x\n"), 0o600)
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	now := time.Unix(1766100000, 0)
	api := newAPI(&settings.Store{Path: env["SETTINGS_PATH"], Env: lookup}, lookup, dir, 0)
	g, err := gate.New(gate.Config{AppDir: dir, SecretKey: []byte(env["SECRET_KEY"]), Getenv: func(k string) string { return env[k] }, LocaleDir: viewtest.LocaleDir(t),
		Handlers: api.Handlers(), Now: func() time.Time { return now }, Rates: &auth.RateStore{ConfigDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	ask := func() string {
		r := httptest.NewRequest("GET", "http://localhost/api/storage/status", nil)
		r.RemoteAddr = "127.0.0.1:4242"
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return strings.TrimSpace(w.Body.String())
	}
	created := func() bool { _, err := os.Stat(env["BACKUP_DIR"]); return err == nil }
	for _, step := range []struct {
		after time.Duration
		want  bool
	}{{0, true}, {29 * time.Second, false}, {time.Second, true}, {-time.Minute, true}} {
		now = now.Add(step.after)
		if got := ask(); got != `{"problems":[]}` {
			t.Fatalf("%s", got)
		}
		if created() != step.want {
			t.Fatalf("after %s: probed %v", step.after, created())
		}
		os.Remove(env["BACKUP_DIR"])
	}
}
