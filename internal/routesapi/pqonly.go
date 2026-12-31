package routesapi

import (
	"encoding/json"
	"net"
	"net/url"
	"path/filepath"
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
	idleDefault  = 180
)

var quietProviders = []string{"file", "docker", "swarm", "dockerswarm", "ecs", "nomad", "consulcatalog", "internal", "acme", "tailscale", "kubernetesingress", "kubernetesingressnginx", "kubernetesgateway", "knative", "traefik"}

type pqAsk struct {
	server, hostname, port, file, seen, accept, do string
	force, lockout                                 bool
}

type pqSetting struct {
	data     *readinessData
	settings yamlrt.Map
	result   *readiness.Result
	support  tlsnames.Support
	own      routes.Way
	also     []routes.Way
	silent   []string
	points   []yamlrt.Map
	here     bool
	why      *i18n.Spec
	whyCode  string
	signIn   string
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
	p = &pqSetting{data: d, settings: s, result: readiness.Check(d.in, c.T()), support: tlsnames.SupportOf(d.in.Version)}
	holds := slices.ContainsFunc(d.in.Profiles, func(x readiness.Profile) bool { return x.Name == "default" })
	p.points = a.liveEntryPoints(c, d.ag)
	way := routes.NewWay(d.files, routes.WayLive{Routers: d.in.Routers, Points: pointsOf(p.points), Support: p.support}, nil)
	used := a.ownHosts(c, s, d.ag, ask)
	leading, silent := a.leadingHere(c, d, used)
	p.own, p.also = findOwn(way, used, leading)
	p.silent = silent
	for _, h := range cleanHosts(c.HostName(), ask.hostname) {
		p.here = p.here || slices.Contains(p.own.Hosts, h)
	}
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
		if r.TLS && !r.Passthrough && (r.Conflicted || readiness.ProfileOf(r) == "default") && len(host) > 0 && readiness.ReachOf(r.Rule).May(host[0]) {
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
	dropped := slices.ContainsFunc(d.in.Routers, func(r readiness.Router) bool { return strings.Contains(r.Problem, "unknown TLS options: default") })
	if len(other) > 0 && (!holds || dropped) {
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
	ask := pqAsk{server: word("server"), hostname: word("hostname"), port: word("port"), file: word("file"), force: true}
	if st, missing := a.agentMissing(c, ask.server); missing {
		return st, true
	}
	said := func(r gate.Reply, ok bool) (*editState, bool) { return &editState{held: &heldLog{}, reply: r}, ok }
	switch {
	case word("mark") != "":
		return said(a.pqMark(c, word("mark")))
	case word("curve") != "":
		return said(a.pqCurve(c, ask, word("curve")))
	case word("after") == "1":
		return said(a.pqAfter(c, ask))
	}
	p, no, ok := a.pqSetting(c, ask)
	if !ok || no != nil {
		return said(orReply(no), ok)
	}
	if word("test") == "1" {
		raw, err := json.Marshal(map[string]any{"ok": true, "way": a.testWay(c, ask, p)})
		return said(gate.Reply{Status: 200, Ctype: "application/json", Body: raw}, err == nil)
	}
	return a.pqPlans(c, ask, p)
}

var pqActions = []string{routes.PQKeep, routes.PQStrict, routes.PQPreferred, routes.PQUnkeep}

func (a *API) pqSave(c *gate.Call) (*editState, bool) {
	b, ok := flaskjson.Read(c)
	if !ok {
		return nil, false
	}
	d := flaskjson.AsDict(flaskjson.Silent(b))
	if !d.OK || !textFields(d.M, "server", "hostname", "port", "file", "seen", "accept", "do") {
		return badBody(c), true
	}
	word := func(k string) string { s, _ := d.Get(k, "").(string); return settings.PyStrip(s) }
	is := func(k string) bool { return d.Get(k, false) == true }
	ask := pqAsk{server: word("server"), hostname: word("hostname"), port: word("port"), file: word("file"), seen: word("seen"), accept: word("accept"), do: word("do"), force: is("force"), lockout: is("lockout")}
	if !slices.Contains(pqActions, ask.do) {
		return badBody(c), true
	}
	if st, missing := a.agentMissing(c, ask.server); missing {
		return st, true
	}
	refuse := func(code string, msg *i18n.Spec, more ...any) (*editState, bool) {
		text := i18n.Render(msg, c.T())
		body := map[string]any{"ok": false, "code": code, "message": text, "error": text}
		for i := 0; i+1 < len(more); i += 2 {
			body[more[i].(string)] = more[i+1]
		}
		return &editState{held: &heldLog{}, reply: mustJSON(409, body)}, true
	}
	if ask.do == routes.PQPreferred {
		return a.pqEdit(c, ask, &pqSetting{support: tlsnames.SupportOf(a.versionOnce(c, ask.server)())})
	}
	if ask.seen == "" {
		return refuse("not_seen", why("Look at the change first, then confirm it"))
	}
	p, no, ok := a.pqSetting(c, ask)
	if !ok || no != nil {
		return &editState{held: &heldLog{}, reply: orReply(no)}, ok
	}
	switch {
	case ask.do == routes.PQUnkeep:
		if a.strictNow(p) && !ask.lockout {
			return refuse("needs_lockout", why("This server takes only post-quantum encryption. Without the profile the way to Traefik Manager does too. Confirm that you know the way back"))
		}
	case p.why != nil:
		return refuse(p.whyCode, p.why)
	case ask.do == routes.PQKeep && p.own.State != routes.WayKeep && len(p.keepable()) == 0:
		return refuse("nothing_to_keep", why("There is no route to give the profile to"))
	case ask.do == routes.PQStrict && p.result.Result != readiness.Ready && ask.accept != p.result.Result:
		return refuse("needs_accept", why("The check did not say Ready. Confirm that you have read what it found"), "result", p.result.Result)
	case ask.do == routes.PQStrict && !ask.lockout && !p.wayIsOpen(func() []wayTest { return a.testWay(c, ask, p) }):
		return refuse("needs_lockout", why("It is not certain that you can still reach Traefik Manager afterwards. Confirm that you know the way back"))
	}
	return a.pqEdit(c, ask, p)
}

func (a *API) strictNow(p *pqSetting) bool {
	return slices.ContainsFunc(p.result.Profiles, func(r readiness.ProfileRow) bool { return r.Name == "default" && r.State == "strict" })
}

func (p *pqSetting) wayIsOpen(test func() []wayTest) bool {
	switch p.own.State {
	case routes.WayNone:
		return true
	case routes.WayOpen:
		return wayPassed(test())
	}
	return false
}

func (p *pqSetting) keepable() (names []string) {
	for _, o := range append([]routes.Way{p.own}, p.also...) {
		if o.State == routes.WayKeep {
			names = union(names, o.Names)
		}
	}
	return names
}

func (p *pqSetting) hosts(states ...string) (hosts []string) {
	for _, o := range append([]routes.Way{p.own}, p.also...) {
		if slices.Contains(states, o.State) {
			hosts = union(hosts, o.Hosts)
		}
	}
	return hosts
}

func (a *API) pqInput(ask pqAsk, p *pqSetting, do string) routes.PQOnlyInput {
	in := routes.PQOnlyInput{Do: do, Force: ask.force, File: ask.file, Support: p.support}
	switch do {
	case routes.PQKeep:
		in.Keep, in.Hosts = p.keepable(), p.hosts(routes.WayKeep, routes.WayOpen)
	case routes.PQStrict:
		in.Hosts = p.hosts(routes.WayOpen)
		if in.Names = p.support.Strict(); len(in.Names) == 0 {
			in.Names = []string{"X25519MLKEM768"}
		}
	}
	return in
}

func (a *API) onceListed(c *gate.Call, target *routes.SaveAgent, rec *agentcfg.Agent, budget *routes.Budget) *routes.SaveAgent {
	if target == nil {
		return nil
	}
	l, ok := a.listAgent(c, rec, budget)
	return &routes.SaveAgent{ID: target.ID, Load: func() (*routes.AgentConfigs, bool) {
		if !ok {
			return nil, false
		}
		return l.Load(c.Request().Context(), budget)
	}}
}

func notSafe(c *gate.Call) *routes.EditResult {
	return &routes.EditResult{Status: 409, Body: map[string]any{"ok": false, "code": routes.PQNotSafe, "message": i18n.Render(why("The config files cannot be changed safely here. Copy the lines below into one of them yourself"), c.T())}}
}

func (a *API) pqEdit(c *gate.Call, ask pqAsk, p *pqSetting) (*editState, bool) {
	input := a.pqInput(ask, p, ask.do)
	in := editInput{agentID: ask.server, scope: scopeOf(ask.server), action: "tls options save", curves: input.Names, way: true}
	var plan *routes.PQOnlyPlan
	return a.entityEditIn(c, in, func(env *routes.EditEnv, ag *routes.SaveAgent, unknown bool, _ *agentcfg.Agent) (*routes.EditResult, error) {
		input.Agent, input.UnknownAgent = ag, unknown
		res, made, err := routes.PQOnly(env, input)
		if err != nil && c.Refused() {
			return nil, err
		}
		if err != nil {
			return notSafe(c), nil
		}
		if plan = made; res.Status != 200 {
			return res, nil
		}
		if ask.seen != "" && ask.seen != plan.Print() {
			msg := i18n.Render(why("The config changed since you looked. Look at the change again"), c.T())
			return &routes.EditResult{Status: 409, Body: map[string]any{"ok": false, "code": "changed_since", "message": msg}}, nil
		}
		res.Body["did"], res.Body["kept"], res.Body["left"], res.Body["file"] = ask.do, list(plan.Kept), list(plan.Left), plan.File
		return res, nil
	}, func(res *routes.EditResult) (string, *i18n.Spec) {
		file := i18n.Param{Key: "file", Value: plan.File}
		switch ask.do {
		case routes.PQKeep:
			return "success", &i18n.Spec{ID: "The way to Traefik Manager is kept open for every device"}
		case routes.PQStrict:
			return "warning", &i18n.Spec{ID: "Post-quantum only switched on in %(file)s", Params: []i18n.Param{file}}
		case routes.PQUnkeep:
			return "warning", &i18n.Spec{ID: "The way to Traefik Manager is no longer kept open"}
		}
		return "success", &i18n.Spec{ID: "All devices are allowed again in %(file)s", Params: []i18n.Param{file}}
	})
}

type pqStep struct {
	plan *routes.PQOnlyPlan
	no   map[string]any
}

func (a *API) pqPlans(c *gate.Call, ask pqAsk, p *pqSetting) (*editState, bool) {
	steps := map[string]pqStep{}
	in := editInput{agentID: ask.server, scope: scopeOf(ask.server), way: true}
	st, ok := a.entityEditIn(c, in, func(env *routes.EditEnv, ag *routes.SaveAgent, unknown bool, rec *agentcfg.Agent) (*routes.EditResult, error) {
		target := a.onceListed(c, ag, rec, env.Raw.Budget)
		for _, do := range pqActions {
			input := a.pqInput(ask, p, do)
			input.Agent, input.UnknownAgent = target, unknown
			res, plan, err := routes.PQOnly(env, input)
			if err != nil && c.Refused() {
				return nil, err
			}
			if err != nil {
				res = notSafe(c)
			} else if res.Status == 200 {
				if no := res.Preflight(); no != nil {
					res = no
				}
			}
			step := pqStep{plan: plan}
			if step.plan == nil {
				step.plan = &routes.PQOnlyPlan{State: routes.PQOff}
			}
			if res.Status != 200 {
				step.no = res.Body
			}
			steps[do] = step
		}
		return &routes.EditResult{Status: 200, Body: map[string]any{"ok": true}}, nil
	}, func(*routes.EditResult) (string, *i18n.Spec) { return "", nil })
	if !ok || len(steps) == 0 {
		return st, ok
	}
	st.res, st.writes, st.pushes = nil, nil, false
	return a.pqShown(c, ask, p, st, steps)
}

func (a *API) pqShown(c *gate.Call, ask pqAsk, p *pqSetting, st *editState, steps map[string]pqStep) (*editState, bool) {
	t := c.T()
	shown := func(do string) map[string]any {
		step, reasons := steps[do], []any{}
		add := func(code, text string) { reasons = append(reasons, map[string]any{"code": code, "text": text}) }
		if p.why != nil && (do == routes.PQKeep || do == routes.PQStrict) {
			add(p.whyCode, i18n.Render(p.why, t))
		}
		if step.no != nil {
			code, _ := step.no["code"].(string)
			text, _ := step.no["message"].(string)
			if text == "" {
				text, _ = step.no["error"].(string)
			}
			add(code, text)
		}
		changes := []any{}
		for _, f := range step.plan.Changes {
			changes = append(changes, map[string]any{"file": f.File, "lines": routes.LineDiff(f.Before, f.After, diffLines)})
		}
		return map[string]any{"offer": len(reasons) == 0 && (len(changes) > 0 || do == routes.PQPreferred && step.plan.Undone), "reasons": reasons, "changes": changes, "seen": step.plan.Print(), "file": step.plan.File, "left": list(step.plan.Left), "unsure": step.plan.Unsure}
	}
	on := steps[routes.PQStrict].plan
	covered, apart, passed := pqReach(p.data.in.Routers)
	body := map[string]any{"ok": true, "state": on.State, "undone": on.Undone, "version": p.result.Version.Version, "names": list(p.support.Strict()),
		"file": on.File, "folder": a.folderOf(on, p), "files": list(on.Files), "made": on.Made, "now": on.Now, "yaml": routes.PQOnlyText(p.support.Strict()),
		"result": p.result.Result, "classic": p.result.Period.Classic, "period": p.result.Period, "conflicts": p.result.Conflict,
		"covered": covered, "apart": apart, "passthrough": passed, "own": ownShown(p.own, t), "also": alsoShown(p.also, t), "here": p.here, "signIn": p.signIn,
		"kept": list(steps[routes.PQKeep].plan.Kept), "silent": list(p.silent), "idle": idleSeconds(p.points, p.own.Points), "link": a.pqLink(c, p), "errors": pqErrors(p.data.in.Routers),
		"keep": shown(routes.PQKeep), "on": shown(routes.PQStrict), "off": shown(routes.PQPreferred), "unkeep": shown(routes.PQUnkeep)}
	raw, err := json.Marshal(body)
	st.reply = gate.Reply{Status: 200, Ctype: "application/json", Body: raw}
	return st, err == nil
}

func (a *API) folderOf(plan *routes.PQOnlyPlan, p *pqSetting) string {
	if p.data.ag != nil {
		return ""
	}
	for _, f := range p.data.files {
		if plan.File != "" && (f.Path == plan.File || strings.HasSuffix(f.Path, "/"+plan.File)) {
			return filepath.Dir(f.Path)
		}
	}
	return ""
}

func ownShown(o routes.Way, t *i18n.Translations) map[string]any {
	out := map[string]any{"state": o.State, "hosts": list(o.Hosts), "routes": list(o.Routes), "points": list(o.Points), "label": o.Label, "why": ""}
	if o.Why != nil {
		out["why"] = i18n.Render(o.Why, t)
	}
	return out
}

func alsoShown(also []routes.Way, t *i18n.Translations) []any {
	out := []any{}
	for _, o := range also {
		out = append(out, ownShown(o, t))
	}
	return out
}

func pqReach(live []readiness.Router) (covered, apart, passed readiness.Names) {
	var a, b, c []string
	for _, r := range readiness.RealNames(live) {
		switch {
		case !r.TLS || r.Proto == "udp" || r.Name == "":
		case r.Passthrough:
			c = append(c, r.Name)
		case r.Conflicted:
			a = append(a, r.Name)
		case readiness.ProfileOf(r) != "default":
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

func (a *API) pqLink(c *gate.Call, p *pqSetting) any {
	if p.data.ag == nil {
		return nil
	}
	host := readiness.CleanHost(hostOfURL(p.data.ag.URL))
	if host == "" || !slices.Contains(p.own.Hosts, host) || p.own.State == routes.WayOpen {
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
	var points []string
	host := ""
	for _, r := range readiness.RealNames(live) {
		reach := readiness.ReachOf(r.Rule)
		if host == "" && r.Proto == "http" && r.TLS && !r.Passthrough && len(reach.Hosts) > 0 && len(r.EntryPoints) > 0 && (r.Conflicted || readiness.ProfileOf(r) == "default") {
			host, points = reach.Hosts[0], r.EntryPoints
		}
	}
	classic, quantum := probeUnknown, probeUnknown
	if host != "" {
		if address := a.probeAddress(&pqSetting{data: &readinessData{ag: ag}, settings: s, points: a.liveEntryPoints(c, ag)}, points[0]); address != "" {
			classic, quantum = classicHandshake(c.Request().Context(), address, host), quantumHandshake(c.Request().Context(), address, host)
		}
	}
	return jsonReply(200, map[string]any{"ok": true, "after": map[string]any{"known": known, "errors": pqErrors(live), "classic": classic, "pq": quantum}})
}

func (a *API) probeAddress(p *pqSetting, point string) string {
	if p.data.ag != nil || point == "" {
		return ""
	}
	v, _ := setting(p.settings, "traefik_api_url")
	u, err := url.Parse(settings.PyStrip(settings.PyStr(v)))
	if err != nil || u.Hostname() == "" {
		return ""
	}
	for _, m := range p.points {
		if settings.PyStr(inside(m, "name")) == point {
			text, _, _ := strings.Cut(settings.PyStr(inside(m, "address")), "/")
			if _, port, err := net.SplitHostPort(text); err == nil {
				return net.JoinHostPort(u.Hostname(), port)
			}
		}
	}
	return ""
}
