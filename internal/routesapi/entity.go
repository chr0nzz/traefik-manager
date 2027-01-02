package routesapi

import (
	"errors"
	"io/fs"
	"net/http"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type entityHandler struct {
	editHandler
	log  string
	text string
	key  string
}

func (h entityHandler) Serve(c *gate.Call) gate.Reply {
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
		c.Error().Print(h.log)
		msg := c.T().Gettext(h.text)
		var partial *agentcfg.PartialError
		if errors.As(err, &partial) {
			c.Error().Print(partial.Error())
			msg = i18n.Render(&i18n.Spec{ID: "%(saved)s was saved, but %(file)s could not be changed. Check that file by hand.",
				Params: []i18n.Param{{Key: "saved", Value: partial.Saved}, {Key: "file", Value: partial.Failed}}}, c.T())
		}
		return mustJSON(500, map[string]any{"ok": false, orKey(h.key): msg})
	}
	st.held.replay(c)
	if st.line != "" {
		c.Info().Print(st.line)
	}
	if st.note != nil && h.a.Notify != nil {
		h.a.Notify.Add(st.level, notify.Translated(st.note), "config", true)
	}
	return mustJSON(st.res.Status, st.res.Body)
}

func orKey(key string) string {
	if key == "" {
		return "message"
	}
	return key
}

func named(id, name string) *i18n.Spec {
	return &i18n.Spec{ID: id, Params: []i18n.Param{{Key: "name", Value: name}}}
}

func scopeOf(agentID string) string {
	if agentID == "" {
		return "config:local"
	}
	return "config:agent:" + agentID
}

func (a *API) entryPoints(c *gate.Call, s yamlrt.Map, ag *agentcfg.Agent, budget *routes.Budget) (points []routes.EntryPoint, known bool) {
	text, known := a.staticText(c, s, ag, budget)
	if !known {
		return nil, false
	}
	return routes.EntryPointsOf(text)
}

func (a *API) staticText(c *gate.Call, s yamlrt.Map, ag *agentcfg.Agent, budget *routes.Budget) (text string, known bool) {
	if ag != nil {
		body, status := a.agentAnswer(c, ag, "/api/static", budget)
		v, _ := body.Get("content")
		text, sent := v.(string)
		return text, sent || status == http.StatusNotFound
	}
	path, ok := a.staticPath(c, s)
	if !ok || !strings.HasPrefix(path, "/") {
		return "", true
	}
	raw, err := fileio.ReadRegular(path, maxLiveAnswerSize)
	if err != nil || !utf8.Valid(raw) {
		return "", errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.EISDIR)
	}
	return string(raw), true
}

type entityPlan func(env *routes.EditEnv, ag *routes.SaveAgent, unknown bool, rec *agentcfg.Agent) (*routes.EditResult, error)

func (a *API) entityEdit(c *gate.Call, agentID, action string, plan entityPlan, note func(res *routes.EditResult) (string, *i18n.Spec)) (*editState, bool) {
	return a.entityEditIn(c, editInput{agentID: agentID, scope: scopeOf(agentID), action: action}, plan, note)
}

func (a *API) entityEditIn(c *gate.Call, in editInput, plan entityPlan, note func(res *routes.EditResult) (string, *i18n.Spec)) (*editState, bool) {
	agentID := in.agentID
	return a.lockedEdit(c, in, func(s yamlrt.Map, env *routes.EditEnv, ag *agentcfg.Agent, held *heldLog) (*editState, bool) {
		var target *routes.SaveAgent
		if ag != nil {
			target = a.saveAgent(c, ag, agentID, env.Raw.Budget)
		}
		env.EntryPoints = func() ([]routes.EntryPoint, bool) { return a.entryPoints(c, s, ag, env.Raw.Budget) }
		r, err := plan(env, target, agentID != "" && ag == nil, ag)
		if !planned(c, err) {
			return nil, false
		}
		st := &editState{res: r, writes: r.AgentWrites}
		if r.Status == 200 {
			st.level, st.note = note(r)
		}
		return st, true
	})
}
