package middlewaresapi

import (
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/mwtemplates"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

type API struct {
	Settings *settings.Store
	Paths    *settings.Paths
	Reach    *reach.Client
	Now      func() time.Time
	NewID    func() string

	catalog Catalog
}

func (a *API) Handlers() map[string]gate.Handler {
	a.catalog.Reach, a.catalog.Now = a.Reach, a.Now
	return map[string]gate.Handler{
		"api_middlewares":         decided(a.middlewares),
		"api_plugins":             decided(a.plugins),
		"api_plugin_catalog":      decided(a.pluginCatalog),
		"api_mw_templates_list":   decided(a.templatesList),
		"api_mw_templates_create": decided(a.templateCreate),
		"api_mw_templates_update": decided(a.templateUpdate),
		"api_mw_templates_delete": decided(a.templateDelete),
	}
}

type decided func(c *gate.Call) (gate.Reply, bool)

func (d decided) Prepare(*gate.Call) bool         { return true }
func (d decided) Limits(*gate.Call) []*gate.Limit { return nil }
func (d decided) Serve(c *gate.Call) gate.Reply   { return c.State.(gate.Reply) }

func (d decided) Decide(c *gate.Call) bool {
	r, ok := d(c)
	c.State = r
	return ok
}

func jsonReply(status int, v any) (gate.Reply, bool) {
	b, err := auth.PyJSON(v)
	if err != nil {
		return gate.Reply{}, false
	}
	return gate.Reply{Status: status, Ctype: "application/json", Body: append(b, '\n')}, true
}

func (a *API) templates(c *gate.Call) mwtemplates.Store {
	return mwtemplates.Store{Path: mwtemplates.Path(a.Settings.Path), NewID: a.NewID, Info: c.Info(), Warn: c.Warn()}
}
