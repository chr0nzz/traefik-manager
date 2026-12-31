package agentsapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func (a *API) wayFiles(ctx context.Context, st *proxied, method string) (files [][2]string, watched bool) {
	if method == http.MethodGet || !st.target.ChangesConfig() || st.target.Restart() || strings.HasPrefix(st.path, "/api/static") {
		return nil, false
	}
	s := a.Settings.Load()
	v, _ := s.Get("managed_middlewares")
	ledger, _ := v.(yamlrt.Map)
	if !routes.WayKept(ledger, st.agent.ID) {
		return nil, false
	}
	l, ok := agentcfg.Client{Reach: a.Reach, Agent: st.agent}.List(ctx, routes.NewBudget())
	return l.Files, ok
}

func (a *API) guardWay(ctx context.Context, c *gate.Call, st *proxied, before [][2]string, resp *reach.Response) *gate.Reply {
	client := agentcfg.Client{Reach: a.Reach, Agent: st.agent}
	l, ok := client.List(ctx, routes.NewBudget())
	if !ok || resp.Status >= 400 {
		return nil
	}
	if strings.HasPrefix(st.path, "/api/restore") || strings.HasPrefix(st.path, "/api/backup") {
		a.addNotes(resp, routes.WayAfterRestore(ctx, c.T(), before, l.Files))
		return nil
	}
	g := routes.GuardWay(ctx, c.T(), before, l.Files, nil, true)
	if g == nil {
		return nil
	}
	put := func(name, text string) bool {
		if err := client.Write(ctx, routes.AgentWrite{Name: name, Content: text}, c.T()); err != nil {
			c.Error().Printf("%s on agent %s could not be put right: %s", name, st.agent.Name, err)
			return false
		}
		return true
	}
	if g.Refused != nil {
		was := map[string]string{}
		for _, f := range before {
			was[f[0]] = f[1]
		}
		back := true
		for _, f := range l.Files {
			old, there := was[f[0]]
			if !there {
				old = "{}\n"
			}
			if old != f[1] {
				back = put(f[0], old) && back
			}
		}
		if !back {
			g.Warn = append(g.Warn, g.Refused)
			a.addNotes(resp, g.Notes(c.T()))
			return nil
		}
		r := routesapi.WayRefused(c, g.Refused)
		return &r
	}
	for name, text := range g.Texts {
		put(name, text)
	}
	a.addNotes(resp, g.Notes(c.T()))
	return nil
}

func (a *API) addNotes(resp *reach.Response, notes []string) {
	var body map[string]any
	if len(notes) == 0 || json.Unmarshal(resp.Body, &body) != nil || body == nil {
		return
	}
	for _, n := range notes {
		routes.AddWarning(body, n)
	}
	if raw, err := json.Marshal(body); err == nil {
		resp.Body = raw
	}
}
