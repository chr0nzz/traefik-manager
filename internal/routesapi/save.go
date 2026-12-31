package routesapi

import (
	"errors"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type saveHandler struct{ a *API }

func (h saveHandler) Prepare(c *gate.Call) bool         { return true }
func (h saveHandler) Limits(c *gate.Call) []*gate.Limit { return nil }
func (h saveHandler) Decide(c *gate.Call) bool {
	return editHandler{decide: h.a.saveRoute, a: h.a}.Decide(c)
}

func (h saveHandler) Serve(c *gate.Call) gate.Reply {
	st := c.State.(*editState)
	if st.res != nil && st.res.HasMark && st.res.LogMark <= len(st.held.lines) {
		tail := append([]heldLine(nil), st.held.lines[st.res.LogMark:]...)
		st.held.lines = st.held.lines[:st.res.LogMark]
		st.res.AfterBackup = func() {
			st.held.lines = append(st.held.lines, tail...)
			st.res.AfterBackup = nil
		}
	}
	st.held.replay(c)
	if st.res == nil {
		return st.reply
	}
	if err := h.a.commitSave(c, st); err != nil {
		st.held.replay(c)
		if r, refused := writeAnswer(err); refused {
			return r
		}
		c.Error().Print("Error saving configuration")
		var partial *agentcfg.PartialError
		if errors.As(err, &partial) {
			c.Error().Print(partial.Error())
			return mustJSON(500, map[string]any{"ok": false, "message": i18n.Render(&i18n.Spec{
				ID:     "The route was saved in %(saved)s, but the old one could not be removed from %(file)s. Remove it there by hand.",
				Params: []i18n.Param{{Key: "saved", Value: partial.Saved}, {Key: "file", Value: partial.Failed}}}, c.T())})
		}
		return mustJSON(500, map[string]any{"ok": false, "message": c.T().Gettext("Error saving configuration")})
	}
	st.held.replay(c)
	if st.res.Saved != "" && h.a.Notify != nil {
		id := "Route %(name)s created"
		if st.res.Edited {
			id = "Route %(name)s updated"
		}
		h.a.Notify.Add("success", notify.Translated(&i18n.Spec{ID: id,
			Params: []i18n.Param{{Key: "name", Value: st.res.Saved}}}), "config", true)
	}
	return mustJSON(st.res.Status, st.res.Body)
}

func (a *API) saveRoute(c *gate.Call) (*editState, bool) {
	form, ok := formValues(c)
	if !ok {
		return nil, false
	}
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
	return a.lockedEdit(c, editInput{agentID: agentID, scope: scope, action: "route save", curves: curveWords(form.Get("stCurvePreferences") + " " + form.Get("tcpStCurvePreferences"))}, func(s yamlrt.Map, env *routes.EditEnv, ag *agentcfg.Agent, held *heldLog) (*editState, bool) {
		if ag == nil && agentID != "" {
			return a.agentMissing(c, agentID)
		}
		in := routes.SaveInput{Form: form, Settings: s}
		if ag != nil {
			in.Agent = &routes.SaveAgent{ID: agentID, Load: a.agentLoad(c, ag, env.Raw.Budget)}
		}
		r, err := routes.Save(env, in)
		if !planned(c, err) {
			return nil, false
		}
		return &editState{res: r, writes: r.AgentWrites}, true
	})
}

func (a *API) commitSave(c *gate.Call, st *editState) error {
	var undo [][3]any
	merge := func(key string, from, to yamlrt.Map) error {
		err := a.Settings.MergeDicts(yamlrt.Map{{Key: key, Value: from}}, yamlrt.Map{{Key: key, Value: to}})
		if err == nil {
			undo = append(undo, [3]any{key, to, from})
		}
		return err
	}
	err := st.res.ApplyAround(func() error {
		st.held.replay(c)
		if st.res.SaveLedger {
			if err := merge("managed_middlewares", st.ledger, st.res.LedgerAfter); err != nil {
				return err
			}
		}
		if st.res.SaveDisabled {
			if err := merge("disabled_routes", st.base, st.res.DisabledAfter); err != nil {
				return err
			}
		}
		return a.writeAgent(c, st)
	})
	var partial *agentcfg.PartialError
	if err != nil && !errors.As(err, &partial) {
		for _, u := range undo {
			key := u[0].(string)
			if back := a.Settings.MergeDicts(yamlrt.Map{{Key: key, Value: u[1]}}, yamlrt.Map{{Key: key, Value: u[2]}}); back != nil {
				c.Error().Printf("%s in %s could not be put back after a failed save: %v", key, i18n.SettingsFile(), back)
			}
		}
	}
	st.pushes = err == nil && st.res.Status == 200
	st.held.replay(c)
	return err
}
