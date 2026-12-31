package routesapi

import (
	"encoding/json"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/readiness"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/tlsnames"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	liveOverview = "/api/traefik/overview"
	pqShownNames = 50
	diffLines    = 400
)

var quietProviders = []string{"file", "docker", "swarm", "dockerswarm", "ecs", "nomad", "consulcatalog", "internal", "acme", "tailscale", "kubernetesingress", "kubernetesingressnginx", "kubernetesgateway", "knative", "traefik"}

type pqAsk struct {
	server, hostname, file, seen, accept string
	on, dry, force, keep, lockout        bool
}

type pqSetting struct {
	data    *readinessData
	result  *readiness.Result
	support tlsnames.Support
	own     ownRoute
	why     *i18n.Spec
	whyCode string
	signIn  string
}

func (a *API) pqSetting(c *gate.Call, ask pqAsk) (p *pqSetting, no *gate.Reply, ok bool) {
	d, no, ok := a.readinessData(c, ask.server)
	if !ok || no != nil {
		return nil, no, ok
	}
	s, ok := a.readableSettings()
	if !ok {
		return nil, nil, false
	}
	p = &pqSetting{data: d, result: readiness.Check(d.in, c.T()), support: tlsnames.SupportOf(d.in.Version)}
	inFiles, holds := map[string]bool{}, false
	for _, f := range d.files {
		for _, name := range routes.HTTPRouterNames(f) {
			inFiles[name] = true
		}
	}
	for _, x := range d.in.Profiles {
		holds = holds || x.Name == "default"
	}
	p.own = findOwn(d.in.Routers, a.ownHosts(c, s, d.ag, ask), inFiles, func(profile string) bool {
		return slices.ContainsFunc(p.result.Profiles, func(r readiness.ProfileRow) bool { return r.Name == profile && r.State == "strict" })
	})
	p.signIn = signInHost(s, d.in.Routers)
	p.whyCode, p.why = a.pqRefusal(c, d, p.support, holds)
	return p, nil, true
}

func (a *API) ownHosts(c *gate.Call, s yamlrt.Map, ag *agentcfg.Agent, ask pqAsk) []string {
	names := []string{c.HostName(), ask.hostname}
	if v, _ := setting(s, "self_route"); v != nil {
		if sr, isMap := v.(yamlrt.Map); isMap {
			domain, _ := textItems(sr)["domain"].(string)
			names = append(names, domain)
		}
	}
	if ag != nil {
		names = append(names, hostOfURL(ag.URL))
	}
	return cleanHosts(names...)
}

func signInHost(s yamlrt.Map, live []readiness.Router) string {
	if on, _ := setting(s, "oidc_enabled"); !settings.Truthy(on) {
		return ""
	}
	v, _ := setting(s, "oidc_provider_url")
	host := cleanHosts(hostOfURL(settings.PyStr(v)))
	for _, r := range readiness.RealNames(live) {
		if r.TLS && !r.Passthrough && (r.Conflicted || readiness.ProfileOf(r) == "default") && len(host) > 0 && slices.Contains(ruleHosts(r), host[0]) {
			return host[0]
		}
	}
	return ""
}

func (a *API) pqRefusal(c *gate.Call, d *readinessData, s tlsnames.Support, holds bool) (string, *i18n.Spec) {
	switch {
	case !s.Known:
		return "version", why("The version of Traefik is not known")
	case len(s.Strict()) == 0:
		return "traefik_old", why("Traefik %(version)s cannot require post-quantum encryption. Update to 3.7.23, 3.8.3 or newer", i18n.Param{Key: "version", Value: strings.TrimPrefix(d.in.Version, "v")})
	case !d.in.RoutersKnown:
		return "routers", why("Traefik did not say which routes it serves")
	}
	providers, known := a.liveProviders(c, d.ag)
	if !known {
		return "providers", why("Traefik did not say which providers it uses")
	}
	if !slices.Contains(providers, "file") {
		return "no_file_provider", why("This Traefik has no file provider, so it does not read the config files Traefik Manager writes")
	}
	other := slices.DeleteFunc(slices.Clone(providers), func(n string) bool { return slices.Contains(quietProviders, n) })
	if len(other) > 0 && !holds {
		return "other_provider", why("Traefik also reads its config from %(providers)s. If a TLS profile named default is there too, Traefik drops both and every route stops", i18n.Param{Key: "providers", Value: strings.Join(other, ", ")})
	}
	return "", nil
}

