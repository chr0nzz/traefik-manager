package settingsapi

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/monitorpaths"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

func TestViewsMatchV1(t *testing.T) {
	viewtest.Run(t, filepath.Join("testdata", "views.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		root, err := filepath.Abs(filepath.Join("..", ".."))
		if err != nil {
			t.Fatal(err)
		}
		paths := &settings.Paths{Store: d.Settings, AppDir: root}
		monitorpaths.New(paths, d.Lookup)
		return (&API{Settings: d.Settings, AppDir: root, Reach: d.Reach, Paths: paths}).Handlers()
	})
}
