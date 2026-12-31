package agentsapi

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type keptWay struct {
	live  routes.WayLive
	hosts []string
	files [][2]string
}

func (a *API) keptWay(ctx context.Context, c *gate.Call, st *proxied, method string) *keptWay {
	if a.Way == nil || method == http.MethodGet || !st.target.ChangesConfig() || st.target.Restart() || strings.HasPrefix(st.path, "/api/static") {
		return nil
	}
	w := &keptWay{}
	if w.live, w.hosts = a.Way(c, st.agent.ID); len(w.hosts) == 0 {
		return nil
	}
	l, ok := agentcfg.Client{Reach: a.Reach, Agent: st.agent}.List(ctx, routes.NewBudget())
	if !ok {
		return nil
	}
	w.files = l.Files
	return w
}

func (a *API) guardWrite(ctx context.Context, c *gate.Call, st *proxied, way *keptWay) (notes []string, no *gate.Reply) {
	sent, _ := st.value.(yamlrt.Map)
	content, hasText := yamlText(sent, "content")
	name, _ := yamlText(sent, "name")
	if !slices.ContainsFunc(way.files, func(f [2]string) bool { return f[0] == name }) && len(way.files) == 1 && name == "" {
		name = way.files[0][0]
	}
	if !hasText {
		return nil, nil
	}
	g := routes.GuardWay(ctx, c.T(), way.files, routesapi.TextsAfter(way.files, []routes.AgentWrite{{Name: name, Content: content}}), way.live, way.hosts, true)
	if g == nil {
		return nil, nil
	}
	if g.Refused != nil {
		r := routesapi.WayRefused(c, g.Refused)
		return nil, &r
	}
	if text, changed := g.Texts[name]; changed {
		var body map[string]any
		if json.Unmarshal(st.raw, &body) == nil && body != nil {
			body["content"] = text
			if raw, err := json.Marshal(body); err == nil {
				st.raw = raw
				return g.Notes(c.T()), nil
			}
		}
	}
	return nil, nil
}

func (a *API) guardWritten(ctx context.Context, c *gate.Call, st *proxied, way *keptWay, resp *reach.Response) *gate.Reply {
	client := agentcfg.Client{Reach: a.Reach, Agent: st.agent}
	l, ok := client.List(ctx, routes.NewBudget())
	if !ok || resp.Status >= 400 {
		return nil
	}
	if strings.HasPrefix(st.path, "/api/restore") || strings.HasPrefix(st.path, "/api/backup") {
		a.addNotes(resp, routes.WayAfterRestore(ctx, c.T(), way.files, l.Files, way.live, way.hosts))
		return nil
	}
	g := routes.GuardWay(ctx, c.T(), way.files, l.Files, way.live, way.hosts, true)
	if g == nil || g.Refused == nil && len(g.Texts) == 0 {
		return nil
	}
	put := func(name, written, text string) bool {
		now, ok := client.List(ctx, routes.NewBudget())
		if !ok || !slices.Contains(now.Files, [2]string{name, written}) {
			return false
		}
		err := client.Write(ctx, routes.AgentWrite{Name: name, Content: text}, c.T())
		if err != nil {
			c.Error().Printf("%s on agent %s could not be put right: %s", name, st.agent.Name, err)
		}
		return err == nil
	}
	route, _ := st.target.RawRoute()
	var mine [][3]string
	for _, f := range l.Files {
		if i := slices.IndexFunc(way.files, func(o [2]string) bool { return o[0] == f[0] }); i >= 0 && way.files[i][1] != f[1] && (routes.HoldsRoute(ctx, f, route) || routes.HoldsRoute(ctx, way.files[i], route)) {
			mine = append(mine, [3]string{f[0], f[1], way.files[i][1]})
		}
	}
	if len(mine) == 1 {
		name, written, was := mine[0][0], mine[0][1], mine[0][2]
		if text, fixed := g.Texts[name]; g.Refused == nil && fixed && len(g.Texts) == 1 && put(name, written, text) {
			a.addNotes(resp, g.Notes(c.T()))
			return nil
		}
		if g.Refused != nil && put(name, written, was) {
			r := routesapi.WayRefused(c, g.Refused)
			return &r
		}
	}
	a.addNotes(resp, []string{i18n.Render(&i18n.Spec{ID: "This was saved, but it closes the way to Traefik Manager on this server, and Traefik Manager could not put it right. Look at Post-quantum only in TLS Options"}, c.T())})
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
