package agentsapi

import (
	"context"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/confirm"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/secreturl"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type Random interface {
	TokenURLSafe(n int) string
	TokenHex(n int) string
}

type Confirmer interface {
	ConfirmLimits(c *gate.Call, b confirm.Body) []*gate.Limit
	Confirm(c *gate.Call, action string, b confirm.Body) *gate.Reply
}

type API struct {
	Settings    *settings.Store
	Agents      *agentstore.Store
	Reach       *reach.Client
	Random      Random
	Confirm     Confirmer
	Limits      *traefikctl.Limits
	Paths       configpaths.Env
	RemoveClone func(ctx context.Context, agentID string) error
	AutoPush    func(agentID, action string)
	Way         func(c *gate.Call, agentID string) (live routes.WayLive, hosts []string)
	NoteKept    func(c *gate.Call, agentID string, now *routes.Followed)

	old  oldCounts
	logs logGate

	StaticWarnings func(content string) (warnings []*i18n.Spec, readable bool)
}

const (
	base          = "/api/agents/"
	healthTimeout = 5 * time.Second
)

func (a *API) Handlers() map[string]gate.Handler {
	return map[string]gate.Handler{
		"api_agents_list":          reading{a.list},
		"api_agents_create":        a.change("agent_create", a.create),
		"api_agents_update":        updateRoute{a},
		"api_agents_delete":        a.change("agent_delete", a.remove),
		"api_agents_rotate_key":    a.change("agent_rotate_key", a.rotateKey),
		"api_agents_health":        reading{a.health},
		"api_agent_routes":         reading{a.routes},
		"api_agent_cert_resolvers": reading{a.certResolvers},
		"api_agents_proxy":         proxyRoute{a},
	}
}

type reading struct {
	decide func(c *gate.Call) (gate.Reply, bool)
}

func (r reading) Prepare(c *gate.Call) bool         { return true }
func (r reading) Limits(c *gate.Call) []*gate.Limit { return nil }
func (r reading) Serve(c *gate.Call) gate.Reply     { return c.State.(gate.Reply) }

func (r reading) Decide(c *gate.Call) bool {
	reply, ok := r.decide(c)
	c.State = reply
	return ok
}

func plain(v any) any {
	switch x := v.(type) {
	case yamlrt.Map:
		m := make(map[string]any, len(x))
		for _, it := range x {
			m[it.Key] = plain(it.Value)
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = plain(e)
		}
		return out
	}
	return v
}

func answer(status int, v map[string]any) gate.Reply {
	b, err := auth.PyJSON(v)
	if err != nil {
		return gate.JSONReply(500, map[string]any{"ok": false})
	}
	return gate.Reply{Status: status, Ctype: "application/json", Body: append(b, '\n')}
}

func tr(c *gate.Call, id string, params ...i18n.Param) string {
	return i18n.Render(&i18n.Spec{ID: id, Params: params}, c.T())
}

func p(k string, v any) i18n.Param { return i18n.Param{Key: k, Value: v} }

func pathID(c *gate.Call, suffix string) (string, bool) {
	rest, ok := strings.CutPrefix(c.Path(), base)
	if !ok {
		return "", false
	}
	id, ok := strings.CutSuffix(rest, suffix)
	return id, ok && id != "" && !strings.Contains(id, "/")
}

var credentialURLs = []string{"traefik_api_url", "git_backup_repo", "crowdsec_lapi_url"}

func redacted(a agentstore.Agent) map[string]any {
	out := plain(a.Fields()).(map[string]any)
	for _, k := range append([]string{"traefik_api_password"}, agentstore.SecretFields...) {
		if a.Truthy(k) {
			out[k] = "***"
		} else {
			out[k] = ""
		}
	}
	for _, k := range credentialURLs {
		if v, ok := out[k]; ok {
			out[k] = secreturl.MaskCredentials(v)
		}
	}
	return out
}

func (a *API) list(c *gate.Call) (gate.Reply, bool) {
	out := []any{}
	for _, ag := range a.Agents.List() {
		out = append(out, redacted(ag))
	}
	return answer(200, map[string]any{"agents": out}), true
}

func (a *API) find(id string) *agentcfg.Agent {
	found := agentstore.ByID(a.Agents.List(), id)
	if found == nil {
		return nil
	}
	return agentcfg.From(found)
}

func notFound(c *gate.Call) gate.Reply {
	return answer(404, map[string]any{"error": tr(c, "Agent not found")})
}
