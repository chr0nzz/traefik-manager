package routesapi

import (
	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type Edit struct {
	a  *API
	st *editState
}

type EditTarget struct {
	Env     *routes.EditEnv
	Agent   *Agent
	Save    *routes.SaveAgent
	Unknown bool
}

func (a *API) PlanEdit(c *gate.Call, agentID string, plan func(t EditTarget) (*routes.EditResult, bool)) (*Edit, bool) {
	in := editInput{agentID: agentID, scope: scopeOf(agentID)}
	st, ok := a.lockedEdit(c, in, func(_ yamlrt.Map, env *routes.EditEnv, rec *agentcfg.Agent, _ *heldLog) (*editState, bool) {
		t := EditTarget{Env: env, Unknown: agentID != "" && rec == nil}
		if rec != nil {
			t.Agent = &Agent{rec: rec, to: a.Reach}
			t.Save = a.saveAgent(c, rec, agentID, env.Raw.Budget)
		}
		res, ok := plan(t)
		if !ok {
			return nil, false
		}
		return &editState{res: res, writes: res.AgentWrites}, true
	})
	return &Edit{a: a, st: st}, ok
}

func (e *Edit) Replay(c *gate.Call) { e.st.held.replay(c) }

func (e *Edit) Answer() (gate.Reply, bool) {
	if e.st == nil || e.st.res != nil {
		return gate.Reply{}, false
	}
	return e.st.reply, true
}

func (e *Edit) File() string { return e.st.res.Saved }

func (e *Edit) Apply(c *gate.Call) error {
	defer e.st.held.replay(c)
	return e.a.commit(c, e.st)
}
