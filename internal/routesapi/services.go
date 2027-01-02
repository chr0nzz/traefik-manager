package routesapi

import (
	"net/url"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	servicesPath    = "/api/services"
	servicePrefix   = servicesPath + "/"
	ownershipSuffix = "/ownership"
	liveServices    = "/api/traefik/services"
	serviceRow      = "managed_middlewares"
)

type serviceCall struct {
	agentID string
	query   url.Values
	body    yamlrt.Map
	raw     string
	refused bool
}

func readServiceCall(c *gate.Call) (in serviceCall, ok bool) {
	b, ok := flaskjson.Read(c)
	if !ok {
		return in, false
	}
	in.query = c.Args()
	d := flaskjson.AsDict(flaskjson.Silent(b))
	if !d.OK {
		in.refused = true
		return in, true
	}
	if in.body = d.M; len(d.M) > 0 {
		in.raw = string(c.Body)
	}
	in.agentID = in.query.Get("agent_id")
	if in.agentID == "" {
		v, _ := d.M.Get("agent_id")
		id, isText := v.(string)
		if in.refused = settings.Truthy(v) && !isText; !in.refused {
			in.agentID = id
		}
	}
	server := in.query.Get("server")
	if v, _ := d.M.Get("server"); server == "" && settings.Truthy(v) {
		if server, ok = v.(string); !ok {
			return in, c.RefuseField("server")
		}
	}
	if in.agentID, ok = oneServer(in.agentID, server); !ok {
		return in, c.RefuseField("server")
	}
	return in, true
}

func badBody(c *gate.Call) *editState {
	return &editState{held: &heldLog{}, reply: mustJSON(400, map[string]any{"ok": false, "error": c.T().Gettext("Invalid request body")})}
}

func serviceName(c *gate.Call, suffix string) (string, bool) {
	name, ok := strings.CutPrefix(c.Path(), servicePrefix)
	if !ok || !strings.HasSuffix(name, suffix) {
		return "", false
	}
	name = strings.TrimSuffix(name, suffix)
	return name, name != "" && !strings.HasPrefix(name, "/") && !strings.HasSuffix(name, "/") && !strings.Contains(name, "//")
}

func (a *API) protoPayload(c *gate.Call, kind string) (map[string]any, bool) {
	tc := a.client(c)
	var partial []bool
	out := map[string]any{}
	reachable, all := false, true
	for _, proto := range []string{"http", "tcp", "udp"} {
		res := tc.GetAll(c.Request().Context(), "/api/"+proto+"/"+kind, &partial)
		reachable, all = reachable || !res.None, all && !res.None
		out[proto] = []any{}
		if !res.None && settings.Truthy(res.Value) {
			out[proto] = traefikapi.Plain(res.Value)
		}
	}
	out["reachable"], out["complete"] = reachable, all && len(partial) == 0
	return out, true
}

type servicesView struct{ a *API }

type servicesState struct {
	out    map[string]any
	ledger yamlrt.Map
	stale  []string
	reply  *gate.Reply
}

func (h servicesView) Prepare(c *gate.Call) bool         { return true }
func (h servicesView) Limits(c *gate.Call) []*gate.Limit { return nil }

func (h servicesView) Decide(c *gate.Call) bool {
	st := &servicesState{}
	c.State = st
	in, ok := readServiceCall(c)
	if !ok {
		return false
	}
	if in.refused {
		return c.RefuseWith(badBody(c).reply)
	}
	s, ok := h.a.readableSettings()
	if !ok {
		return false
	}
	if st.ledger, ok = dictSetting(s, serviceRow); !ok {
		return c.RefuseWith(badRows(c, serviceRow))
	}
	if in.agentID == "" {
		if st.out, ok = h.a.protoPayload(c, "services"); !ok || !h.a.findStale(c, st) {
			return false
		}
	} else if !h.a.agentServices(c, in.agentID, st) {
		return false
	}
	if st.reply == nil {
		kept := yamlrt.Map{}
		for _, it := range st.ledger {
			if !slices.Contains(st.stale, it.Key) {
				kept = append(kept, it)
			}
		}
		st.out["ownedChildren"], st.out["ownedServices"] = routes.OwnedServices(kept, in.agentID)
	}
	return true
}

func (a *API) agentServices(c *gate.Call, id string, st *servicesState) bool {
	ag, ok := a.agentByID(c, id)
	if !ok {
		return false
	}
	if ag == nil {
		r := mustJSON(404, map[string]any{"ok": false, "error": c.T().Gettext("Agent not found")})
		st.reply = &r
		return true
	}
	resp, err := a.agentClient(ag).Reach.Send(c.Request().Context(), ag.Request("GET", liveServices, nil))
	if err != nil || resp.Status >= 300 && resp.Status < 400 {
		return c.RefuseWith(agentcfg.Unreachable(c, agentcfg.Failure(ag, resp, err)))
	}
	if resp.Status >= 400 {
		st.out = map[string]any{"http": []any{}, "tcp": []any{}, "udp": []any{}, "reachable": false}
		return true
	}
	var m yamlrt.Map
	if len(resp.Body) <= maxLiveAnswerSize && agentcfg.Charge(routes.NewBudget(), resp.Body) {
		v, _ := agentcfg.DecodeJSON(resp.Body)
		m, _ = v.(yamlrt.Map)
	}
	if m == nil {
		return c.RefuseWith(agentcfg.Unreachable(c, agentcfg.NotUsable))
	}
	st.out = map[string]any{}
	for _, it := range m {
		st.out[it.Key] = traefikapi.Plain(it.Value)
	}
	return true
}

