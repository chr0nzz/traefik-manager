package middlewaresapi

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

func TestViewsMatchV1(t *testing.T) {
	viewtest.Run(t, filepath.Join("testdata", "views.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		return (&API{Settings: d.Settings, Paths: &settings.Paths{Store: d.Settings, AppDir: d.Dir}, Reach: d.Reach, Now: d.Now, NewID: func() string { return "11111111-2222-4333-8444-555555555555" }}).Handlers()
	})
}
