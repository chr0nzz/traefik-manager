package staticapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/backupsapi"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/middlewaresapi"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/staticedit"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	agentStatic  = "/api/static"
	installNote  = "plugin install"
	staticMissed = "Static config not found"
)

type installer struct{ a *API }

type install struct {
	reply  *gate.Reply
	held   later
	what   *middlewaresapi.PluginInstall
	server string
	file   string
	old    string
	was    string
	text   string
	agent  *routesapi.Agent
	edit   *routesapi.Edit
	backup *backupsapi.Backup
}

func (h installer) Limits(c *gate.Call) []*gate.Limit { return nil }

func (h installer) Prepare(c *gate.Call) bool {
	b, ok := flaskjson.Read(c)
	c.State = b
	return ok
}

func notOK(c *gate.Call, status int, spec *i18n.Spec) *gate.Reply {
	r := gate.JSONReply(status, map[string]any{"ok": false, "error": i18n.Render(spec, c.T())})
	return &r
}

func text(req yamlrt.Map, key string) (string, bool) {
	v, _ := req.Get(key)
	if !settings.Truthy(v) {
		return "", true
	}
	s, ok := v.(string)
	return s, ok
}

func installServer(c *gate.Call, req yamlrt.Map) string {
	vals := c.Args()
	for _, name := range []string{"server", "agent_id"} {
		if v, _ := req.Get(name); settings.Truthy(v) {
			return settings.PyStrip(settings.PyStr(v))
		}
	}
	return settings.PyStrip(vals.Get("server") + vals.Get("agent_id"))
}

func (h installer) Decide(c *gate.Call) bool {
	req, ok := request(c)
	s := &install{}
	c.State = s
	static, ok1 := text(req, "static_yaml")
	mw, ok2 := text(req, "middleware_yaml")
	file, ok3 := text(req, "middleware_file")
	if !ok || !ok1 || !ok2 || !ok3 {
		s.reply = notOK(c, 400, &i18n.Spec{ID: "Invalid request body"})
		return true
	}
	what, problem := middlewaresapi.ReadInstall(static, mw)
	var unread *i18n.Spec
	if problem != nil && problem.ID == middlewaresapi.StaticSyntax {
		unread = problem
		what = &middlewaresapi.PluginInstall{}
		what.Middlewares, problem = middlewaresapi.ReadMiddlewares(mw)
	}
	if problem != nil {
		s.reply = notOK(c, 400, problem)
		return true
	}
	s.what, s.server = what, installServer(c, req)
	edit, ok := h.a.Routes.PlanEdit(c, s.server, func(t routesapi.EditTarget) (*routes.EditResult, bool) {
		return h.a.planInstall(c, s, t, settings.PyStrip(file), unread)
	})
	s.edit = edit
	if !ok {
		return false
	}
	if r, answered := edit.Answer(); answered && s.reply == nil {
		s.reply = &r
	}
	return true
}

func (a *API) planInstall(c *gate.Call, s *install, t routesapi.EditTarget, file string, unread *i18n.Spec) (*routes.EditResult, bool) {
	refuse := func(status int, id string, params ...i18n.Param) (*routes.EditResult, bool) {
		s.reply = notOK(c, status, &i18n.Spec{ID: id, Params: params})
		return &routes.EditResult{}, true
	}
	if t.Unknown {
		return refuse(404, "Agent not found")
	}
	s.agent = t.Agent
	planned, refused := a.planStatic(c, s, refuse)
	if refused {
		return &routes.EditResult{}, true
	}
	res, err := routes.InstallMiddlewares(t.Env, routes.PluginMiddlewares{Defs: s.what.Middlewares, File: file, Agent: t.Save})
	if err != nil {
		var bad *routes.BadInput
		if errors.As(err, &bad) {
			s.reply = notOK(c, 400, bad.Spec)
			return &routes.EditResult{}, true
		}
		return nil, false
	}
	if res.Status != http.StatusOK {
		body := map[string]any{"ok": false, "error": res.Body["message"]}
		if code, coded := res.Body["code"]; coded {
			body["code"] = code
		}
		r := gate.JSONReply(res.Status, body)
		s.reply = &r
		return &routes.EditResult{}, true
	}
	if unread != nil {
		s.reply = notOK(c, 400, unread)
		return &routes.EditResult{}, true
	}
	if !planned {
		return nil, false
	}
	res.Pending = true
	return res, true
}

type refusal func(status int, id string, params ...i18n.Param) (*routes.EditResult, bool)

