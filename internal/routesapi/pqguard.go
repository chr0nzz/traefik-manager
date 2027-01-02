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

func (a *API) KeptWay(c *gate.Call, agentID string) (live routes.WayLive, hosts []string) {
	s, ok := a.readableSettings()
	if !ok {
		return live, nil
	}
	ledger, _ := dictSetting(s, "managed_middlewares")
	live, hosts = a.keptWay(c, ledger, agentID)
	live.Version = a.versionOnce(c, agentID)
	return live, hosts
}

func (a *API) keptWay(c *gate.Call, ledger yamlrt.Map, agentID string) (live routes.WayLive, hosts []string) {
	live.Own = routes.OwnSites(ledger, agentID)
	if hosts = routes.WayHosts(ledger, agentID); len(hosts) == 0 {
		return live, nil
	}
	var ag *agentcfg.Agent
	if agentID != "" {
		if ag, _ = a.agentByID(c, agentID); ag == nil {
			return live, nil
		}
	}
	routers, known := a.liveRoutersOf(c, ag, routes.NewBudget())
	live.Kept, live.Routers, live.Unread = routes.WayRoutes(ledger, agentID), routers, !known
	live.Sites = routes.NoteOf(ledger, agentID).Sites
	live.AtRoot = agentID == "" && c.BasePath() == ""
	live.Points = pointsOf(a.liveEntryPoints(c, ag))
	return live, hosts
}

func (a *API) NoteKept(c *gate.Call, agentID string, now *routes.Followed) {
	s, ok := a.readableSettings()
	ledger, _ := dictSetting(s, "managed_middlewares")
	if now != nil && len(routes.WayHosts(ledger, agentID)) == 0 {
		now = &routes.Followed{Own: now.Own}
	}
	if ok && now != nil && (now.Keep != nil || len(now.Own) > 0) {
		if err := a.saveLedger(ledger, routes.NoteRoutes(ledger, agentID, now)); err != nil {
			c.Error().Printf("The record of the TLS profile could not be updated: %s", err)
		}
	}
}

func (a *API) guardWay(c *gate.Call, st *editState, env *routes.EditEnv, ag *agentcfg.Agent, ledger yamlrt.Map) *gate.Reply {
	id := ""
	if ag != nil {
		id = ag.ID
	}
	live, hosts := a.keptWay(c, ledger, id)
	if len(hosts) == 0 && len(live.Own) == 0 || ag != nil && len(st.writes) == 0 {
		return nil
	}
	before, after := st.res.HostTexts(env.Raw.Paths)
	if ag != nil {
		l, ok := a.agentClient(ag).List(c.Request().Context(), env.Raw.Budget)
		if !ok {
			r := agentcfg.Unreachable(c, l.Why)
			return &r
		}
		before, after = l.Files, TextsAfter(l.Files, st.writes)
	}
	if now := routes.KeptAfter(c.Request().Context(), before, after, live); now != nil {
		if !st.res.SaveLedger {
			st.res.LedgerAfter, st.res.SaveLedger = ledger, true
		}
		st.res.LedgerAfter = routes.NoteRoutes(st.res.LedgerAfter, id, now)
	}
	g := routes.GuardWay(c.Request().Context(), c.T(), before, after, live, hosts, true)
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

func TextsAfter(files [][2]string, writes []routes.AgentWrite) [][2]string {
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
	live, hosts := a.KeptWay(c, "")
	if len(hosts) == 0 && len(live.Own) == 0 {
		return nil
	}
	before, after := st.result.HostTexts(env.Paths)
	st.keep = routes.KeptAfter(c.Request().Context(), before, after, live)
	g := routes.GuardWay(c.Request().Context(), c.T(), before, after, live, hosts, true)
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
