package routesapi

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	toggleSuffix = "/toggle"
	deletePrefix = "/delete/"
)

func oneServer(agentID, server string) (id string, ok bool) {
	agentID, server = settings.PyStrip(agentID), settings.PyStrip(server)
	if agentID == "" {
		return server, true
	}
	return agentID, server == "" || server == agentID
}

func formServer(c *gate.Call, form url.Values) (id string, ok bool) {
	if id, ok = oneServer(form.Get("agent_id"), form.Get("server")); !ok {
		return "", c.RefuseField("server")
	}
	if id != "" && settings.PyStrip(form.Get("agent_id")) == "" {
		form.Set("agent_id", id)
	}
	return id, true
}

func toggleRouteID(c *gate.Call) (string, bool) {
	path := c.Path()
	if !strings.HasPrefix(path, rawPrefix) || !strings.HasSuffix(path, toggleSuffix) {
		return "", false
	}
	id := path[len(rawPrefix) : len(path)-len(toggleSuffix)]
	if id == "" {
		return "", false
	}
	return id, true
}

func deleteRouterID(c *gate.Call) (string, bool) {
	path := c.Path()
	if !strings.HasPrefix(path, deletePrefix) {
		return "", false
	}
	id := path[len(deletePrefix):]
	if id == "" || strings.Contains(id, "/") {
		return "", false
	}
	return id, true
}

func dictSetting(s yamlrt.Map, key string) (yamlrt.Map, bool) {
	v, _ := setting(s, key)
	if !settings.Truthy(v) {
		return yamlrt.Map{}, true
	}
	m, ok := v.(yamlrt.Map)
	return m, ok
}

type editState struct {
	held     *heldLog
	reply    gate.Reply
	res      *routes.EditResult
	writes   []routes.AgentWrite
	agent    *agentcfg.Agent
	budget   *routes.Budget
	base     yamlrt.Map
	ledger   yamlrt.Map
	isDelete bool
	note     *i18n.Spec
	level    string
	line     string
	pushes   bool
}

type editHandler struct {
	decide func(c *gate.Call) (*editState, bool)
	a      *API
}

func (h editHandler) Prepare(c *gate.Call) bool         { return true }
func (h editHandler) Limits(c *gate.Call) []*gate.Limit { return nil }

func (h editHandler) Decide(c *gate.Call) bool {
	st, ok := h.decide(c)
	if !ok {
		return false
	}
	c.State = st
	return true
}

func (h editHandler) Serve(c *gate.Call) gate.Reply {
	st := c.State.(*editState)
	st.held.replay(c)
	if st.res == nil {
		return st.reply
	}
	if err := h.a.commit(c, st); err != nil {
		st.held.replay(c)
		if r, refused := writeAnswer(err); refused {
			return r
		}
		if st.isDelete {
			c.Error().Print("Delete error")
			return mustJSON(500, map[string]any{"ok": false, "message": c.T().Gettext("Error deleting")})
		}
		c.Error().Printf("Toggle route error: %s", err.Error())
		return mustJSON(500, map[string]any{"ok": false, "message": err.Error()})
	}
	st.held.replay(c)
	if st.isDelete && h.a.Notify != nil {
		h.a.Notify.Add("warning", notify.Translated(&i18n.Spec{ID: "Route %(name)s deleted",
			Params: []i18n.Param{{Key: "name", Value: st.res.Deleted}}}), "config", true)
	}
	return mustJSON(st.res.Status, st.res.Body)
}

func mustJSON(status int, body map[string]any) gate.Reply {
	r, ok := jsonReply(status, body)
	if !ok {
		return gate.JSONReply(500, map[string]any{"ok": false})
	}
	return r
}

func (a *API) writeAgent(c *gate.Call, st *editState) error {
	if len(st.writes) == 0 {
		return nil
	}
	return a.agentClient(st.agent).WriteAll(c.Request().Context(), st.budget, st.writes, c.T())
}

func (a *API) saveLedger(was, next yamlrt.Map) error {
	return a.Settings.MergeDicts(yamlrt.Map{{Key: "managed_middlewares", Value: was}}, yamlrt.Map{{Key: "managed_middlewares", Value: next}})
}

func (a *API) commit(c *gate.Call, st *editState) error {
	if !st.res.LedgerFirst {
		return a.commitFiles(c, st)
	}
	if err := a.saveLedger(st.ledger, st.res.LedgerAfter); err != nil {
		return err
	}
	st.res.SaveLedger = false
	err := a.commitFiles(c, st)
	var partial *agentcfg.PartialError
	if err != nil && !errors.As(err, &partial) && len(st.writes) > 0 {
		switch a.arrived(c, st) {
		case arrivedAll:
			st.pushes = st.res.Status == 200
			return nil
		case arrivedSome:
			return err
		}
	}
	if err != nil && !errors.As(err, &partial) {
		if back := a.saveLedger(st.res.LedgerAfter, st.ledger); back != nil {
			c.Error().Printf("The record of the TLS profile could not be put back: %s", back)
		}
	}
	return err
}

