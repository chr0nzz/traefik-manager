package routesapi

import (
	"errors"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
)

func (a *API) agentStore() *agentstore.Store {
	a.storeOnce.Do(func() {
		if a.Agents == nil && a.Settings.Secrets != nil {
			a.Agents = agentstore.Open(a.Settings.Path, a.Settings.Secrets, a.Settings.Info, a.Settings.Warn)
		}
	})
	return a.Agents
}

func (a *API) findAgent(id string) (*agentstore.Agent, bool) {
	store := a.agentStore()
	if store == nil {
		return nil, false
	}
	return store.Find(id)
}

func (a *API) agentByID(c *gate.Call, id string) (*agentcfg.Agent, bool) {
	found, ok := a.findAgent(id)
	if !ok {
		if r := a.AgentProblem(c, id); r != nil {
			c.RefuseWith(*r)
		}
		return nil, false
	}
	if found == nil {
		return nil, true
	}
	rec := agentcfg.From(found)
	if !agentcfg.Usable(rec.URL) {
		return nil, c.RefuseWith(agentcfg.Unreachable(c, &i18n.Spec{ID: "Invalid URL"}))
	}
	return rec, true
}

func (a *API) listAgent(c *gate.Call, ag *agentcfg.Agent, budget *routes.Budget) (agentcfg.Listing, bool) {
	l, ok := a.agentClient(ag).List(c.Request().Context(), budget)
	if !ok && c.Request().Context().Err() == nil {
		c.RefuseWith(agentcfg.Unreachable(c, l.Why))
	}
	return l, ok
}

func (a *API) agentClient(ag *agentcfg.Agent) agentcfg.Client {
	return agentcfg.Client{Reach: a.Reach, Agent: ag}
}

func (a *API) saveAgent(c *gate.Call, ag *agentcfg.Agent, id string, budget *routes.Budget) *routes.SaveAgent {
	var seen [][2]string
	return &routes.SaveAgent{ID: id, Texts: func() [][2]string { return seen }, Load: func() (*routes.AgentConfigs, bool) {
		l, ok := a.listAgent(c, ag, budget)
		if !ok {
			return nil, false
		}
		seen = l.Files
		return l.Load(c.Request().Context(), budget)
	}}
}

func (a *API) agentMissing(c *gate.Call, id string) (*editState, bool) {
	if id == "" {
		return nil, false
	}
	refuse := func(status int, spec *i18n.Spec) (*editState, bool) {
		return &editState{held: &heldLog{}, reply: mustJSON(status, map[string]any{"ok": false, "message": i18n.Render(spec, c.T())})}, true
	}
	store := a.agentStore()
	if store == nil {
		return nil, false
	}
	agents, err := store.Load()
	var odd *agentstore.RefusedError
	switch {
	case errors.As(err, &odd):
		return refuse(409, odd.Spec())
	case err == nil && agentstore.ByID(agents, id) == nil:
		return refuse(404, &i18n.Spec{ID: "Agent not found"})
	}
	return nil, false
}

func (a *API) agentLoad(c *gate.Call, ag *agentcfg.Agent, budget *routes.Budget) routes.AgentLoad {
	return func() (*routes.AgentConfigs, bool) {
		l, ok := a.listAgent(c, ag, budget)
		if !ok {
			return nil, false
		}
		return l.Load(c.Request().Context(), budget)
	}
}
