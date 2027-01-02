package routesapi

import (
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	tlsOptionsPath  = "/api/tls-options"
	tlsOptionPrefix = tlsOptionsPath + "/"
	agentConfigs    = "/api/configs"
)

func (a *API) tlsOptions(c *gate.Call) (gate.Reply, bool) {
	if !a.settingsReadable() {
		return gate.Reply{}, false
	}
	raw, unknown, ok := a.tlsAnswer(c, settings.PyStrip(queryArg(c, "server")))
	if !ok {
		return gate.Reply{}, false
	}
	if unknown {
		msg := c.T().Gettext("Agent not found")
		return jsonReply(404, map[string]any{"ok": false, "error": msg, "message": msg})
	}
	release, ok := acquireListSlot(c.Request().Context())
	if !ok {
		return gate.Reply{}, false
	}
	defer release()
	files, short, ok := a.tlsSources(c, raw)
	if !ok {
		return gate.Reply{}, false
	}
	rows := routes.TLSOptionsList(files, short)
	if len(rows) == 0 {
		if refused, bad := Unusable(c, slices.DeleteFunc(files, func(p *routes.Parsed) bool { return p.Display.Len() > 0 })); bad {
			return refused, true
		}
	}
	return jsonReply(200, routes.Plain(rows))
}

func (a *API) tlsAnswer(c *gate.Call, server string) (raw []byte, unknown, ok bool) {
	if server == "" {
		return nil, false, true
	}
	ag, ok := a.agentByID(c, server)
	if !ok || ag == nil {
		return nil, ok, ok
	}
	resp, err := a.agentClient(ag).Reach.Send(c.Request().Context(), ag.Request("GET", agentConfigs, nil))
	if err != nil || resp.Status >= 300 {
		return nil, false, c.RefuseWith(agentcfg.Unreachable(c, agentcfg.Failure(ag, resp, err)))
	}
	return append([]byte{}, resp.Body...), false, true
}

func (a *API) tlsSources(c *gate.Call, raw []byte) (files []*routes.Parsed, short func(string) string, ok bool) {
	ctx := c.Request().Context()
	if raw == nil {
		list, ok := configpaths.Current(a.paths())
		if !ok {
			return nil, nil, false
		}
		files, ok = readConfigs(ctx, list.Paths, routes.ReadFileContext)
		return files, func(path string) string {
			if len(list.Paths) > 1 || list.DirSet {
				return configpaths.Basename(path)
			}
			return ""
		}, ok
	}
	budget := routes.NewBudget()
	texts, ok := agentcfg.Texts(raw, budget)
	if !ok {
		return nil, nil, c.RefuseWith(agentcfg.Unreachable(c, agentcfg.NotUsable))
	}
	for _, f := range texts {
		parsed, err := routes.ParseAgentText(ctx, budget, f[0], f[1])
		if err != nil {
			return nil, nil, false
		}
		files = append(files, parsed)
	}
	return files, func(path string) string { return path }, true
}

func textFields(m yamlrt.Map, keys ...string) bool {
	for _, k := range keys {
		if v, sent := m.Get(k); sent {
			if _, isText := v.(string); !isText {
				return false
			}
		}
	}
	return true
}

func (a *API) saveTLSOption(c *gate.Call) (*editState, bool) {
	b, ok := flaskjson.Read(c)
	if !ok {
		return nil, false
	}
	query := c.Args()
	d := flaskjson.AsDict(flaskjson.Silent(b))
	if !d.OK || !textFields(d.M, "name", "configFile") {
		return badBody(c), true
	}
	server := query.Get("server")
	if v, _ := d.M.Get("server"); settings.Truthy(v) {
		server = settings.PyStr(v)
	}
	server = settings.PyStrip(server)
	if st, missing := a.agentMissing(c, server); missing {
		return st, true
	}
	curves := ""
	if v, _ := d.M.Get("curvePreferences"); settings.Truthy(v) {
		curves = settings.PyStr(v)
	}
	in := editInput{agentID: server, scope: scopeOf(server), action: "tls options save", curves: curveWords(curves)}
	return a.entityEditIn(c, in, func(env *routes.EditEnv, ag *routes.SaveAgent, unknown bool, _ *agentcfg.Agent) (*routes.EditResult, error) {
		return routes.TLSOptionSave(env, routes.TLSOptionInput{Body: d.M, Agent: ag, UnknownAgent: unknown})
	}, func(res *routes.EditResult) (string, *i18n.Spec) {
		return "success", named("TLS profile '%(name)s' saved", res.Saved)
	})
}

func (a *API) deleteTLSOption(c *gate.Call) (*editState, bool) {
	name, ok := strings.CutPrefix(c.Path(), tlsOptionPrefix)
	if !ok || name == "" || strings.Contains(name, "/") {
		return nil, c.RefuseWith(gate.NotFound())
	}
	query := c.Args()
	file, server := settings.PyStrip(query.Get("configFile")), settings.PyStrip(query.Get("server"))
	if st, missing := a.agentMissing(c, server); missing {
		return st, true
	}
	return a.entityEdit(c, server, "tls options delete", func(env *routes.EditEnv, ag *routes.SaveAgent, unknown bool, _ *agentcfg.Agent) (*routes.EditResult, error) {
		return routes.TLSOptionDelete(env, routes.TLSOptionInput{Name: name, ConfigFile: file, Force: forced(query.Get("force")), Agent: ag, UnknownAgent: unknown})
	}, func(res *routes.EditResult) (string, *i18n.Spec) {
		return "success", named("TLS profile '%(name)s' deleted", res.Deleted)
	})
}