const (
	arrivedNone = iota
	arrivedSome
	arrivedAll
)

func (a *API) arrived(c *gate.Call, st *editState) int {
	l, ok := a.agentClient(st.agent).List(context.WithoutCancel(c.Request().Context()), st.budget)
	if !ok {
		return arrivedSome
	}
	there := 0
	for _, w := range st.writes {
		if slices.Contains(l.Files, [2]string{w.Name, w.Content}) {
			there++
		}
	}
	switch there {
	case 0:
		return arrivedNone
	case len(st.writes):
		return arrivedAll
	}
	return arrivedSome
}

func (a *API) commitFiles(c *gate.Call, st *editState) error {
	err := st.res.Apply()
	st.held.replay(c)
	if err != nil {
		return err
	}
	if err := a.writeAgent(c, st); err != nil {
		return err
	}
	if st.res.SaveDisabled {
		if err := a.Settings.MergeDicts(yamlrt.Map{{Key: "disabled_routes", Value: st.base}},
			yamlrt.Map{{Key: "disabled_routes", Value: st.res.DisabledAfter}}); err != nil {
			return err
		}
	}
	if st.res.SaveLedger {
		if err := a.saveLedger(st.ledger, st.res.LedgerAfter); err != nil {
			return err
		}
	}
	st.pushes = st.res.Status == 200
	return nil
}

func (a *API) push(agentID, action string) {
	if a.Pushed != nil && action != "" {
		a.Pushed(agentID, action)
	}
}

type editInput struct {
	agentID string
	scope   string
	action  string
	curves  []string
	way     bool
}

func (a *API) lockedEdit(c *gate.Call, in editInput, run func(s yamlrt.Map, env *routes.EditEnv, ag *agentcfg.Agent, held *heldLog) (*editState, bool)) (*editState, bool) {
	if _, ok := a.readableSettings(); !ok {
		return nil, false
	}
	unknownAgent := false
	if in.agentID != "" {
		if rec, ok := a.agentByID(c, in.agentID); ok && rec == nil {
			unknownAgent = true
		}
	}
	scopes := []string{in.scope}
	if unknownAgent {
		scopes = []string{"config:local", in.scope}
	}
	version := a.versionOnce(c, in.agentID)
	if routes.MayNeedVersion(in.curves) {
		version()
	}
	held := &heldLog{}
	answered := func(r gate.Reply) (*editState, bool) { return &editState{held: held, reply: r}, true }
	release, err := a.editTurn(c.Request().Context(), in.agentID != "", scopes...)
	if err != nil {
		return answered(Busy(c, err))
	}
	kept := false
	defer func() {
		if !kept {
			release()
		}
	}()
	s, ok := a.readableSettings()
	if !ok {
		return nil, false
	}
	disabled, ok1 := dictSetting(s, "disabled_routes")
	ledger, ok2 := dictSetting(s, "managed_middlewares")
	if !ok1 {
		return answered(badRows(c, "disabled_routes"))
	}
	if !ok2 {
		return answered(badRows(c, "managed_middlewares"))
	}
	var ag *agentcfg.Agent
	if in.agentID != "" {
		rec, ok := a.agentByID(c, in.agentID)
		if !ok {
			return nil, false
		}
		if rec == nil && !unknownAgent {
			if st, missing := a.agentMissing(c, in.agentID); missing {
				return st, true
			}
			return nil, false
		}
		if rec != nil && unknownAgent {
			return answered(Busy(c, errSlots))
		}
		ag = rec
	}
	raw, ok := a.rawEnv(c, held)
	if !ok {
		return nil, false
	}
	raw.Keep = keepCount(s, a.Lookup)
	raw.Budget = routes.NewBudget()
	env := &routes.EditEnv{Raw: raw, Disabled: disabled, Ledger: ledger}
	st, ok := run(s, env, ag, held)
	if !ok {
		return nil, false
	}
	st.held, st.agent, st.base, st.ledger, st.budget = held, ag, disabled, ledger, raw.Budget
	if st.res != nil && !st.res.Writes() && len(st.writes) == 0 {
		st.reply = mustJSON(st.res.Status, st.res.Body)
		st.pushes = st.res.Status == 200
		st.res = nil
	}
	if st.res != nil && st.res.Status == 200 {
		if v := judgeCurves(version, st.res.NewCurves(st.writes)); v != nil && v.Refused {
			return answered(mustJSON(400, v.Body(c.T())))
		} else if v != nil {
			routes.AddWarning(st.res.Body, v.Text(c.T()))
		}
	}
	if st.res != nil && st.res.Status == 200 && !in.way {
		if no := a.guardWay(c, st, env, ag, ledger); no != nil {
			return answered(*no)
		}
	}
	target := in.agentID
	if ag == nil {
		target = ""
	}
	push := func() {
		if st.pushes {
			a.push(target, in.action)
		}
	}
	if st.res == nil {
		c.OnDone(push)
		return st, true
	}
	if no := st.res.Preflight(); no != nil {
		return answered(mustJSON(no.Status, no.Body))
	}
	if len(st.writes) > 0 && !a.agentClient(ag).Unchanged(c.Request().Context(), raw.Budget, st.writes) {
		return answered(mustJSON(routes.FileChanged(st.writes[0].Name, c.T()).Answer()))
	}
	kept = true
	c.OnDone(push)
	c.OnDone(release)
	return st, true
}

