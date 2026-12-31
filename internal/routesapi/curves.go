package routesapi

import (
	"context"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/tlsnames"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const liveVersion = "/api/traefik/version"

func VersionOf(answer any) string {
	m, _ := answer.(yamlrt.Map)
	v, _ := m.Get("Version")
	text, _ := v.(string)
	return text
}

func (a *API) traefikVersion(c *gate.Call, ag *agentcfg.Agent, budget *routes.Budget) string {
	if ag != nil {
		body, _ := a.agentAnswer(c, ag, liveVersion, budget)
		return VersionOf(body)
	}
	return a.HostTraefik(c)
}

func (a *API) HostTraefik(c *gate.Call) string {
	return VersionOf(a.client(c).Get(context.WithoutCancel(c.Request().Context()), "/api/version").Value)
}

func (a *API) judgeCurves(c *gate.Call, ag *agentcfg.Agent, budget *routes.Budget, names []string) *routes.CurveVerdict {
	if len(names) == 0 {
		return nil
	}
	return routes.JudgeCurves(a.traefikVersion(c, ag, budget), names)
}

func (a *API) traefikCurves(c *gate.Call) (gate.Reply, bool) {
	if !a.settingsReadable() {
		return gate.Reply{}, false
	}
	var ag *agentcfg.Agent
	if server := settings.PyStrip(queryArg(c, "server")); server != "" {
		found, ok := a.agentByID(c, server)
		if !ok {
			return gate.Reply{}, false
		}
		if found == nil {
			msg := c.T().Gettext("Agent not found")
			return jsonReply(404, map[string]any{"ok": false, "error": msg, "message": msg})
		}
		ag = found
	}
	version := a.traefikVersion(c, ag, routes.NewBudget())
	s := tlsnames.SupportOf(version)
	return jsonReply(200, map[string]any{"ok": true, "version": version, "known": s.Known, "accepted": list(s.Curves), "strict": list(s.Strict()),
		"default": s.Default, "warns": s.Warns, "logsCurve": s.LogsCurve, "newer": s.Newer, "classic": list(tlsnames.ClassicNames())})
}

func list(names []string) []any {
	out := make([]any, len(names))
	for i, n := range names {
		out[i] = n
	}
	return out
}
