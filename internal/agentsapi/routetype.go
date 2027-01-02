package agentsapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/agenterrors"
	"github.com/chr0nzz/traefik-manager/internal/agentproxy"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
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
	Content    string
	Protocol   any
	ConfigFile any
}

func (a *API) atFile(ctx context.Context, c *gate.Call, st *proxied, method string) *gate.Reply {
	const place = "/api/routes/"
	id, raw := st.target.RawRoute()
	if !raw || method != http.MethodGet && method != http.MethodPost {
		return nil
	}
	file := c.Request().URL.Query().Get("configFile")
	if method == http.MethodPost {
		sent, _ := st.savedBody()
		file, _ = sent.ConfigFile.(string)
	}
	if file = strings.TrimSpace(file); file == "" {
		return nil
	}
	own, _, named := strings.Cut(id, "::")
	rest, plain := strings.CutPrefix(st.path, place)
	path := place + file + "::" + strings.TrimPrefix(rest, "::")
	if named && own != "" {
		if own != file {
			return noRoute(c)
		}
		path = st.path
	}
	if a.takesNoFile(ctx, c, st, file) {
		if _, bare, own := strings.Cut(rest, "::"); own {
			rest = bare
		}
		path = place + rest
	}
	target, ok := agentproxy.Prepare(st.agent.URL, path, c.Request().URL.RawQuery)
	if !plain || strings.ContainsAny(file, "/\\%?#\r\n") || strings.Contains(file, "::") || !ok || target.LeavesAPI(path) {
		return noRoute(c)
	}
	st.path, st.target = path, target
	return nil
}

func (a *API) takesNoFile(ctx context.Context, c *gate.Call, st *proxied, file string) bool {
	resp, no := a.askAgent(ctx, c, st, "/api/configs", "")
	if no != nil || resp.Status != http.StatusOK {
		return false
	}
	l, ok := agentcfg.Listed(resp.Body, routes.NewBudget())
	return ok && len(l.Unseen) == 0 && len(l.Files) == 1 && l.Files[0][0] == file
}

func (a *API) guardFile(ctx context.Context, c *gate.Call, st *proxied) *gate.Reply {
	resp, no := a.askAgent(ctx, c, st, "/api/configs", "")
	if no != nil || resp.Status == http.StatusNotFound {
		return no
	}
	l, ok := agentcfg.Listed(resp.Body, routes.NewBudget())
	if resp.Status != http.StatusOK || !ok {
		r := agentcfg.Unreachable(c, agentcfg.NotUsable)
		return &r
	}
	if len(l.Files) == 0 || l.Known && !l.Single || !l.Known && len(l.Files) > 1 {
		return nil
	}
	var sent struct{ Name string }
	if json.NewDecoder(bytes.NewReader(st.raw)).Decode(&sent) != nil || sent.Name == l.Files[0][0] {
		return nil
	}
	return needs(c, "single_config_file", map[string]any{"file": l.Files[0][0]})
}

func noRoute(c *gate.Call) *gate.Reply {
	r := answer(http.StatusNotFound, map[string]any{"ok": false, "code": "route_not_found", "error": agenterrors.Render("route_not_found", nil, c.T())})
	return &r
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
	sent, ok := st.savedBody()
	if len(st.raw) == 0 || ok && (strings.TrimSpace(sent.Content) == "" || named == "" && !holdsSections(sent.Content)) {
		return nil
	}
	types, no := a.oneRoute(ctx, c, st, named, true)
	if no != nil {
		return no
	}
	if named != "" {
		if no := a.sameRoute(ctx, c, st, named); no != nil {
			return no
		}
	}
	if len(types) < 2 {
		return nil
	}
	other := types[1]
	if other == named {
		other = types[0]
	}
	resp, no := a.shownRoute(ctx, c, st, other)
	if no == nil && resp.Status == http.StatusOK && !otherRoute(resp, other) {
		return nil
	}
	if no != nil {
		return no
	}
	if named != "" {
		r := typeUnsupported(c, st)
		return &r
	}
	return needs(c, "route_type_needed", map[string]any{"name": st.routeName(), "types": strings.ToUpper(strings.Join(types, ", ")), "field": "protocol"})
}

