package routesapi

import (
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type PluginRefs struct {
	Plugin string
	Users  []string
	held   *heldLog
	res    *routes.EditResult
	No     *gate.Reply
}

func (a *API) PluginRefs(c *gate.Call, budget *routes.Budget, gone []string, renames []routes.PluginRename) (*PluginRefs, bool) {
	s, ok := a.readableSettings()
	if !ok {
		return nil, false
	}
	out := &PluginRefs{held: &heldLog{}}
	raw, ok := a.rawEnv(c, out.held)
	if !ok {
		return nil, false
	}
	raw.Keep, raw.Budget = keepCount(s, a.Lookup), budget
	env := &routes.EditEnv{Raw: raw, Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
	no := func(res *routes.EditResult) (*PluginRefs, bool) {
		r := mustJSON(res.Status, res.Body)
		out.No = &r
		return out, true
	}
	use, err := routes.PluginUsers(env, gone)
	if err != nil {
		return nil, false
	}
	if use.No != nil {
		return no(use.No)
	}
	out.Plugin, out.Users = use.Plugin, use.Users
	if len(out.Users) > 0 || len(renames) == 0 {
		return out, true
	}
	if out.res, err = routes.RenamePlugins(env, renames); err != nil {
		return nil, false
	}
	if out.res.Status != 200 {
		return no(out.res)
	}
	if bad := out.res.Preflight(); bad != nil {
		return no(bad)
	}
	return out, true
}

func (p *PluginRefs) Apply(c *gate.Call) error {
	if p.res == nil {
		return nil
	}
	defer p.held.replay(c)
	return p.res.Apply()
}
