package agentsapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/agenterrors"
	"github.com/chr0nzz/traefik-manager/internal/agentproxy"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"go.yaml.in/yaml/v3"
)

func (st *proxied) routeType(c *gate.Call, method string) string {
	if _, ok := st.target.RawRoute(); !ok {
		return ""
	}
	if method == http.MethodGet {
		return routes.RouteType(c.Request().URL.Query().Get("protocol"))
	}
	sent, _ := st.savedBody()
	text, _ := sent.Protocol.(string)
	return routes.RouteType(text)
}

type savedBody struct {
	Content  string
	Protocol any
}

func (st *proxied) savedBody() (sent savedBody, ok bool) {
	ok = json.NewDecoder(bytes.NewReader(st.raw)).Decode(&sent) == nil
	return sent, ok
}

func holdsSections(content string) bool {
	if strings.TrimSpace(content) == "" {
		return false
	}
	var doc yaml.Node
	if yaml.Unmarshal([]byte(content), &doc) != nil || len(doc.Content) == 0 {
		return true
	}
	return doc.Content[0].Kind != yaml.ScalarNode && doc.Content[0].Kind != yaml.SequenceNode
}

func (a *API) guardSave(ctx context.Context, c *gate.Call, st *proxied, named string) *gate.Reply {
	if named != "" {
		return a.sameRoute(ctx, c, st, named)
	}
	if sent, ok := st.savedBody(); len(st.raw) == 0 || ok && !holdsSections(sent.Content) {
		return nil
	}
	types, no := a.typesOnAgent(ctx, c, st)
	if no != nil || len(types) < 2 {
		return no
	}
	resp, no := a.shownRoute(ctx, c, st, types[1])
	if no == nil && resp.Status == http.StatusOK && !otherRoute(resp, types[1]) {
		return nil
	}
	if no != nil {
		return no
	}
	params := map[string]any{"name": st.routeName(), "types": strings.ToUpper(strings.Join(types, ", ")), "field": "protocol"}
	r := answer(http.StatusConflict, map[string]any{"ok": false, "code": "route_type_needed", "params": params,
		"error": agenterrors.Render("route_type_needed", params, c.T())})
	return &r
}

func (a *API) typesOnAgent(ctx context.Context, c *gate.Call, st *proxied) ([]string, *gate.Reply) {
	id, _ := st.target.RawRoute()
	file, name, named := strings.Cut(id, "::")
	if !named {
		file, name = "", id
	}
	resp, no := a.askAgent(ctx, c, st, "/api/configs", "")
	if no != nil {
		return nil, no
	}
	budget := routes.NewBudget()
	files, ok := agentcfg.Texts(resp.Body, budget)
	if resp.Status != http.StatusOK || !ok {
		r := agentcfg.Unreachable(c, agentcfg.NotUsable)
		return nil, &r
	}
	found := map[string]bool{}
	for _, f := range files {
		if file != "" && f[0] != file && len(files) > 1 {
			continue
		}
		parsed, err := routes.ParseAgentText(ctx, budget, f[0], f[1])
		if err != nil {
			r := agentcfg.Unreachable(c, agentcfg.NotUsable)
			return nil, &r
		}
		for _, t := range routes.TypesNamed(parsed, name) {
			found[t] = true
		}
	}
	var types []string
	for _, t := range []string{"http", "tcp", "udp"} {
		if found[t] {
			types = append(types, t)
		}
	}
	return types, nil
}

func (a *API) askAgent(ctx context.Context, c *gate.Call, st *proxied, path, query string) (*reach.Response, *gate.Reply) {
	target, ok := agentproxy.Prepare(st.agent.URL, path, query)
	if !ok {
		r := agentcfg.Unreachable(c, &i18n.Spec{ID: "Invalid URL"})
		return nil, &r
	}
	req := st.agent.Request(http.MethodGet, "", nil)
	req.URL, req.MaxBody = target.URL, maxProxyAnswer
	delete(req.Header, "Content-Type")
	resp, err := a.Reach.Send(ctx, req)
	var r gate.Reply
	switch {
	case err != nil:
		r = sendFailed(c, st.agent, err, tr(c, "Cannot reach agent - check URL and network"))
	case isRedirect(resp):
		r = answer(502, map[string]any{"error": i18n.Render(agentcfg.RedirectSpec(resp.Status), c.T())})
	case resp.Status < 200 || resp.Status > 599:
		r = answer(502, map[string]any{"ok": false, "error": tr(c, "the agent answered HTTP %(status)s", p("status", int64(resp.Status)))})
	default:
		return resp, nil
	}
	return nil, &r
}

func (a *API) shownRoute(ctx context.Context, c *gate.Call, st *proxied, named string) (*reach.Response, *gate.Reply) {
	return a.askAgent(ctx, c, st, st.path, url.Values{"protocol": {named}}.Encode())
}

func (st *proxied) routeName() string {
	id, _ := st.target.RawRoute()
	if _, name, ok := strings.Cut(id, "::"); ok {
		return name
	}
	return id
}

func otherRoute(resp *reach.Response, named string) bool {
	if resp.Status != http.StatusOK {
		return false
	}
	shown, ok := decoded(resp.Body)
	proto, _ := shown.Get("proto")
	return !ok || proto != named
}

func typeUnsupported(c *gate.Call, st *proxied) gate.Reply {
	params := map[string]any{"name": st.routeName()}
	return answer(http.StatusConflict, map[string]any{"ok": false, "code": "route_type_unsupported", "params": params,
		"error": agenterrors.Render("route_type_unsupported", params, c.T())})
}

func (a *API) sameRoute(ctx context.Context, c *gate.Call, st *proxied, named string) *gate.Reply {
	resp, no := a.shownRoute(ctx, c, st, named)
	if no != nil {
		return no
	}
	var r gate.Reply
	switch {
	case resp.Status != http.StatusOK:
		r = a.passOn(c, st, resp)
	case otherRoute(resp, named):
		r = typeUnsupported(c, st)
	default:
		return nil
	}
	return &r
}
