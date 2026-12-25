package authapi

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

func localeDir(t *testing.T) string { return viewtest.LocaleDir(t) }

func TestViewsMatchV1(t *testing.T) {
	viewtest.Run(t, filepath.Join("testdata", "views.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		api := &API{Settings: d.Settings, Notify: d.Notify, Random: d.Random, Lookup: d.Lookup, Reach: d.Reach}
		return api.Handlers()
	})
}
