package agentsapi

import (
	"context"
	"net/http"
	"sync"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func (a *API) guardCurves(ctx context.Context, c *gate.Call, st *proxied) *gate.Reply {
	if len(st.sentCurves()) == 0 {
		return nil
	}
	sent, _ := st.value.(yamlrt.Map)
	content, _ := yamlText(sent, "content")
	name, _ := yamlText(sent, "name")
	names := routes.NewCurves(a.contentNow(ctx, c, st, name), content)
	if len(names) == 0 {
		return nil
	}
	verdict := routes.JudgeCurves(st.version(), names)
	if verdict == nil {
		return nil
	}
	if verdict.Refused {
		r := answer(http.StatusBadRequest, verdict.Body(c.T()))
		return &r
	}
	st.unchecked = verdict.Text(c.T())
	return nil
}

func (a *API) contentNow(ctx context.Context, c *gate.Call, st *proxied, name string) string {
	path, query := st.path, ""
	if _, raw := st.target.RawRoute(); raw {
		if named := st.routeType(c, http.MethodPost); named != "" {
			query = "protocol=" + named
		}
	}
	resp, no := a.askAgent(ctx, c, st, path, query)
	if no != nil || resp.Status != http.StatusOK {
		return ""
	}
	if st.target.ConfigFiles() {
		l, _ := agentcfg.Listed(resp.Body, routes.NewBudget())
		for _, f := range l.Files {
			if f[0] == name || len(l.Files) == 1 && l.Known && l.Single {
				return f[1]
			}
		}
		return ""
	}
	body, _ := decoded(resp.Body)
	content, _ := yamlText(body, "content")
	return content
}

func (st *proxied) sentCurves() []string {
	_, raw := st.target.RawRoute()
	if !raw && !st.target.ConfigFiles() && st.path != "/api/static" {
		return nil
	}
	sent, _ := st.value.(yamlrt.Map)
	content, _ := yamlText(sent, "content")
	return routes.NewCurves("", content)
}

func (a *API) versionOnce(c *gate.Call, st *proxied) func() string {
	return sync.OnceValue(func() string { return a.agentTraefik(c, st) })
}

func (a *API) agentTraefik(c *gate.Call, st *proxied) string {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request().Context()), routes.VersionWait)
	defer cancel()
	resp, no := a.askAgent(ctx, c, st, "/api/traefik/version", "")
	if no != nil || resp.Status != http.StatusOK {
		return ""
	}
	body, _ := decoded(resp.Body)
	return routesapi.VersionOf(body)
}