func (a *API) liveProviders(c *gate.Call, ag *agentcfg.Agent) (names []string, known bool) {
	var body any
	if ag != nil {
		body, _ = a.agentAnswer(c, ag, liveOverview, routes.NewBudget())
	} else {
		body = a.client(c).Get(c.Request().Context(), "/api/overview").Value
	}
	m, _ := body.(yamlrt.Map)
	v, _ := m.Get("providers")
	list, known := v.([]any)
	for _, item := range list {
		if s, isText := item.(string); isText {
			names = append(names, strings.ToLower(s))
		}
	}
	return names, known
}

func (a *API) pqShow(c *gate.Call) (*editState, bool) {
	word := func(k string) string { return settings.PyStrip(queryArg(c, k)) }
	ask := pqAsk{server: word("server"), hostname: word("hostname"), file: word("file"), dry: true, on: true, keep: word("keep") != "0", force: true}
	if st, missing := a.agentMissing(c, ask.server); missing {
		return st, true
	}
	if word("after") == "1" {
		r, ok := a.pqAfter(c, ask)
		return &editState{held: &heldLog{}, reply: r}, ok
	}
	p, no, ok := a.pqSetting(c, ask)
	if !ok || no != nil {
		return &editState{held: &heldLog{}, reply: orReply(no)}, ok
	}
	return a.pqEdit(c, ask, p)
}

func (a *API) pqSave(c *gate.Call) (*editState, bool) {
	b, ok := flaskjson.Read(c)
	if !ok {
		return nil, false
	}
	d := flaskjson.AsDict(flaskjson.Silent(b))
	if !d.OK || !textFields(d.M, "server", "hostname", "file", "seen", "accept") {
		return badBody(c), true
	}
	word := func(k string) string { s, _ := d.Get(k, "").(string); return settings.PyStrip(s) }
	is := func(k string) bool { return d.Get(k, false) == true }
	if on, sent := d.M.Get("on"); !sent || on != true && on != false {
		return badBody(c), true
	}
	ask := pqAsk{server: word("server"), hostname: word("hostname"), file: word("file"), seen: word("seen"), accept: word("accept"),
		on: is("on"), keep: d.Get("keep", true) != false, force: is("force"), lockout: is("lockout")}
	if st, missing := a.agentMissing(c, ask.server); missing {
		return st, true
	}
	if !ask.on {
		return a.pqEdit(c, ask, nil)
	}
	refuse := func(code string, msg *i18n.Spec, more ...any) (*editState, bool) {
		text := i18n.Render(msg, c.T())
		body := map[string]any{"ok": false, "code": code, "message": text, "error": text}
		for i := 0; i+1 < len(more); i += 2 {
			body[more[i].(string)] = more[i+1]
		}
		return &editState{held: &heldLog{}, reply: mustJSON(409, body)}, true
	}
	p, no, ok := a.pqSetting(c, ask)
	if !ok || no != nil {
		return &editState{held: &heldLog{}, reply: orReply(no)}, ok
	}
	switch {
	case p.why != nil:
		return refuse(p.whyCode, p.why)
	case ask.seen == "":
		return refuse("not_seen", why("Look at the change first, then confirm it"))
	case p.result.Result != readiness.Ready && ask.accept != p.result.Result:
		return refuse("needs_accept", why("The check did not say Ready. Confirm that you have read what it found"), "result", p.result.Result)
	case a.pqLocksOut(p.own, ask.keep) && !ask.lockout:
		return refuse("needs_lockout", why("Your own way to Traefik Manager would take only post-quantum encryption. Confirm that you know the way back"))
	}
	return a.pqEdit(c, ask, p)
}

func (a *API) pqLocksOut(own ownRoute, keep bool) bool {
	return own.State == ownBlocked || own.State == ownKeep && !keep
}

