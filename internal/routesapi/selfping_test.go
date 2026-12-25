package routesapi

import (
	"path/filepath"
	"sync"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func pingClock() func() float64 {
	var mu sync.Mutex
	n := 0
	return func() float64 {
		mu.Lock()
		x := float64(n)
		n++
		mu.Unlock()
		a := float64(0.0137 * x)
		b := float64(float64(0.001*x) * x)
		return float64(1000+a) + b
	}
}

func TestSelfPingViewsMatchV1(t *testing.T) {
	viewtest.RunEdits(t, filepath.Join("testdata", "views-selfping.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		return (&API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Notify: d.Notify, Now: d.Now,
			PingClock: pingClock()}).Handlers()
	})
}
