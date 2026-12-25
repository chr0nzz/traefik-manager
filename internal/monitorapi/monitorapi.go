package monitorapi

import (
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/monitor"
)

const probeTTL = 30 * time.Second

type API struct {
	Storage *monitor.Storage
	Configs func() (configpaths.List, bool)
	Started func() bool

	mu       sync.Mutex
	at       time.Time
	problems []any
}

func (a *API) Handlers() map[string]gate.Handler {
	return map[string]gate.Handler{
		"api_storage_status": view(a.storage),
		"api_health":         view(a.health),
	}
}

type view func(c *gate.Call) (gate.Reply, bool)

func (v view) Prepare(c *gate.Call) bool         { return true }
func (v view) Limits(c *gate.Call) []*gate.Limit { return nil }
func (v view) Serve(c *gate.Call) gate.Reply     { return c.State.(gate.Reply) }
func (v view) Decide(c *gate.Call) bool {
	r, ok := v(c)
	c.State = r
	return ok
}

func (a *API) health(c *gate.Call) (gate.Reply, bool) {
	return gate.JSONReply(200, map[string]any{"ok": true}), a.Started == nil || a.Started()
}

func (a *API) storage(c *gate.Call) (gate.Reply, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := c.Now()
	if age := now.Sub(a.at); a.problems == nil || age < 0 || age >= probeTTL {
		list, ok := a.Configs()
		if !ok {
			return gate.Reply{}, false
		}
		found := a.Storage.Problems(list.Paths)
		a.problems = []any{}
		for _, p := range found {
			a.problems = append(a.problems, map[string]any{"label": p.Label, "path": p.Path, "error": p.Error})
		}
		a.at = now
	}
	return gate.JSONReply(200, map[string]any{"problems": a.problems}), true
}