func (a *API) pqEdit(c *gate.Call, ask pqAsk, p *pqSetting) (*editState, bool) {
	in := editInput{agentID: ask.server, scope: scopeOf(ask.server)}
	input := routes.PQOnlyInput{Undo: !ask.on, Force: ask.force, File: ask.file}
	if ask.on {
		if in.curves = p.support.Strict(); len(in.curves) == 0 {
			in.curves = []string{"X25519MLKEM768"}
		}
		input.Names = in.curves
		if ask.keep && p.own.State == ownKeep {
			input.Keep = p.own.Names
		}
	}
	if !ask.dry {
		in.action = "tls options save"
	}
	var plan, back *routes.PQOnlyPlan
	st, ok := a.entityEditIn(c, in, func(env *routes.EditEnv, ag *routes.SaveAgent, unknown bool, _ *agentcfg.Agent) (*routes.EditResult, error) {
		input.Agent, input.UnknownAgent = ag, unknown
		res, made, err := routes.PQOnly(env, input)
		if err != nil && c.Refused() {
			return nil, err
		}
		if plan = made; err != nil {
			plan = &routes.PQOnlyPlan{State: routes.PQOff}
			msg := i18n.Render(why("The config files cannot be changed safely here. Copy the lines below into one of them yourself"), c.T())
			return &routes.EditResult{Status: 409, Body: map[string]any{"ok": false, "code": routes.PQNotSafe, "message": msg}}, nil
		}
		if res.Status != 200 {
			return res, nil
		}
		if ask.dry && plan.State != routes.PQOff {
			undo := input
			undo.Undo, undo.Force = true, true
			if res, back, err = routes.PQOnly(env, undo); err != nil {
				back = nil
				return &routes.EditResult{Status: 200, Body: map[string]any{"ok": true}}, nil
			}
			return res, nil
		}
		if !ask.dry && ask.seen != "" && ask.seen != plan.Print() {
			msg := i18n.Render(why("The config changed since you looked. Look at the change again"), c.T())
			return &routes.EditResult{Status: 409, Body: map[string]any{"ok": false, "code": "changed_since", "message": msg}}, nil
		}
		res.Body["state"], res.Body["kept"], res.Body["left"], res.Body["file"] = nextState(ask.on, plan), list(plan.Kept), list(plan.Left), plan.File
		return res, nil
	}, func(res *routes.EditResult) (string, *i18n.Spec) {
		if ask.on {
			return "warning", &i18n.Spec{ID: "Post-quantum only switched on in %(file)s", Params: []i18n.Param{{Key: "file", Value: plan.File}}}
		}
		return "success", &i18n.Spec{ID: "Back to post-quantum preferred in %(file)s", Params: []i18n.Param{{Key: "file", Value: plan.File}}}
	})
	if !ok || !ask.dry {
		return st, ok
	}
	if st.res == nil && plan == nil {
		return st, true
	}
	return a.pqShown(c, ask, p, st, plan, back)
}

func nextState(on bool, plan *routes.PQOnlyPlan) string {
	if on {
		return routes.PQOn
	}
	return routes.PQOff
}

func (a *API) pqShown(c *gate.Call, ask pqAsk, p *pqSetting, st *editState, plan, back *routes.PQOnlyPlan) (*editState, bool) {
	t := c.T()
	reasons := []any{}
	add := func(code, text string) { reasons = append(reasons, map[string]any{"code": code, "text": text}) }
	if p.why != nil {
		add(p.whyCode, i18n.Render(p.why, t))
	}
	if st.res == nil && st.reply.Status >= 400 {
		var said struct{ Code, Message, Error string }
		json.Unmarshal(st.reply.Body, &said)
		if said.Message == "" {
			said.Message = said.Error
		}
		add(said.Code, said.Message)
	}
	st.res, st.writes, st.pushes = nil, nil, false
	shown := plan
	if back != nil {
		shown = back
	}
	changes := []any{}
	for _, f := range shown.Changes {
		changes = append(changes, map[string]any{"file": f.File, "lines": routes.LineDiff(f.Before, f.After, diffLines)})
	}
	covered, apart, passed := pqReach(p.data.in.Routers, p.own, ask.keep)
	own := map[string]any{"state": p.own.State, "hosts": list(p.own.Hosts), "routes": list(p.own.Routes), "label": p.own.Label, "why": "", "locksOut": a.pqLocksOut(p.own, ask.keep), "signIn": p.signIn}
	if p.own.Why != nil {
		own["why"] = i18n.Render(p.own.Why, t)
	}
	body := map[string]any{"ok": true, "state": plan.State, "offer": len(reasons) == 0, "reasons": reasons, "version": p.result.Version.Version, "names": list(p.support.Strict()),
		"file": plan.File, "files": list(plan.Files), "made": plan.Made, "remains": plan.Remains, "now": plan.Now, "changes": changes, "seen": shown.Print(), "yaml": routes.PQOnlyText(p.support.Strict()),
		"result": p.result.Result, "classic": p.result.Period.Classic, "period": p.result.Period, "conflicts": p.result.Conflict,
		"covered": covered, "apart": apart, "passthrough": passed, "own": own, "link": a.pqLink(c, p, ask), "errors": pqErrors(p.data.in.Routers)}
	raw, err := json.Marshal(body)
	st.reply = gate.Reply{Status: 200, Ctype: "application/json", Body: raw}
	return st, err == nil
}

