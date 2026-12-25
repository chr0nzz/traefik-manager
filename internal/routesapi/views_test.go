package routesapi

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

func movedAgents(d viewtest.Deps) *agentstore.Store {
	s := agentstore.Open(d.Settings.Path, d.Settings.Secrets, d.Settings.Info, d.Settings.Warn)
	if s.Unmoved() {
		s.Prepare()
	}
	return s
}

func TestViewsMatchV1(t *testing.T) {
	viewtest.Run(t, filepath.Join("testdata", "views.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		return (&API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Agents: movedAgents(d)}).Handlers()
	})
}

func TestListViewsMatchV1(t *testing.T) {
	viewtest.Run(t, filepath.Join("testdata", "views-list.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		return (&API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir}).Handlers()
	})
}

func TestRawViewsMatchV1(t *testing.T) {
	viewtest.Run(t, filepath.Join("testdata", "views-raw.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		return (&API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Notify: d.Notify, Now: d.Now, Pushed: d.Pushed}).Handlers()
	})
}

func TestToggleViewsMatchV1(t *testing.T) {
	viewtest.RunEdits(t, filepath.Join("testdata", "views-toggle.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		return (&API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Agents: movedAgents(d), Notify: d.Notify, Now: d.Now, Pushed: d.Pushed}).Handlers()
	})
}

func TestSaveViewsMatchV1(t *testing.T) {
	viewtest.RunEdits(t, filepath.Join("testdata", "views-save.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		return (&API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Notify: d.Notify, Now: d.Now, Pushed: d.Pushed}).Handlers()
	})
}

func TestAgentEditViewsMatchV1(t *testing.T) {
	viewtest.RunEdits(t, filepath.Join("testdata", "views-agentedit.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		return (&API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Notify: d.Notify, Now: d.Now, Pushed: d.Pushed}).Handlers()
	})
}

func TestMiddlewareViewsMatchV1(t *testing.T) {
	viewtest.RunEdits(t, filepath.Join("testdata", "views-middleware.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		return (&API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Notify: d.Notify, Now: d.Now, Pushed: d.Pushed}).Handlers()
	})
}

func TestServiceViewsMatchV1(t *testing.T) {
	viewtest.RunEdits(t, filepath.Join("testdata", "views-services.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		return (&API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Notify: d.Notify, Now: d.Now, Pushed: d.Pushed}).Handlers()
	})
}

func TestTLSOptionViewsMatchV1(t *testing.T) {
	viewtest.RunEdits(t, filepath.Join("testdata", "views-tlsoptions.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		return (&API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Notify: d.Notify, Now: d.Now, Pushed: d.Pushed}).Handlers()
	})
}
