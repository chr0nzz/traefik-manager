package agentsapi

import (
	"encoding/json"
	"net/http"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/certusage"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func (a *API) CertUsage(c *gate.Call, id string) (*certusage.Input, *gate.Reply, bool) {
	ag := a.find(id)
	if ag == nil {
		no := answer(404, map[string]any{"error": tr(c, "Unknown server")})
		return nil, &no, true
	}
	ctx := c.Request().Context()
	resp, err := a.Reach.Send(ctx, ag.Request("GET", "/api/traefik/certs", nil))
	if err != nil || resp.Status >= 300 {
		no := agentcfg.Unreachable(c, agentcfg.Failure(ag, resp, err))
		return nil, &no, true
	}
	var listed yamlrt.Map
	if agentcfg.Charge(routes.NewBudgetOf(maxResolverBudget), resp.Body) {
		v, _ := agentcfg.DecodeJSON(resp.Body)
		listed, _ = v.(yamlrt.Map)
	}
	found, _ := listed.Get("certs")
	certs, isList := found.([]any)
	if listed == nil || found != nil && !isList {
		no := agentcfg.Unreachable(c, agentcfg.NotUsable)
		return nil, &no, true
	}
	v, no, ok := a.view(c, ag, id)
	if no != nil && no.Status == http.StatusInternalServerError {
		var said struct {
			Error string `json:"error"`
		}
		json.Unmarshal(no.Body, &said)
		*no = agentcfg.Unreachable(c, said.Error)
	}
	if !ok || no != nil {
		return nil, no, ok
	}
	in := &certusage.Input{Certs: make([]any, 0, len(certs)), Apps: v.Out.Apps, RoutersOK: len(v.Problems) == 0, ConfigsOK: len(v.Problems) == 0}
	for _, cert := range certs {
		if m, isMap := plain(cert).(map[string]any); isMap {
			in.Certs = append(in.Certs, m)
		}
	}
	for _, f := range v.List.Files {
		in.Configs = append(in.Configs, f.Display)
	}
	resp, err = a.Reach.Send(ctx, ag.Request("GET", "/api/static", nil))
	if err == nil && resp.Status == 200 && agentcfg.Charge(routes.NewBudgetOf(maxResolverBudget), resp.Body) {
		v, _ := agentcfg.DecodeJSON(resp.Body)
		static, _ := v.(yamlrt.Map)
		content, _ := static.Get("content")
		text, _ := content.(string)
		in.Resolvers, in.Known = routes.CertResolversOf(text)
	}
	return in, nil, true
}
