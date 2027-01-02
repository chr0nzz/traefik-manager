package agentsapi

import (
	"context"
	"strings"
	"sync"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/agenterrors"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	maxHealthAnswer   = 64 << 10
	maxResolverBudget = 96 << 20
)

func isRedirect(resp *reach.Response) bool { return resp.Status >= 300 && resp.Status < 400 }

func (a *API) health(c *gate.Call) (gate.Reply, bool) {
	id, ok := pathID(c, "/health")
	if !ok {
		return gate.NotFound(), true
	}
	ag := a.find(id)
	if ag == nil {
		return notFound(c), true
	}
	start := c.Now()
	resp, err := a.Reach.Send(c.Request().Context(), healthRequest(ag.URL))
	if err != nil {
		return answer(200, map[string]any{"ok": false, "latency_ms": int64(-1), "error": tlsOr(c, err, func() string { return reach.FailureText(err, ag.URL, c.T()) })}), true
	}
	ms := c.Now().Sub(start).Milliseconds()
	if isRedirect(resp) {
		return answer(200, map[string]any{"ok": false, "latency_ms": ms, "status": int64(resp.Status), "error": i18n.Render(agentcfg.RedirectSpec(resp.Status), c.T())}), true
	}
	version := any("")
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		v, ok := agentcfg.DecodeJSON(resp.Body)
		m, isMap := v.(yamlrt.Map)
		if !ok || !isMap {
			return answer(200, map[string]any{"ok": false, "latency_ms": int64(-1), "error": notJSON(c, resp.Body)}), true
		}
		if got, has := m.Get("version"); has {
			version = plain(got)
		}
	}
	out := map[string]any{"ok": resp.Status == 200, "latency_ms": ms, "version": version, "status": int64(resp.Status)}
	if strings.HasPrefix(ag.URL, "https://") {
		if set := a.linkSetting(id); set != "" {
			out["pq_link"] = set
		}
		if resp.TLS != nil {
			out["link"], out["curve"] = linkState(resp), resp.Curve()
		}
		if ag.Strong && !resp.Strong() {
			out["ok"], out["reason"], out["error"] = false, agentcfg.LinkRefused, i18n.Render(agentcfg.LinkText, c.T())
		}
	}
	return answer(200, out), true
}

func notJSON(c *gate.Call, body []byte) string {
	if text := flaskjson.PyJSONError(body); text != "" {
		return text
	}
	return i18n.Render(agentcfg.NotUsable, c.T())
}

func tlsOr(c *gate.Call, err error, other func() string) string {
	if reach.IsCertVerify(err) {
		return tr(c, "TLS verification failed - the agent certificate is not trusted by Traefik Manager (%(error)s)", p("error", reach.CertVerifyText(err)))
	}
	return other()
}

func unreachable(c *gate.Call, ag *agentcfg.Agent, err error, fallback string) string {
	return tlsOr(c, err, func() string {
		if reach.IsNotStrong(err) {
			return i18n.Render(agentcfg.LinkText, c.T())
		}
		if reason := reach.FailureReason(err, ag.URL); reason != nil {
			return tr(c, "Cannot reach agent (%(reason)s)", p("reason", reason))
		}
		return fallback
	})
}

func sendFailed(c *gate.Call, ag *agentcfg.Agent, err error, fallback string) gate.Reply {
	if reach.Kind(err) == "read_timeout" {
		return answer(504, map[string]any{"error": tr(c, "Agent timed out")})
	}
	out := map[string]any{"error": unreachable(c, ag, err, fallback)}
	if reach.IsNotStrong(err) {
		out["reason"] = agentcfg.LinkRefused
	}
	return answer(502, out)
}