func needs(c *gate.Call, code string, params map[string]any) *gate.Reply {
	r := answer(http.StatusConflict, map[string]any{"ok": false, "code": code, "params": params, "error": agenterrors.Render(code, params, c.T())})
	return &r
}

func (a *API) oneRoute(ctx context.Context, c *gate.Call, st *proxied, named string, saves bool) ([]string, *gate.Reply) {
	id, _ := st.target.RawRoute()
	file, name, own := strings.Cut(id, "::")
	if !own {
		file, name = "", id
	}
	resp, no := a.askAgent(ctx, c, st, "/api/configs", "")
	if no != nil {
		return nil, no
	}
	unusable := func() ([]string, *gate.Reply) {
		r := agentcfg.Unreachable(c, agentcfg.NotUsable)
		return nil, &r
	}
	budget := routes.NewBudget()
	l, ok := agentcfg.Listed(resp.Body, budget)
	if resp.Status != http.StatusOK || !ok {
		return unusable()
	}
	one := l.Known && l.Single
	if there := slices.ContainsFunc(l.Files, func(f [2]string) bool { return f[0] == file }); file != "" && !there && !one {
		if slices.Contains(l.Unseen, file) {
			return nil, needs(c, "raw_name_unchecked", map[string]any{"file": file, "name": name})
		}
		return nil, noRoute(c)
	}
	found := map[string][]string{}
	for _, f := range l.Files {
		if file != "" && f[0] != file && !one {
			continue
		}
		parsed, err := routes.ParseAgentText(ctx, budget, f[0], f[1])
		if err != nil {
			if saves && named == "" {
				return unusable()
			}
			continue
		}
		for _, t := range routes.TypesNamed(parsed, name) {
			found[t] = append(found[t], f[0])
		}
	}
	var types []string
	for _, t := range []string{"http", "tcp", "udp"} {
		if len(found[t]) > 0 {
			types = append(types, t)
		}
	}
	meant := named
	if meant == "" && len(types) > 0 && (len(types) == 1 || !saves) {
		meant = types[0]
	}
	if files := found[meant]; len(files) > 1 {
		return nil, needs(c, routes.FileNeeded, second(routes.SeveralFiles(name, files, "configFile")))
	}
	return types, nil
}

func second(_ string, params map[string]any) map[string]any { return params }

func (a *API) guardRead(ctx context.Context, c *gate.Call, st *proxied, method string, resp *reach.Response) *gate.Reply {
	id, raw := st.target.RawRoute()
	if !raw || method != http.MethodGet || resp.Status != http.StatusOK || strings.Contains(id, "::") {
		return nil
	}
	var shown struct{ Proto any }
	json.Unmarshal(resp.Body, &shown)
	kind, _ := shown.Proto.(string)
	if kind = routes.RouteType(kind); kind == "" {
		return nil
	}
	if _, no := a.oneRoute(ctx, c, st, kind, false); no != nil && no.Status == http.StatusConflict {
		return no
	}
	return nil
}

func (a *API) askAgent(ctx context.Context, c *gate.Call, st *proxied, path, query string) (*reach.Response, *gate.Reply) {
	return a.askAgentWith(ctx, c, st, path, query, func(req *reach.Request) (*reach.Response, error) { return a.Reach.Send(ctx, req) })
}

func (a *API) askAgentWith(ctx context.Context, c *gate.Call, st *proxied, path, query string, send func(*reach.Request) (*reach.Response, error)) (*reach.Response, *gate.Reply) {
	target, ok := agentproxy.Prepare(st.agent.URL, path, query)
	if !ok {
		r := agentcfg.Unreachable(c, &i18n.Spec{ID: "Invalid URL"})
		return nil, &r
	}
	req := st.agent.Request(http.MethodGet, "", nil)
	req.URL, req.MaxBody = target.URL, maxProxyAnswer
	delete(req.Header, "Content-Type")
	resp, err := send(req)
	var r gate.Reply
	switch {
	case errors.Is(err, reach.ErrBusy):
		r = routesapi.Busy(c, err)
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
