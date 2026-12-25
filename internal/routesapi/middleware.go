package routesapi

import (
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	middlewarePrefix  = "/delete-middleware/"
	liveMiddlewares   = "/api/traefik/middlewares"
	maxLiveAnswerSize = 8 << 20
)

func (a *API) saveMiddleware(c *gate.Call) (*editState, bool) {
	form, ok := formValues(c)
	if !ok {
		return nil, false
	}
	agentID, ok := formServer(c, form)
	if !ok {
		return nil, false
	}
	if st, missing := a.agentMissing(c, agentID); missing {
		return st, true
	}
	return a.entityEdit(c, agentID, "middleware save",
		func(env *routes.EditEnv, ag *routes.SaveAgent, unknown bool, _ *agentcfg.Agent) (*routes.EditResult, error) {
			return routes.MiddlewareSave(env, routes.MiddlewareSaveInput{Form: form, Agent: ag, UnknownAgent: unknown})
		},
		func(res *routes.EditResult) (string, *i18n.Spec) {
			if res.Edited {
				return "success", named("Middleware %(name)s updated", res.Saved)
			}
			return "success", named("Middleware %(name)s created", res.Saved)
		})
}

func (a *API) deleteMiddleware(c *gate.Call) (*editState, bool) {
	name, ok := strings.CutPrefix(c.Path(), middlewarePrefix)
	if !ok || name == "" || strings.Contains(name, "/") {
		return nil, c.RefuseWith(gate.NotFound())
	}
	form, ok := formValues(c)
	if !ok {
		return nil, false
	}
	agentID, ok := formServer(c, form)
	if !ok {
		return nil, false
	}
	if st, missing := a.agentMissing(c, agentID); missing {
		return st, true
	}
	in := routes.MiddlewareDeleteInput{Name: name, ConfigFile: settings.PyStrip(form.Get("configFile")), Proto: form.Get("mwProtocol"), Force: forced(form.Get("force"))}
	return a.entityEdit(c, agentID, "middleware delete",
		func(env *routes.EditEnv, ag *routes.SaveAgent, unknown bool, rec *agentcfg.Agent) (*routes.EditResult, error) {
			in.Agent, in.UnknownAgent = ag, unknown
			in.Live = func(proto string) []string { return a.liveMiddlewareUsers(c, rec, env.Raw.Budget, name, proto) }
			return routes.MiddlewareDelete(env, in)
		},
		func(res *routes.EditResult) (string, *i18n.Spec) {
			return "warning", named("Middleware %(name)s deleted", res.Deleted)
		})
}

func forced(raw string) bool {
	switch strings.ToLower(settings.PyStrip(raw)) {
	case "1", "true", "yes":
		return true
	}
	return false
}

func (a *API) liveMiddlewareUsers(c *gate.Call, ag *agentcfg.Agent, budget *routes.Budget, name, proto string) []string {
	if ag != nil {
		body, _ := a.agentAnswer(c, ag, liveMiddlewares, budget)
		items, _ := body.Get(proto)
		return routes.LiveMiddlewareUsers(items, name)
	}
	live := a.client(c)
	var users []string
	for _, p := range []string{"http", "tcp"} {
		res := live.GetAll(c.Request().Context(), "/api/"+p+"/middlewares", nil)
		if p == proto && !res.None {
			users = routes.LiveMiddlewareUsers(res.Value, name)
		}
	}
	return users
}

func (a *API) agentAnswer(c *gate.Call, ag *agentcfg.Agent, path string, budget *routes.Budget) (body yamlrt.Map, status int) {
	resp, err := a.agentClient(ag).Reach.Send(c.Request().Context(), ag.Request("GET", path, nil))
	if err != nil || resp.Status >= 400 || len(resp.Body) > maxLiveAnswerSize || !agentcfg.Charge(budget, resp.Body) {
		if err == nil {
			status = resp.Status
		}
		return nil, status
	}
	v, _ := agentcfg.DecodeJSON(resp.Body)
	m, _ := v.(yamlrt.Map)
	return m, resp.Status
}
