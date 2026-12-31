package routesapi

import (
	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const wayClosed = "way_closed"

func WayRefused(c *gate.Call, spec *i18n.Spec) gate.Reply {
	msg := i18n.Render(spec, c.T())
	return mustJSON(409, map[string]any{"ok": false, "code": wayClosed, "message": msg, "error": msg})
}

func (a *API) guardWay(c *gate.Call, st *editState, env *routes.EditEnv, ag *agentcfg.Agent, ledger yamlrt.Map) *gate.Reply {
	var before, after [][2]string
	if ag == nil {
		before, after = st.res.HostTexts(env.Raw.Paths)
	} else {
		if !routes.WayKept(ledger, ag.ID) || len(st.writes) == 0 {
			return nil
		}
		l, ok := a.agentClient(ag).List(c.Request().Context(), env.Raw.Budget)
		if !ok {
			r := agentcfg.Unreachable(c, l.Why)
			return &r
		}
		before, after = l.Files, textsAfter(l.Files, st.writes)
	}
	g := routes.GuardWay(c.Request().Context(), c.T(), before, after, env.EntryPoints, true)
	if g == nil {
		return nil
	}
	if g.Refused != nil {
		r := WayRefused(c, g.Refused)
		return &r
	}
	st.res.UseTexts(g.Texts)
	for i, w := range st.writes {
		if text, has := g.Texts[w.Name]; has {
			st.writes[i].Content = text
		}
	}
	for _, note := range g.Notes(c.T()) {
		routes.AddWarning(st.res.Body, note)
	}
	return nil
}

func textsAfter(files [][2]string, writes []routes.AgentWrite) [][2]string {
	out := append([][2]string{}, files...)
	for _, w := range writes {
		known := false
		for i := range out {
			if out[i][0] == w.Name {
				out[i][1], known = w.Content, true
			}
		}
		if !known {
			out = append(out, [2]string{w.Name, w.Content})
		}
	}
	return out
}

func (a *API) guardRaw(c *gate.Call, st *rawState, env *routes.RawEnv) *gate.Reply {
	before, after := st.result.HostTexts(env.Paths)
	g := routes.GuardWay(c.Request().Context(), c.T(), before, after, env.EntryPoints, true)
	if g == nil {
		return nil
	}
	if g.Refused != nil {
		r := WayRefused(c, g.Refused)
		return &r
	}
	st.result.UseTexts(g.Texts)
	st.notes = g.Notes(c.T())
	return nil
}