func (a *API) certResolvers(c *gate.Call) (gate.Reply, bool) {
	id, ok := pathID(c, "/cert-resolvers")
	if !ok {
		return gate.NotFound(), true
	}
	found := []any{}
	add := func(name string) {
		name = settings.PyStrip(name)
		for _, have := range found {
			if have == name {
				return
			}
		}
		if name != "" {
			found = append(found, name)
		}
	}
	done := func() (gate.Reply, bool) { return answer(200, map[string]any{"resolvers": found}), true }
	ag := a.find(id)
	if ag == nil {
		return done()
	}
	for _, name := range strings.Split(ag.CertResolver, ",") {
		if name = settings.PyStrip(name); name != "" {
			found = append(found, name)
		}
	}
	budget := routes.NewBudgetOf(maxResolverBudget)
	get := func(path string) (yamlrt.Map, bool) {
		resp, err := a.Reach.Send(c.Request().Context(), ag.Request("GET", path, nil))
		if err != nil || resp.Status != 200 || !agentcfg.Charge(budget, resp.Body) {
			return nil, false
		}
		v, ok := agentcfg.DecodeJSON(resp.Body)
		if !ok {
			return nil, false
		}
		m, _ := v.(yamlrt.Map)
		return m, true
	}
	if live, ok := get("/api/traefik/routers"); ok {
		for _, proto := range []string{"http", "tcp"} {
			v, _ := live.Get(proto)
			list, _ := v.([]any)
			for _, item := range list {
				r, _ := item.(yamlrt.Map)
				t, _ := r.Get("tls")
				tls, _ := t.(yamlrt.Map)
				if name, _ := tls.Get("certResolver"); settings.Truthy(name) {
					add(settings.PyStr(name))
				}
			}
		}
	}
	if static, ok := get("/api/static"); ok {
		v, _ := static.Get("content")
		content, _ := v.(string)
		if doc, err := ownfile.Parse([]byte(content)); err == nil && !doc.Duplicates && doc.Form != ownfile.Edited {
			top, _ := doc.Value.(yamlrt.Map)
			r, _ := top.Get("certificatesResolvers")
			resolvers, _ := r.(yamlrt.Map)
			for _, it := range resolvers {
				add(it.Key)
			}
		}
	}
	return done()
}

type fetched struct {
	resp *reach.Response
	err  error
}

func (a *API) fetchAll(ctx context.Context, ag *agentcfg.Agent, paths ...string) []fetched {
	out := make([]fetched, len(paths))
	var wg sync.WaitGroup
	for i, path := range paths {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := a.Reach.Send(ctx, ag.Request("GET", path, nil))
			if err == nil && isRedirect(resp) {
				err = &agentcfg.RedirectError{Status: resp.Status}
			}
			out[i] = fetched{resp, err}
		}()
	}
	wg.Wait()
	return out
}

var listSlots = make(chan struct{}, 2)

type View struct {
	List     *routes.AgentList
	Out      *routes.AgentListed
	Problems []any
}

func (a *API) routes(c *gate.Call) (gate.Reply, bool) {
	id, ok := pathID(c, "/routes")
	if !ok {
		return gate.NotFound(), true
	}
	ag := a.find(id)
	if ag == nil {
		return notFound(c), true
	}
	v, no, ok := a.view(c, ag, id)
	if !ok || no != nil {
		return orNone(no), ok
	}
	return answer(200, map[string]any{"apps": routes.Plain(v.Out.Apps), "middlewares": routes.Plain(v.Out.Middlewares), "configErrors": v.Problems,
		"services": routes.Plain(v.Out.Services)}), true
}

func orNone(r *gate.Reply) gate.Reply {
	if r == nil {
		return gate.Reply{}
	}
	return *r
}

func (a *API) view(c *gate.Call, ag *agentcfg.Agent, id string) (*View, *gate.Reply, bool) {
	no := func(r gate.Reply) (*View, *gate.Reply, bool) { return nil, &r, true }
	s, unreadable := a.Settings.LoadState()
	if s == nil || unreadable != "" {
		return nil, nil, false
	}
	ctx := c.Request().Context()
	got := a.fetchAll(ctx, ag, "/api/configs", "/api/traefik/routers", "/api/traefik/services")
	if err := got[0].err; err != nil {
		if r, isRedirect := err.(*agentcfg.RedirectError); isRedirect {
			return no(answer(502, map[string]any{"error": i18n.Render(agentcfg.RedirectSpec(r.Status), c.T())}))
		}
		return no(sendFailed(c, ag, err, tr(c, "Cannot reach agent")))
	}
	if got[0].resp.Status >= 400 {
		c.Error().Print("Agent routes error")
		return no(answer(500, map[string]any{"error": reach.HTTPError(got[0].resp)}))
	}
	select {
	case listSlots <- struct{}{}:
		defer func() { <-listSlots }()
	case <-ctx.Done():
		return nil, nil, false
	}
	budget := routes.NewBudget()
	files, ok := agentcfg.Texts(got[0].resp.Body, budget)
	if !ok {
		return no(agentcfg.Unreachable(c, agentcfg.NotUsable))
	}
	parsed := make([]*routes.Parsed, len(files))
	for i, f := range files {
		one, err := routes.ParseAgentText(ctx, budget, f[0], f[1])
		if err != nil {
			return nil, nil, false
		}
		parsed[i] = one
	}
	problems := configErrors(c, parsed)
	for _, u := range agentcfg.UnreadableFiles(got[0].resp.Body) {
		problems = append(problems, map[string]any{"file": u.Name, "error": u.Reason(c.T())})
	}
	routers, services, problem := live(c, ag, got[1], got[2], budget)
	if problem != "" {
		problems = append(problems, map[string]any{"file": "Agent Traefik API", "error": problem})
	}
	in := &routes.AgentList{Files: parsed, AgentID: id, Routers: routers, Services: services}
	if bad, ok := a.hostSide(in, s); !ok {
		if bad != "" {
			return no(routesapi.BadRows(c, bad))
		}
		return nil, nil, false
	}
	out, err := routes.BuildAgentList(in)
	if err != nil {
		return nil, nil, false
	}
	return &View{List: in, Out: out, Problems: problems}, nil, true
}

