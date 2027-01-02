package routesapi

import (
	"context"
	"strings"
	"sync"
	"unicode"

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

func (a *API) traefikVersion(c *gate.Call, ag *agentcfg.Agent) string {
	if ag == nil {
		return a.HostTraefik(c)
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), routes.VersionWait)
	defer cancel()
	resp, err := a.agentClient(ag).Reach.Send(ctx, ag.Request("GET", liveVersion, nil))
	if err != nil || resp.Status != 200 || len(resp.Body) > maxLiveAnswerSize {
		return ""
	}
	v, _ := agentcfg.DecodeJSON(resp.Body)
	return VersionOf(v)
}

func (a *API) HostTraefik(c *gate.Call) string {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request().Context()), routes.VersionWait)
	defer cancel()
	return VersionOf(a.client(c).Get(ctx, "/api/version").Value)
}

func (a *API) versionOnce(c *gate.Call, agentID string) func() string {
	return sync.OnceValue(func() string {
		if agentID == "" {
			return a.HostTraefik(c)
		}
		if ag, ok := a.findAgent(agentID); ok && ag != nil {
			return a.traefikVersion(c, agentcfg.From(ag))
		}
		return ""
	})
}

func judgeCurves(version func() string, names []string) *routes.CurveVerdict {
	if len(names) == 0 {
		return nil
	}
	return routes.JudgeCurves(version(), names)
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
	version := a.traefikVersion(c, ag)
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

func curveWords(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}