func (a *API) planStatic(c *gate.Call, s *install, refuse refusal) (planned, refused bool) {
	if s.agent != nil {
		text, status, why := readAgentStatic(c.Request().Context(), s.agent, c.T())
		if why != nil {
			refuse(502, "Cannot reach agent: %(error)s", param("error", why))
			return false, true
		}
		if status != http.StatusOK {
			refuse(404, "Static config not available on this agent")
			return false, true
		}
		s.old = text
	} else {
		p, ok := a.place(log.New(&s.held, "", 0))
		if !ok {
			return false, false
		}
		if p.refused != nil || !p.exists() {
			refuse(404, staticMissed)
			return false, true
		}
		s.file = pypath.Realpath(p.path)
		if a.Paths.Env().IsOwnState(s.file) {
			refuse(403, "Static config path is outside allowed directories")
			return false, true
		}
		var why string
		if s.old, why = readShown(s.file); why != "" {
			refuse(409, unreadMsg, param("file", configpaths.Basename(s.file)), param("error", why))
			return false, true
		}
		s.was = printOf(s.file)
		if s.backup, ok = a.Backups.BeforeWrite(s.file); !ok {
			r := noBackup(c, s.file)
			s.reply = &r
			return false, true
		}
	}
	list := make([]staticedit.Plugin, len(s.what.Plugins))
	for i, p := range s.what.Plugins {
		list[i] = staticedit.Plugin{Name: p.Name, Data: p.Data}
	}
	var err error
	s.text, err = staticedit.Install(staticedit.NewBudget(), s.old, list)
	var no *staticedit.Refusal
	if errors.As(err, &no) {
		s.reply = notOK(c, no.Status, no.Spec)
		return false, true
	}
	return err == nil, false
}

func readAgentStatic(ctx context.Context, ag *routesapi.Agent, t *i18n.Translations) (text string, status int, why any) {
	resp, err := ag.Send(ctx, http.MethodGet, agentStatic, nil)
	if err != nil {
		return "", 0, ag.FailureText(err, t)
	}
	if resp.Status != http.StatusOK {
		return "", resp.Status, nil
	}
	if len(resp.Body) > maxFile {
		return "", 0, agentcfg.NotUsable
	}
	v, _ := agentcfg.DecodeJSON(resp.Body)
	m, _ := v.(yamlrt.Map)
	content, _ := m.Get("content")
	text, ok := content.(string)
	if !ok {
		return "", 0, agentcfg.NotUsable
	}
	return text, http.StatusOK, nil
}

func writeAgentStatic(ctx context.Context, ag *routesapi.Agent, text string) bool {
	body := []byte(`{"content": ` + notify.PyJSONDump(text) + `}`)
	resp, err := ag.Send(context.WithoutCancel(ctx), http.MethodPost, agentStatic, body)
	return err == nil && resp.Status == http.StatusOK
}

func (h installer) Serve(c *gate.Call) gate.Reply {
	s := c.State.(*install)
	s.held.warn(c)
	if s.edit != nil {
		s.edit.Replay(c)
	}
	if s.reply != nil {
		return *s.reply
	}
	fail := func(status int, id string, params ...i18n.Param) gate.Reply {
		if status == http.StatusInternalServerError {
			c.Error().Print("Failed to save plugin to static config")
		}
		return *notOK(c, status, &i18n.Spec{ID: id, Params: params})
	}
	if s.agent != nil {
		now, status, why := readAgentStatic(c.Request().Context(), s.agent, c.T())
		if why != nil || status != http.StatusOK || now != s.old {
			return fail(409, "The static config of the agent changed or could not be read again, so nothing was saved")
		}
		if !writeAgentStatic(c.Request().Context(), s.agent, s.text) {
			return fail(502, "Agent rejected the static config write")
		}
	} else {
		if printOf(s.file) != s.was {
			return fail(409, changedMsg, param("file", configpaths.Basename(s.file)))
		}
		if err := s.backup.Create(c, s.file); err != nil {
			return fail(500, "The plugin could not be saved, so nothing was changed")
		}
		if err := fileio.WriteThroughIf(s.file, []byte(s.text), h.a.Paths.Env().IsOwnState, c.Info()); err != nil {
			c.Error().Print(err.Error())
			return fail(500, "The plugin could not be saved, so nothing was changed")
		}
	}
	if err := s.edit.Apply(c); err != nil {
		c.Error().Print(err.Error())
		if !s.undo(c, h.a.Paths.Env().IsOwnState) {
			return fail(500, "The plugin was saved, but the middleware was not. Remove the plugin from the static config by hand, or add the middleware yourself")
		}
		return fail(500, "The middleware could not be saved, so the plugin was not installed")
	}
	h.a.done(s)
	names := make([]any, len(s.what.Plugins))
	for i, p := range s.what.Plugins {
		names[i] = p.Name
	}
	body := map[string]any{"ok": true, "plugins": names}
	if len(s.what.Middlewares) > 0 {
		body["middleware_file"] = s.edit.File()
	}
	return gate.JSONReply(200, body)
}

func (s *install) undo(c *gate.Call, refused func(string) bool) bool {
	if s.agent != nil {
		return writeAgentStatic(c.Request().Context(), s.agent, s.old)
	}
	return fileio.WriteThroughIf(s.file, []byte(s.old), refused, c.Info()) == nil
}

func (a *API) done(s *install) {
	names := make([]string, len(s.what.Plugins))
	for i, p := range s.what.Plugins {
		names[i] = p.Name
	}
	a.Notify.Add("success", notify.Translated(&i18n.Spec{ID: "Plugin installed: %(names)s", Params: []i18n.Param{param("names", strings.Join(names, ", "))}}), "config", true)
	if s.server != "" {
		a.Backups.AutoPushAgent(s.server, installNote)
		return
	}
	a.Backups.AutoPush(installNote)
}
