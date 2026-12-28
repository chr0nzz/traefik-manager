package agentsapi

import (
	"context"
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
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func rawRoute(path string) (id string, ok bool) {
	rest, found := strings.CutPrefix(path, "/api/routes/")
	if !found {
		return "", false
	}
	return strings.CutSuffix(rest, "/raw")
}

func (st *proxied) routeType(c *gate.Call, method string) string {
	if _, ok := rawRoute(st.path); !ok {
		return ""
	}
	if method == http.MethodGet {
		return routes.RouteType(c.Request().URL.Query().Get("protocol"))
	}
	sent, _ := st.value.(yamlrt.Map)
	v, _ := sent.Get("protocol")
	text, _ := v.(string)
	return routes.RouteType(text)
}

func otherRoute(resp *reach.Response, named string) bool {
	if resp.Status != http.StatusOK {
		return false
	}
	shown, ok := decoded(resp.Body)
	proto, _ := shown.Get("proto")
	return !ok || proto != named
}

func typeUnsupported(c *gate.Call, path string) gate.Reply {
	id, _ := rawRoute(path)
	if _, name, ok := strings.Cut(id, "::"); ok {
		id = name
	}
	params := map[string]any{"name": id}
	return answer(http.StatusConflict, map[string]any{"ok": false, "code": "route_type_unsupported", "params": params,
		"error": agenterrors.Render("route_type_unsupported", params, c.T())})
}

func (a *API) sameRoute(ctx context.Context, c *gate.Call, st *proxied, named string) *gate.Reply {
	target, ok := agentproxy.Prepare(st.agent.URL, st.path, url.Values{"protocol": {named}}.Encode())
	if !ok {
		r := agentcfg.Unreachable(c, &i18n.Spec{ID: "Invalid URL"})
		return &r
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
	case resp.Status != http.StatusOK:
		if resp.Status < 200 || resp.Status > 599 {
			return &gate.Reply{Status: 502, Ctype: "application/json", Body: []byte(`{"ok": false}`)}
		}
		r = a.passOn(c, st, resp)
	case otherRoute(resp, named):
		r = typeUnsupported(c, st.path)
	default:
		return nil
	}
	return &r
}
