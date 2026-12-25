package monitor

import (
	"context"
	"net/http"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/dashboard"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/version"
)

const maxVersionText = 64

func versionParts(v string) []string {
	var out []string
	for _, chunk := range strings.Split(dashboard.StripV(v), ".") {
		end := 0
		for end < len(chunk) && chunk[end] >= '0' && chunk[end] <= '9' {
			end++
		}
		out = append(out, strings.TrimLeft(chunk[:end], "0"))
	}
	return out
}

func compareVersions(a, b string) int {
	a, early, isEarly := strings.Cut(a, "-")
	b, other, isOther := strings.Cut(b, "-")
	if d := compareNumbers(a, b); d != 0 {
		return d
	}
	switch {
	case isEarly && isOther:
		return compareNumbers(early, other)
	case isEarly:
		return -1
	case isOther:
		return 1
	}
	return 0
}

func compareNumbers(a, b string) int {
	x, y := versionParts(a), versionParts(b)
	for i := range max(len(x), len(y)) {
		var l, r string
		if i < len(x) {
			l = x[i]
		}
		if i < len(y) {
			r = y[i]
		}
		if len(l) != len(r) {
			return len(l) - len(r)
		}
		if d := strings.Compare(l, r); d != 0 {
			return d
		}
	}
	return 0
}

func versionOf(v any) string {
	return tidy(dashboard.StripV(get(v, "Version")), maxVersionText)
}

func (c *Checks) checkUpdates(ctx context.Context, s *State) ([]Alert, error) {
	draft := s.Draft("updates")
	var out []Alert
	note := func(key, current, repo string, text func(latest string) *i18n.Spec) {
		if current == "" || ctx.Err() != nil {
			return
		}
		latest := tidy(c.Releases.Info(repo).Tag, maxVersionText)
		if seen, _ := draft.Get(key); latest == "" || seen == latest || compareVersions(latest, current) <= 0 {
			return
		}
		draft.Set(key, latest)
		out = append(out, alert("info", "update", "", text(latest)))
	}
	product := func(name string) func(string) *i18n.Spec {
		return func(latest string) *i18n.Spec {
			return say("%(product)s v%(version)s is available - update now", p("product", name), p("version", latest))
		}
	}
	note("manager", version.App, dashboard.ManagerRepo, product("Traefik Manager"))
	running := ""
	if ctx.Err() == nil {
		running = versionOf(c.traefikAPI(maxVersion).Get(ctx, "/api/version").Value)
	}
	note("traefik", running, dashboard.TraefikRepo, product("Traefik"))
	servers, _ := c.servers()
	versions := each(c, ctx, servers, agentWorkers, func(ctx context.Context, a *server) string {
		if c.reachable(ctx, a) != yes || c.keyAccepted(ctx, a) != yes || a.version == nil || a.version.Status != http.StatusOK {
			return ""
		}
		v, err := decodeAnswer(a.version.Body)
		if err != nil {
			return ""
		}
		return versionOf(v)
	})
	for i, a := range servers {
		note("traefik:"+a.id, versions[i], dashboard.TraefikRepo, func(latest string) *i18n.Spec {
			return say("Traefik on %(agent)s v%(version)s is available - update now", p("agent", a.name), p("version", latest))
		})
	}
	s.Commit(draft)
	return out, nil
}