func (a *API) findStale(c *gate.Call, st *servicesState) bool {
	if !routes.HasServiceRows(st.ledger) {
		return true
	}
	release, err := a.editTurn(c.Request().Context(), false, "config:local")
	if err != nil {
		return true
	}
	c.OnDone(release)
	s, ok1 := a.readableSettings()
	list, ok2 := configpaths.Current(a.pathsNow())
	if !ok1 || !ok2 {
		return false
	}
	files, ok := readConfigs(c.Request().Context(), list.Paths, routes.ReadFileContext)
	if !ok {
		return false
	}
	if slices.ContainsFunc(files, (*routes.Parsed).Broken) {
		return true
	}
	disabled, ok := dictSetting(s, "disabled_routes")
	if !ok {
		return false
	}
	if st.ledger, ok = dictSetting(s, serviceRow); !ok {
		return false
	}
	st.stale, err = routes.StaleServiceRows(st.ledger, disabled, files)
	return err == nil
}

func (h servicesView) Serve(c *gate.Call) gate.Reply {
	st := c.State.(*servicesState)
	if st.reply != nil {
		return *st.reply
	}
	if len(st.stale) > 0 {
		for _, key := range st.stale {
			c.Info().Printf("Dropping stale service ledger entry %s", settings.PyRepr(key))
		}
		if _, err := h.a.Settings.Modify(func(current yamlrt.Map) settings.Changes {
			now, _ := dictSetting(current, serviceRow)
			kept := yamlrt.Map{}
			for _, it := range now {
				if !slices.Contains(st.stale, it.Key) {
					kept = append(kept, it)
				}
			}
			return settings.Changes{{Key: serviceRow, Value: kept}}
		}); err != nil {
			c.Error().Printf("Stale service rows were not removed: %s", err)
		}
	}
	return mustJSON(200, st.out)
}

func (a *API) saveService(c *gate.Call) (*editState, bool) {
	in, ok := readServiceCall(c)
	if !ok {
		return nil, false
	}
	if in.refused {
		return badBody(c), true
	}
	return a.serviceEdit(c, in.agentID, "service save", func(env *routes.EditEnv, ag *routes.SaveAgent, unknown bool, _ *agentcfg.Agent) (*routes.EditResult, error) {
		return routes.ServiceSave(env, routes.ServiceSaveInput{Body: in.raw, Fields: in.body, Agent: ag, UnknownAgent: unknown})
	}, func(res *routes.EditResult) (string, *i18n.Spec, string) {
		return "success", named("Service %(name)s saved", res.Saved), "Service " + settings.PyRepr(res.Saved) + " saved"
	})
}

func (a *API) deleteService(c *gate.Call) (*editState, bool) {
	name, ok := serviceName(c, "")
	if !ok {
		return nil, c.RefuseWith(gate.NotFound())
	}
	in, ok := readServiceCall(c)
	if !ok {
		return nil, false
	}
	if in.refused {
		return badBody(c), true
	}
	return a.serviceEdit(c, in.agentID, "service delete", func(env *routes.EditEnv, ag *routes.SaveAgent, unknown bool, _ *agentcfg.Agent) (*routes.EditResult, error) {
		return routes.ServiceDelete(env, routes.ServiceInput{Name: name, Force: forced(in.query.Get("force")), Agent: ag, UnknownAgent: unknown})
	}, func(res *routes.EditResult) (string, *i18n.Spec, string) {
		return "warning", named("Service %(name)s deleted", res.Deleted), "Service " + settings.PyRepr(res.Deleted) + " deleted"
	})
}

func (a *API) ownService(c *gate.Call) (*editState, bool) {
	name, ok := serviceName(c, ownershipSuffix)
	if !ok {
		return nil, c.RefuseWith(gate.NotFound())
	}
	in, ok := readServiceCall(c)
	if !ok {
		return nil, false
	}
	if in.refused {
		return badBody(c), true
	}
	v, _ := in.body.Get("adopt")
	adopt := settings.Truthy(v)
	return a.serviceEdit(c, in.agentID, "", func(env *routes.EditEnv, ag *routes.SaveAgent, unknown bool, _ *agentcfg.Agent) (*routes.EditResult, error) {
		return routes.ServiceOwnership(env, routes.ServiceInput{Name: name, Adopt: adopt, Agent: ag, UnknownAgent: unknown})
	}, func(res *routes.EditResult) (string, *i18n.Spec, string) {
		done := "released"
		if adopt {
			done = "adopted"
		}
		return "", nil, "Service " + settings.PyRepr(res.Saved) + " " + done
	})
}

func (a *API) serviceEdit(c *gate.Call, agentID, action string, plan entityPlan, note func(res *routes.EditResult) (string, *i18n.Spec, string)) (*editState, bool) {
	var line string
	st, ok := a.entityEdit(c, agentID, action, plan, func(res *routes.EditResult) (string, *i18n.Spec) {
		level, spec, text := note(res)
		line = text
		return level, spec
	})
	if ok && line != "" {
		st.line = line + " by " + c.Remote()
	}
	return st, ok
}
