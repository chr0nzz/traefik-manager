package certsapi

import (
	"context"
	"errors"
	"log"
	"path/filepath"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/acmestore"
	"github.com/chr0nzz/traefik-manager/internal/agenterrors"
	"github.com/chr0nzz/traefik-manager/internal/backupsapi"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type State struct {
	Available bool
	Writable  bool
	Method    string
	Reason    *i18n.Spec
	Paths     []string
	Files     []string
}

func (s *State) body(c *gate.Call) map[string]any {
	reason := ""
	if s.Reason != nil {
		reason = i18n.Render(s.Reason, c.T())
	}
	paths := make([]any, len(s.Paths))
	for i, p := range s.Paths {
		paths[i] = p
	}
	return map[string]any{"available": s.Available, "writable": s.Writable, "restart_method": s.Method, "reason": reason, "paths": paths}
}

func (a *API) State(warn *log.Logger) (*State, bool) {
	list, ok := configpaths.Current(a.Routes.ConfigEnv())
	if !ok {
		return nil, false
	}
	s, ok := a.stores(warn, list.Paths)
	if !ok {
		return nil, false
	}
	out := &State{Files: s.files}
	resolve := s.resolve(warn)
	for _, p := range s.files {
		if p = resolve(p); p != "" && acmestore.IsFile(p) {
			out.Paths = append(out.Paths, p)
		}
	}
	out.Writable = len(out.Paths) > 0
	for _, p := range out.Paths {
		out.Writable = out.Writable && acmestore.Writable(p)
	}
	restart := a.Control.CanRestart()
	if restart {
		out.Method = a.Control.Method()
	}
	switch {
	case len(out.Paths) == 0 && s.refused != nil:
		out.Reason = &i18n.Spec{ID: "acme.json path refused: %(refused)s", Params: []i18n.Param{{Key: "refused", Value: s.refused}}}
	case len(out.Paths) == 0:
		out.Reason = &i18n.Spec{ID: "acme.json is not mounted"}
	case !out.Writable:
		out.Reason = &i18n.Spec{ID: "acme.json is mounted read only"}
	case !restart:
		out.Reason = &i18n.Spec{ID: "no restart method is configured, and Traefik only reads acme.json at startup"}
	}
	out.Available = out.Writable && restart
	return out, true
}

func (a *API) BackupStores(warn *log.Logger) (*backupsapi.CertStores, bool) {
	s, ok := a.State(warn)
	if !ok {
		return nil, false
	}
	return &backupsapi.CertStores{Available: s.Available, Reason: s.Reason, Paths: s.Paths, Files: s.Files}, true
}

func (a *API) manage(c *gate.Call) (gate.Reply, bool) {
	server := serverArg(c)
	if server == "" {
		s, ok := a.State(c.Warn())
		if !ok {
			return gate.Reply{}, false
		}
		return reply(200, s.body(c))
	}
	agent, ok := a.Routes.Agent(c, server)
	if !ok {
		return gate.Reply{}, false
	}
	if agent == nil {
		return failure(c, 404, &i18n.Spec{ID: "Unknown server"}), true
	}
	return agentState(c, agent)
}

func redirected(status int) *i18n.Spec {
	return &i18n.Spec{ID: "The agent URL answers with a redirect (HTTP %(status)s). Set it to the final URL, for example https:// instead of http://",
		Params: []i18n.Param{{Key: "status", Value: int64(status)}}}
}

func isRedirect(status int) bool { return status >= 300 && status < 400 }

func agentState(c *gate.Call, agent *routesapi.Agent) (gate.Reply, bool) {
	resp, err := agent.Send(c.Request().Context(), "GET", "/api/traefik/certs/status", nil)
	unavailable := func(reason string) (gate.Reply, bool) {
		return reply(200, map[string]any{"available": false, "writable": false, "restart_method": "", "paths": []any{}, "reason": reason})
	}
	text := func(id string, params ...i18n.Param) string {
		return i18n.Render(&i18n.Spec{ID: id, Params: params}, c.T())
	}
	if err != nil {
		return unavailable(text("Cannot reach agent: %(error)s", i18n.Param{Key: "error", Value: agent.FailureText(err, c.T())}))
	}
	answered := text("the agent answered HTTP %(status)s", i18n.Param{Key: "status", Value: int64(resp.Status)})
	switch {
	case isRedirect(resp.Status):
		return unavailable(text("Cannot reach agent: %(error)s", i18n.Param{Key: "error", Value: i18n.Render(redirected(resp.Status), i18n.Null)}))
	case resp.Status == 404:
		return unavailable(text("this agent is too old to manage certificates"))
	case resp.Status == 401:
		return unavailable(text("The agent refused the API key"))
	}
	res, _ := traefikapi.Decode(resp)
	body, isMap := orMap(res).(yamlrt.Map)
	if isMap {
		body = agenterrors.Localize(body, c.T())
	}
	if resp.Status != 200 {
		if detail, _ := body.Get("error"); isMap {
			if s, isText := detail.(string); isText && s != "" {
				return unavailable(s)
			}
		}
		return unavailable(answered)
	}
	if res.None || !isMap {
		return unavailable(answered)
	}
	out := traefikapi.Plain(body).(map[string]any)
	available, _ := body.Get("available")
	out["available"] = settings.Truthy(available)
	return reply(200, out)
}

func orMap(res traefikapi.Result) any {
	if res.None || !settings.Truthy(res.Value) {
		return yamlrt.Map{}
	}
	return res.Value
}

type removal struct {
	reply  *gate.Reply
	wanted []acmestore.Wanted
	state  *State
	agent  *routesapi.Agent
	server string
	held   heldLines
}

type heldLines []string

func (h *heldLines) Write(p []byte) (int, error) {
	*h = append(*h, strings.TrimSuffix(string(p), "\n"))
	return len(p), nil
}

type remover struct{ a *API }

func (h remover) Limits(c *gate.Call) []*gate.Limit { return nil }

func (h remover) Prepare(c *gate.Call) bool {
	b, ok := flaskjson.Read(c)
	c.State = b
	return ok
}

func field(c *gate.Call, m yamlrt.Map, key string) (string, bool) {
	v, has := m.Get(key)
	if !has {
		return "", true
	}
	switch v.(type) {
	case yamlrt.Map, []any:
		return "", c.RefuseField(key)
	}
	return settings.PyStr(v), true
}

func wanted(c *gate.Call, v any) ([]acmestore.Wanted, bool) {
	if !settings.Truthy(v) {
		return nil, true
	}
	var items []any
	switch x := v.(type) {
	case []any:
		items = x
	case string, yamlrt.Map:
	default:
		return nil, c.RefuseField("certs")
	}
	var out []acmestore.Wanted
	for _, item := range items {
		m, ok := item.(yamlrt.Map)
		if main, _ := m.Get("main"); !ok || !settings.Truthy(main) {
			continue
		}
		resolver, ok1 := field(c, m, "resolver")
		main, ok2 := field(c, m, "main")
		if !ok1 || !ok2 {
			return nil, false
		}
		out = append(out, acmestore.Wanted{Resolver: resolver, Main: main})
	}
	return out, true
}

func (h remover) Decide(c *gate.Call) bool {
	v := flaskjson.Silent(c.State.(flaskjson.Body))
	data, isMap := v.(yamlrt.Map)
	if !isMap && settings.Truthy(v) {
		return c.RefuseObject()
	}
	r := &removal{}
	c.State = r
	done := func(answer gate.Reply) bool {
		r.reply = &answer
		return true
	}
	server, ok := field(c, data, "server")
	if !ok {
		return false
	}
	certs, _ := data.Get("certs")
	if r.wanted, ok = wanted(c, certs); !ok {
		return false
	}
	if len(r.wanted) == 0 {
		return done(failure(c, 400, &i18n.Spec{ID: "Nothing was selected"}))
	}
	if r.server = settings.PyStrip(server); r.server != "" {
		if r.agent, ok = h.a.Routes.Agent(c, r.server); !ok {
			return false
		}
		if r.agent == nil {
			return done(failure(c, 404, &i18n.Spec{ID: "Unknown server"}))
		}
		return true
	}
	if r.state, ok = h.a.State(log.New(&r.held, "", 0)); !ok {
		return false
	}
	if !r.state.Available {
		return done(failure(c, 403, r.state.Reason))
	}
	for _, p := range r.state.Paths {
		if acmestore.TooLarge(p) {
			return done(failure(c, 409, &i18n.Spec{ID: "%(file)s is too large or too deeply nested to be edited here.",
				Params: []i18n.Param{{Key: "file", Value: filepath.Base(p)}}}))
		}
	}
	return true
}

func (h remover) Serve(c *gate.Call) gate.Reply {
	r := c.State.(*removal)
	for _, line := range r.held {
		c.Warn().Print(line)
	}
	if r.reply != nil {
		return *r.reply
	}
	scope := traefikctl.HostScope
	if r.agent != nil {
		scope = traefikctl.AgentScope(r.server)
	}
	slot, wait := h.a.Limits.Take(c.Remote(), scope, traefikctl.Now(c))
	if wait > 0 {
		return traefikctl.Refusal(c, wait)
	}
	restarted := false
	defer func() {
		if !restarted {
			h.a.Limits.GiveBack(slot)
		}
	}()
	if r.agent != nil {
		var out gate.Reply
		out, restarted = agentRemove(c, r)
		return out
	}
	var out gate.Reply
	out, restarted = h.a.remove(c, r)
	return out
}

func requestBody(wanted []acmestore.Wanted) []byte {
	var b strings.Builder
	b.WriteString(`{"certs": [`)
	for i, w := range wanted {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(`{"resolver": ` + notify.PyJSONDump(w.Resolver) + `, "main": ` + notify.PyJSONDump(w.Main) + `}`)
	}
	b.WriteString("]}")
	return []byte(b.String())
}

func badGateway(text string) gate.Reply {
	return gate.JSONReply(502, map[string]any{"error": text})
}

func agentRemove(c *gate.Call, r *removal) (gate.Reply, bool) {
	resp, err := r.agent.Send(context.WithoutCancel(c.Request().Context()), "POST", "/api/traefik/certs/delete", requestBody(r.wanted))
	if err != nil {
		return badGateway(r.agent.FailureText(err, c.T())), false
	}
	if isRedirect(resp.Status) {
		return badGateway(i18n.Render(redirected(resp.Status), i18n.Null)), false
	}
	res, _ := traefikapi.Decode(resp)
	if res.None {
		text := flaskjson.PyJSONError(resp.Body)
		if text == "" {
			text = "The agent answer cannot be read"
		}
		return badGateway(text), false
	}
	restarted := false
	value := orMap(res)
	if body, ok := value.(yamlrt.Map); ok {
		flag, _ := body.Get("restarted")
		restarted = flag == true
		value = agenterrors.Localize(body, c.T())
	}
	out, ok := reply(resp.Status, traefikapi.Plain(value))
	if !ok {
		return badGateway("The agent answer cannot be read"), restarted
	}
	return out, restarted
}

func (a *API) store(c *gate.Call) *acmestore.Store {
	return &acmestore.Store{BackupDir: a.Paths.BackupFolder(), Now: a.Now, Warn: c.Warn(), Error: c.Error()}
}

func (a *API) remove(c *gate.Call, r *removal) (gate.Reply, bool) {
	removed, saved, err := a.store(c).RemoveMany(r.state.Paths, r.wanted)
	var problem *acmestore.Error
	switch {
	case errors.As(err, &problem) && problem.Partial:
		reason := a.Control.Restart(c.Request().Context(), c.Info(), c.Error())
		english := problem.Error()
		c.Error().Printf("Certificate removal stopped partway: %s", english)
		a.Notify.Add("error", notify.Translated(&i18n.Spec{ID: "Certificate removal stopped partway: %(error)s",
			Params: []i18n.Param{{Key: "error", Value: english}}}), "traefik", true)
		return gate.JSONReply(500, map[string]any{"error": i18n.Render(problem.Spec, c.T()), "removed": int64(problem.Removed), "partial": true,
			"backup": base(problem.Backup), "restarted": reason == nil, "restart_error": shown(c, reason)}), reason == nil
	case errors.As(err, &problem):
		return failure(c, problem.Status, problem.Spec), false
	case err != nil:
		c.Error().Printf("acme.json write failed")
		return failure(c, 500, &i18n.Spec{ID: "Could not write acme.json: %(error)s", Params: []i18n.Param{{Key: "error", Value: acmestore.OSText(err)}}}), false
	case removed == 0:
		return failure(c, 404, &i18n.Spec{ID: "No matching certificate was found"}), false
	}
	reason := a.Control.Restart(c.Request().Context(), c.Info(), c.Error())
	c.Info().Printf("Removed %d certificate(s) from acme.json, backup at %s", removed, saved)
	many := "%(num)d certificates removed from acme.json"
	a.Notify.Add("warning", notify.Translated(&i18n.Spec{ID: "%(num)d certificate removed from acme.json", Plural: &many, N: int64(removed)}), "traefik", true)
	return gate.JSONReply(200, map[string]any{"ok": true, "removed": int64(removed), "backup": base(saved),
		"restarted": reason == nil, "restart_error": shown(c, reason)}), reason == nil
}

func base(path string) string {
	if path == "" {
		return ""
	}
	return filepath.Base(path)
}

func shown(c *gate.Call, spec *i18n.Spec) string {
	if spec == nil {
		return ""
	}
	return i18n.Render(spec, c.T())
}