func (a *API) toggle(c *gate.Call) (*editState, bool) {
	id, ok := toggleRouteID(c)
	if !ok {
		return nil, c.RefuseWith(gate.NotFound())
	}
	b, ok := flaskjson.Forced(c)
	if !ok {
		return nil, false
	}
	d, ok := flaskjson.Object(c, b)
	if !ok {
		return nil, false
	}
	enable := settings.Truthy(d.Get("enable", true))
	agentID, isText := d.Get("agent_id", "").(string)
	if !isText {
		return nil, c.RefuseField("agent_id")
	}
	server, isText := d.Get("server", "").(string)
	if !isText && settings.Truthy(d.Get("server", "")) {
		return nil, c.RefuseField("server")
	}
	if agentID, ok = oneServer(agentID, server); !ok {
		return nil, c.RefuseField("server")
	}
	if st, missing := a.agentMissing(c, agentID); missing {
		return st, true
	}
	scope := "config:local"
	if agentID != "" {
		scope = "config:agent:" + agentID
	}
	protocol, _ := d.Get("protocol", "").(string)
	file, isText := d.Get("configFile", "").(string)
	if !isText && settings.Truthy(d.Get("configFile", "")) {
		return nil, c.RefuseField("configFile")
	}
	return a.lockedEdit(c, editInput{agentID: agentID, scope: scope, action: "route toggle"}, func(s yamlrt.Map, env *routes.EditEnv, ag *agentcfg.Agent, held *heldLog) (*editState, bool) {
		env.Raw.Protocol, env.Raw.File = routes.RouteType(protocol), settings.PyStrip(file)
		if ag != nil {
			r, err := routes.AgentToggle(env, a.agentLoad(c, ag, env.Raw.Budget), agentID, id, enable)
			if !planned(c, err) {
				return nil, false
			}
			return &editState{res: r.EditResult, writes: r.AgentWrites}, true
		}
		if agentID != "" {
			return a.agentMissing(c, agentID)
		}
		r, err := routes.Toggle(env, id, enable)
		if !planned(c, err) {
			return nil, false
		}
		return &editState{res: r}, true
	})
}

func formValues(c *gate.Call) (url.Values, bool) {
	fields, ok := c.Form()
	vals := url.Values{}
	for _, f := range fields {
		vals.Add(f[0], f[1])
	}
	return vals, ok
}

func planned(c *gate.Call, err error) bool {
	var bad *routes.BadInput
	if errors.As(err, &bad) {
		return c.Refuse(400, gate.CodeBadRequest, i18n.Render(bad.Spec, c.T()))
	}
	return err == nil
}

func namedState(sent string) *bool {
	switch strings.ToLower(settings.PyStrip(sent)) {
	case "true", "false":
		on := strings.EqualFold(settings.PyStrip(sent), "true")
		return &on
	}
	return nil
}

func (a *API) deleteRoute(c *gate.Call) (*editState, bool) {
	id, ok := deleteRouterID(c)
	if !ok {
		return nil, c.RefuseWith(gate.NotFound())
	}
	form, ok := formValues(c)
	if !ok {
		return nil, false
	}
	configFile := settings.PyStrip(form.Get("configFile"))
	agentID, ok := formServer(c, form)
	if !ok {
		return nil, false
	}
	if st, missing := a.agentMissing(c, agentID); missing {
		return st, true
	}
	scope := "config:local"
	if agentID != "" {
		scope = "config:agent:" + agentID
	}
	in := routes.DeleteInput{RouterID: id, ConfigFile: configFile, AgentID: agentID,
		Protocol: strings.ToLower(settings.PyStrip(form.Get("protocol"))), Enabled: namedState(form.Get("enabled")),
		KnownAgent: func(id string) bool {
			st, missing := a.agentMissing(c, id)
			return !missing || st.reply.Status != 404
		}}
	return a.lockedEdit(c, editInput{agentID: agentID, scope: scope, action: "route delete"}, func(s yamlrt.Map, env *routes.EditEnv, ag *agentcfg.Agent, held *heldLog) (*editState, bool) {
		if ag != nil {
			r, err := routes.AgentDelete(env, a.agentLoad(c, ag, env.Raw.Budget), agentID, in)
			if !planned(c, err) {
				return nil, false
			}
			return &editState{res: r.EditResult, writes: r.AgentWrites, isDelete: true}, true
		}
		if agentID != "" {
			return a.agentMissing(c, agentID)
		}
		r, err := routes.Delete(env, in)
		if !planned(c, err) {
			return nil, false
		}
		return &editState{res: r, isDelete: true}, true
	})
}
