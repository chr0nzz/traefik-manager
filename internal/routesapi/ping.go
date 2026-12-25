package routesapi

import (
	"regexp"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

func (a *API) prober(c *gate.Call) *reach.Prober {
	clock := a.PingClock
	if clock == nil {
		clock = reach.MonotonicClock()
	}
	return &reach.Prober{Client: a.Reach, Ctx: c.Request().Context(), Clock: clock, T: c.T()}
}

var looseEscape = regexp.MustCompile(`%($|[^0-9A-Fa-f]|[0-9A-Fa-f]($|[^0-9A-Fa-f]))`)

func wholeEscapes(raw string) string {
	if !looseEscape.MatchString(raw) {
		return raw
	}
	return strings.ReplaceAll(raw, "%", "%25")
}

func (a *API) ping(c *gate.Call) (gate.Reply, bool) {
	vals := c.Args()
	target := wholeEscapes(settings.PyStrip(vals.Get("url")))
	fallback := settings.PyStrip(vals.Get("fallback"))
	servers := vals["servers"]
	if target == "" || !reach.IsHTTP(target) {
		return jsonReply(400, map[string]any{"ok": false, "error": c.T().Gettext("Invalid URL")})
	}
	p := a.prober(c)
	if !p.SSRFOK(target) {
		return jsonReply(400, map[string]any{"ok": false, "error": c.T().Gettext("Target address not allowed")})
	}
	self := map[string]any{"ok": true, "latency_ms": int64(0), "status_code": int64(200), "self": true}
	host := reach.HostOf(target)
	if host == c.HostName() {
		return jsonReply(200, self)
	}
	_, sr, ok := a.selfRouteSetting()
	if !ok {
		return gate.Reply{}, false
	}
	domain, _ := sr["domain"].(string)
	domain = settings.PyStrip(domain)
	if domain != "" && strings.ToLower(domain) == host {
		return jsonReply(200, self)
	}
	if pool := p.PoolHealth(servers); pool != nil {
		return jsonReply(200, reach.PoolResult(pool))
	}
	return jsonReply(200, p.Probe(target, fallback))
}