func (a *API) hostSide(in *routes.AgentList, s yamlrt.Map) (bad string, ok bool) {
	for key, into := range map[string]**routes.Dict{"disabled_routes": &in.Disabled, "managed_middlewares": &in.Ledger} {
		*into = routes.NewDict()
		v, _ := s.Get(key)
		if v == nil {
			continue
		}
		conv, err := routes.Convert(v)
		d, isDict := conv.(*routes.Dict)
		if err != nil || !isDict {
			return key, false
		}
		*into = d
	}
	self, _ := s.Get("self_route")
	conv, _ := routes.Convert(self)
	in.Skip = routes.SelfRouteName(conv)
	list, ok := configpaths.Current(a.Paths)
	in.Multi = ok && len(list.Paths) > 1
	return "", ok
}

func shorten(s string) string {
	if r := []rune(s); len(r) > 100 {
		return string(r[:100])
	}
	return s
}

func live(c *gate.Call, ag *agentcfg.Agent, r, s fetched, budget *routes.Budget) (routers, services any, problem string) {
	none := func(msg string) (any, any, string) { return routes.NewDict(), routes.NewDict(), msg }
	for _, f := range []fetched{r, s} {
		if f.err == nil {
			continue
		}
		if red, isRedirect := f.err.(*agentcfg.RedirectError); isRedirect {
			return none(shorten(i18n.Render(agentcfg.RedirectSpec(red.Status), c.T())))
		}
		return none(reach.FailureText(f.err, ag.URL, c.T()))
	}
	decode := func(f fetched) *routes.Dict {
		if f.resp.Status >= 400 {
			return routes.NewDict()
		}
		if !agentcfg.Charge(budget, f.resp.Body) {
			return nil
		}
		v, _ := agentcfg.DecodeJSON(f.resp.Body)
		conv, _ := routes.FromJSON(v)
		d, isDict := conv.(*routes.Dict)
		if !isDict {
			return nil
		}
		for _, proto := range []string{"http", "tcp", "udp"} {
			if list, sent := d.Get(proto); sent {
				if _, isList := list.([]any); !isList {
					return nil
				}
			}
		}
		return d
	}
	d := decode(r)
	if d == nil {
		return none(notJSON(c, r.resp.Body))
	}
	found := decode(s)
	if found == nil {
		return none(notJSON(c, s.resp.Body))
	}
	if r.resp.Status >= 400 {
		text := strings.ToValidUTF8(string(r.resp.Body), "\uFFFD")
		v, _ := agentcfg.DecodeJSON(r.resp.Body)
		if m, isMap := v.(yamlrt.Map); isMap {
			if msg, _ := agenterrors.Localize(m, c.T()).Get("error"); settings.Truthy(msg) {
				text = settings.PyStr(msg)
			}
		}
		if strings.TrimSpace(text) == "" {
			text = "HTTP " + settings.PyStr(int64(r.resp.Status))
		}
		return d, found, text
	}
	if complete, has := d.Get("complete"); has && complete == false {
		problem = "router list incomplete"
		for _, k := range []string{"udp_error", "tcp_error"} {
			if text, _ := d.GetOr(k, "").(string); text != "" {
				problem = text
			}
		}
	}
	return d, found, problem
}

func configErrors(c *gate.Call, files []*routes.Parsed) []any {
	out := []any{}
	for _, f := range files {
		name := configpaths.Basename(f.Path)
		switch {
		case f.ReadError:
			out = append(out, map[string]any{"file": name, "error": tr(c, "Could not read this file")})
		case f.Error != nil && *f.Error == routes.TooLarge:
			out = append(out, map[string]any{"file": name, "error": tr(c, routes.TooLarge)})
		case f.Error != nil:
			out = append(out, map[string]any{"file": name, "error": *f.Error})
		}
		for _, section := range f.Dropped {
			text := tr(c, "The file is not a map of sections, so nothing in it is shown")
			if section != "" {
				text = tr(c, "%(section)s is not a map, so it is not shown", p("section", section))
			}
			out = append(out, map[string]any{"file": name, "error": text})
		}
	}
	return out
}
