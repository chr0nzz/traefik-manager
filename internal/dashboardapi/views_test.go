package dashboardapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

func TestViewsMatchV1(t *testing.T) {
	at := time.Unix(1766000000, 250000000)
	viewtest.Run(t, filepath.Join("testdata", "views.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		entries, _ := os.ReadDir(filepath.Join(d.Dir, "cache"))
		for _, e := range entries {
			os.Chtimes(filepath.Join(d.Dir, "cache", e.Name()), at, at)
		}
		step := 0.0
		clock := func() float64 { step++; return 1000 + 0.0376*step }
		agents := &routesapi.API{Settings: d.Settings, Lookup: d.Lookup, AppDir: d.Dir}
		handlers := (&API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Now: d.Now, PingClock: clock,
			AgentProblem: agents.AgentProblem}).Handlers()
		handlers["dashboard_icon"] = withoutCacheTime(t, handlers["dashboard_icon"].(decided))
		return handlers
	})
}

func withoutCacheTime(t *testing.T, icon decided) decided {
	return func(c *gate.Call) (gate.Reply, bool) {
		r, ok := icon(c)
		if r.Status == 404 && !strings.Contains(strings.TrimPrefix(c.Path(), iconPrefix), "/") {
			if got := r.Header.Get("Cache-Control"); got != "private, max-age=300" {
				t.Errorf("%s: a missing icon has the cache time %q", c.Path(), got)
			}
			r.Header.Del("Cache-Control")
		}
		return r, ok
	}
}