func pqReach(live []readiness.Router, own ownRoute, keep bool) (covered, apart, passed readiness.Names) {
	var a, b, c []string
	for _, r := range readiness.RealNames(live) {
		switch {
		case !r.TLS || r.Proto == "udp" || r.Name == "":
		case r.Passthrough:
			c = append(c, r.Name)
		case r.Conflicted:
			a = append(a, r.Name)
		case readiness.ProfileOf(r) != "default", keep && own.State == ownKeep && slices.Contains(own.Routes, r.Name):
			b = append(b, r.Name)
		default:
			a = append(a, r.Name)
		}
	}
	return readiness.Few(a), readiness.Few(b), readiness.Few(c)
}

func pqErrors(live []readiness.Router) []any {
	out := []any{}
	for _, r := range live {
		if r.TLS && r.Problem != "" && len(out) < pqShownNames {
			out = append(out, map[string]any{"router": r.Name, "error": r.Problem})
		}
	}
	return out
}

func (a *API) pqLink(c *gate.Call, p *pqSetting, ask pqAsk) any {
	if p.data.ag == nil {
		return nil
	}
	host := hostOfURL(p.data.ag.URL)
	if host == "" || !slices.Contains(p.own.Hosts, strings.ToLower(host)) || p.own.State == ownOpen {
		return nil
	}
	if p.own.State == ownKeep && ask.keep {
		return nil
	}
	port := "443"
	if u, err := url.Parse(strings.TrimSpace(p.data.ag.URL)); err == nil && u.Port() != "" {
		port = u.Port()
	}
	return map[string]any{"host": host, "pq": quantumHandshake(c.Request().Context(), net.JoinHostPort(host, port), host)}
}

func (a *API) pqAfter(c *gate.Call, ask pqAsk) (gate.Reply, bool) {
	s, ok := a.readableSettings()
	if !ok {
		return gate.Reply{}, false
	}
	var ag *agentcfg.Agent
	if ask.server != "" {
		if ag, ok = a.agentByID(c, ask.server); !ok || ag == nil {
			return gate.Reply{}, false
		}
	}
	live, known := a.liveRoutersOf(c, ag, routes.NewBudget())
	ledger, _ := dictSetting(s, "managed_middlewares")
	kept := routes.PQOnlyKept(ledger, ask.server)
	taken := probeUnknown
	var points []string
	host := ""
	for _, r := range readiness.RealNames(live) {
		bare, provider, _ := strings.Cut(r.Name, "@")
		if provider == "file" && r.Proto == "http" {
			if i := slices.IndexFunc(kept, func(k string) bool {
				return k == bare || slices.ContainsFunc(r.EntryPoints, func(ep string) bool { return bare == ep+"-"+k })
			}); i >= 0 {
				if on := r.Options == routes.OpenProfile || r.Options == routes.OpenProfile+"@file"; !on {
					taken = "no"
				} else if taken != "no" {
					taken = "yes"
				}
				continue
			}
		}
		if names := ruleHosts(r); host == "" && r.Proto == "http" && r.TLS && !r.Passthrough && len(names) > 0 && len(r.EntryPoints) > 0 && (r.Conflicted || readiness.ProfileOf(r) == "default") {
			host, points = names[0], r.EntryPoints
		}
	}
	classic, quantum := probeUnknown, probeUnknown
	if address := a.probeAddress(c, s, ag, points); address != "" && host != "" {
		classic, quantum = classicHandshake(c.Request().Context(), address, host), quantumHandshake(c.Request().Context(), address, host)
	}
	return jsonReply(200, map[string]any{"ok": true, "after": map[string]any{"known": known, "errors": pqErrors(live), "taken": taken, "classic": classic, "pq": quantum}})
}

func (a *API) probeAddress(c *gate.Call, s yamlrt.Map, ag *agentcfg.Agent, points []string) string {
	if ag != nil || len(points) == 0 {
		return ""
	}
	v, _ := setting(s, "traefik_api_url")
	u, err := url.Parse(settings.PyStrip(settings.PyStr(v)))
	if err != nil || u.Hostname() == "" {
		return ""
	}
	eps, _ := a.client(c).GetAll(c.Request().Context(), "/api/entrypoints", nil).Value.([]any)
	for _, e := range eps {
		ep, _ := e.(yamlrt.Map)
		name, _ := ep.Get("name")
		address, _ := ep.Get("address")
		text, _ := address.(string)
		text, _, _ = strings.Cut(text, "/")
		if name == points[0] {
			if _, port, err := net.SplitHostPort(text); err == nil {
				return net.JoinHostPort(u.Hostname(), port)
			}
		}
	}
	return ""
}
