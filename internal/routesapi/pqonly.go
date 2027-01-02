package routesapi

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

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
	tmName       = "Traefik Manager"
	nameWait     = 2 * time.Second
	mostMaybe    = 2
	confirmTime  = 60
	moreTime     = 300
	writeMargin  = 3
	agentMargin  = 15
	lateAfter    = 30
	readyTime    = 600
	idleMost     = 3600
)

var quietProviders = []string{"file", "docker", "swarm", "dockerswarm", "ecs", "nomad", "consulcatalog", "internal", "acme", "tailscale", "kubernetesingress", "kubernetesingressnginx", "kubernetesgateway", "knative", "traefik"}

type pqAsk struct {
	server, hostname, port, seen, do, mark string
	open                                   []string
	force, lockout, anyway, auto, tm       bool
}

type pqSetting struct {
	data     *readinessData
	settings yamlrt.Map
	ledger   yamlrt.Map
	support  tlsnames.Support
	note     routes.PQNote
	way      *routes.WayFiles
	own      routes.Way
	also     []routes.Way
	sites    []routes.Site
	signs    []string
	maybe    []string
	points   []yamlrt.Map
	here     bool
	why      *i18n.Spec
	whyCode  string
	tmStrict bool
	tmShut   []string
	tmNo     *i18n.Spec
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
	p = &pqSetting{data: d, settings: s, support: tlsnames.SupportOf(d.in.Version)}
	if p.ledger, ok = dictSetting(s, "managed_middlewares"); !ok {
		return nil, nil, false
	}
	p.note = routes.NoteOf(p.ledger, ask.server)
	p.points = a.liveEntryPoints(c, d.ag)
	p.way = routes.NewWay(d.files, routes.WayLive{Routers: d.in.Routers, Points: pointsOf(p.points), Support: p.support}, nil)
	before := routes.DefaultBefore(d.files, p.ledger, ask.server)
	p.way.Choose(before, p.ledger, ask.server)
	services := a.servicesHere(c, d.ag)
	used := a.ownHosts(c, s, d.ag, ask)
	p.own, p.also = findOwn(p.way, used, a.leadingHere(c, d, used, services))
	own := p.hosts(routes.WayKeep, routes.WayOpen, routes.WayBlocked)
	p.sites = p.way.Sites(own, before)
	p.signs, p.maybe = a.signInSites(c, p, services)
	for _, h := range cleanHosts(c.HostName(), ask.hostname) {
		p.here = p.here || slices.Contains(p.own.Hosts, h)
	}
	holds := slices.ContainsFunc(d.in.Profiles, func(x readiness.Profile) bool { return x.Name == "default" })
	p.whyCode, p.why = a.pqRefusal(c, d, p.support, holds)
	if p.why == nil && p.needsProof() && !p.provable() {
		p.whyCode, p.why = "no_proof", why("Traefik Manager cannot let older devices reach its own address here, and the access log does not show which encryption a browser uses. So nobody could confirm the switch safely")
	}
	p.shutTM(own, before)
	return p, nil, true
}

func (p *pqSetting) shutTM(own []string, before *routes.Dict) {
	p.tmStrict = p.own.State == routes.WayKeep && (p.strictNow() || p.note.Tm)
	var fixed *i18n.Spec
	for _, s := range p.way.Sites(nil, before) {
		if s.State != routes.SiteOpen || !slices.ContainsFunc(s.Hosts, func(h string) bool { return slices.Contains(own, h) }) {
			continue
		}
		if p.tmShut = union(p.tmShut, s.Names); !s.CanClose {
			fixed = s.Why
		}
	}
	switch {
	case !p.here:
		p.tmNo = why("You can only change this when you open Traefik Manager through this Traefik. Otherwise nobody could test that you get back in")
	case !p.provable():
		p.tmNo = why("The access log does not show which encryption a browser uses. So nobody could confirm it safely")
	case fixed != nil:
		p.tmNo = fixed
	case p.own.State == routes.WayOpen && len(p.tmShut) == 0:
		p.tmNo = why("Traefik passes the encryption of Traefik Manager through and cannot change it")
	}
}

func (p *pqSetting) closesTM(ask pqAsk) bool {
	return ask.tm && (p.own.State == routes.WayOpen || p.own.State == routes.WayKeep && !p.strictNow())
}

func (p *pqSetting) needsProof() bool {
	return p.here && (p.own.State == routes.WayBlocked || p.tmStrict && p.strictNow() && p.provable()) || p.note.Prove
}

func (p *pqSetting) provable() bool { return p.data.in.Count != nil && p.data.in.Count.Known }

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

type addressBook struct {
	resolve func(host string) []string
	known   map[string][]string
}

func (b *addressBook) of(host string) []string {
	if ip := net.ParseIP(host); ip != nil {
		return []string{ip.String()}
	}
	if b.resolve == nil {
		return nil
	}
	if b.known == nil {
		b.known = map[string][]string{}
	}
	list, asked := b.known[host]
	if !asked {
		for _, one := range b.resolve(host) {
			if ip := net.ParseIP(one); ip != nil {
				list = append(list, ip.String())
			}
		}
		b.known[host] = list
	}
	return list
}

func (b *addressBook) same(u *url.URL, address string) (same, sure bool) {
	port := func(u *url.URL) string {
		if u.Port() != "" {
			return u.Port()
		}
		return map[string]string{"https": "443", "http": "80"}[strings.ToLower(u.Scheme)]
	}
	to, err := url.Parse(strings.TrimSpace(address))
	if err != nil || to.Hostname() == "" || port(to) != port(u) {
		return false, true
	}
	mine, other := strings.ToLower(u.Hostname()), strings.ToLower(to.Hostname())
	if mine == other {
		return true, true
	}
	a, c := b.of(mine), b.of(other)
	if slices.ContainsFunc(a, func(ip string) bool { return slices.Contains(c, ip) }) {
		return true, true
	}
	return false, len(a) > 0 && len(c) > 0
}

func (a *API) signInSites(c *gate.Call, p *pqSetting, services map[string][]string) (ids, maybe []string) {
	var places []string
	if on, _ := setting(p.settings, "oidc_enabled"); settings.Truthy(on) {
		v, _ := setting(p.settings, "oidc_provider_url")
		places = append(places, settings.PyStr(v))
	}
	for _, m := range a.liveList(c, p.data.ag, "middlewares") {
		if address := settings.PyStr(inside(m, "forwardAuth", "address")); address != "" {
			places = append(places, address)
		}
	}
	look := &addressBook{}
	ctx, cancel := context.WithTimeout(c.Request().Context(), nameWait)
	defer cancel()
	if p.data.ag == nil {
		look.resolve = func(host string) []string {
			names := a.Names
			if names == nil {
				names = net.DefaultResolver.LookupHost
			}
			list, _ := names(ctx, strings.TrimSuffix(host, ".")+".")
			if len(list) == 0 {
				list, _ = names(ctx, host)
			}
			return list
		}
	}
	for _, place := range places {
		u, err := url.Parse(strings.TrimSpace(place))
		if err != nil || u.Hostname() == "" {
			continue
		}
		host, found, near := readiness.CleanHost(u.Hostname()), false, []string{}
		for _, s := range p.sites {
			leads, could := slices.Contains(s.Hosts, host), false
			for _, r := range p.data.in.Routers {
				if !slices.Contains(s.Routes, r.Name) {
					continue
				}
				for _, address := range services[serviceOf(r)] {
					same, sure := look.same(u, address)
					leads, could = leads || same, could || !same && !sure
				}
			}
			if leads {
				found, ids = true, union(ids, []string{s.ID})
			} else if could {
				near = append(near, s.ID)
			}
		}
		if !found && len(near) > 0 && len(near) <= mostMaybe {
			maybe = union(maybe, near)
		}
	}
	return ids, slices.DeleteFunc(maybe, func(id string) bool { return slices.Contains(ids, id) })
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
	ask := pqAsk{server: word("server"), hostname: word("hostname"), port: word("port"), do: routes.PQLook}
	if st, missing := a.agentMissing(c, ask.server); missing {
		return st, true
	}
	said := func(r gate.Reply, ok bool) (*editState, bool) { return &editState{held: &heldLog{}, reply: r}, ok }
	switch {
	case word("mark") != "":
		return said(a.pqMark(c, word("mark")))
	case word("curve") != "":
		ask.mark = word("curve")
		return said(jsonReply(200, map[string]any{"ok": true, "browser": a.markedCurve(c, ask, 0)}))
	case word("after") == "1":
		return said(a.pqAfter(c, ask))
	}
	p, no, ok := a.pqSetting(c, ask)
	if !ok || no != nil {
		return said(orReply(no), ok)
	}
	ask.tm = p.tmStrict
	rows, chosen := p.rows(a.pqDays(c, ask.server), c)
	pick, _ := p.pick(chosen)
	plan, refused, st, ok := a.pqTry(c, ask, p, pick)
	if !ok || plan == nil {
		return st, ok
	}
	st.reply, ok = a.pqCard(c, ask, p, plan, refused, rows)
	return st, ok
}

type pqPick struct {
	open, close, stay, strict []string
}

func (p *pqSetting) pick(ids []string) (out pqPick, ok bool) {
	ok = true
	for _, s := range p.sites {
		wanted := slices.Contains(ids, s.ID)
		switch {
		case s.State == routes.SiteOpen && (wanted || !s.CanClose):
			if out.stay = append(out.stay, s.ID); s.CanClose {
				out.open = append(out.open, s.Names...)
			}
		case s.State == routes.SiteOpen:
			out.strict, out.close = append(out.strict, s.ID), append(out.close, s.Names...)
		case wanted && s.CanOpen:
			out.stay, out.open = append(out.stay, s.ID), append(out.open, s.Names...)
		default:
			ok = ok && !wanted
			out.strict = append(out.strict, s.ID)
		}
	}
	return out, ok && !slices.ContainsFunc(ids, func(id string) bool {
		return !slices.ContainsFunc(p.sites, func(s routes.Site) bool { return s.ID == id })
	})
}

func (p *pqSetting) tm(states ...string) (names, all []string) {
	for _, o := range append([]routes.Way{p.own}, p.also...) {
		if o.State == routes.WayKeep {
			names = union(names, o.Names)
		}
		if slices.Contains(states, o.State) {
			all = union(all, o.Routes)
		}
	}
	return names, all
}

func (p *pqSetting) hosts(states ...string) (hosts []string) {
	for _, o := range append([]routes.Way{p.own}, p.also...) {
		if slices.Contains(states, o.State) {
			hosts = union(hosts, o.Hosts)
		}
	}
	return hosts
}

func (p *pqSetting) strictNow() bool {
	return slices.ContainsFunc(readiness.Check(p.data.in, i18n.Null).Profiles, func(r readiness.ProfileRow) bool { return r.Name == "default" && r.State == "strict" })
}

var pqActions = []string{routes.PQLook, routes.PQPrepare, routes.PQStrict, routes.PQConfirm, routes.PQMore, routes.PQBack, routes.PQOff, routes.PQUnkeep}

func (a *API) pqSave(c *gate.Call) (*editState, bool) {
	b, ok := flaskjson.Read(c)
	if !ok {
		return nil, false
	}
	d := flaskjson.AsDict(flaskjson.Silent(b))
	if !d.OK || !textFields(d.M, "server", "hostname", "port", "seen", "do", "mark") {
		return badBody(c), true
	}
	word := func(k string) string { s, _ := d.Get(k, "").(string); return settings.PyStrip(s) }
	is := func(k string) bool { return d.Get(k, false) == true }
	ask := pqAsk{server: word("server"), hostname: word("hostname"), port: word("port"), seen: word("seen"), do: word("do"), mark: word("mark"), force: is("force"), lockout: is("lockout"), anyway: is("anyway"), tm: is("tmStrict")}
	if v := d.Get("open", nil); v != nil {
		open, isList := v.([]any)
		if !isList {
			return badBody(c), true
		}
		for _, id := range open {
			name, isText := id.(string)
			if !isText {
				return badBody(c), true
			}
			ask.open = append(ask.open, name)
		}
	}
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
		raw, err := json.Marshal(body)
		return &editState{held: &heldLog{}, reply: gate.Reply{Status: 409, Ctype: "application/json", Body: raw}}, err == nil
	}
	if slices.Contains([]string{routes.PQMore, routes.PQBack, routes.PQOff}, ask.do) {
		return a.pqEdit(c, ask, &pqSetting{support: tlsnames.SupportOf(a.versionOnce(c, ask.server)())}, pqPick{})
	}
	p, no, ok := a.pqSetting(c, ask)
	if !ok || no != nil {
		return &editState{held: &heldLog{}, reply: orReply(no)}, ok
	}
	if ask.do == routes.PQConfirm {
		if p.needsProof() && a.markedCurve(c, ask, p.note.At) != "pq" {
			return refuse("not_proven", why("This browser did not show that it can do post-quantum encryption. Confirm from another browser or device, or go back"))
		}
		return a.pqEdit(c, ask, p, pqPick{})
	}
	if ask.do == routes.PQUnkeep {
		if p.strictNow() {
			return refuse("still_on", why("Turn post-quantum only off first"))
		}
		return a.pqEdit(c, ask, p, pqPick{})
	}
	pick, known := p.pick(ask.open)
	switch {
	case p.why != nil:
		return refuse(p.whyCode, p.why)
	case !known:
		return refuse("changed_since", why("The config changed since you looked. Look at the change again"))
	case p.closesTM(ask) && p.tmNo != nil:
		return refuse("tm_open", p.tmNo)
	case ask.do == routes.PQLook:
		return a.pqPreview(c, ask, p, pick)
	case ask.seen == "":
		return refuse("not_seen", why("Look at the change first, then confirm it"))
	case ask.do == routes.PQStrict && p.needsTick() && !ask.lockout:
		return refuse("needs_lockout", why("It is not certain that you can still reach Traefik Manager afterwards. Confirm that you know the way back"))
	case ask.do == routes.PQStrict && p.closesTM(ask) && a.markedCurve(c, ask, 0) != "pq":
		return refuse("not_proven", why("This browser did not show that it can do post-quantum encryption, so it could not open Traefik Manager any more. Nothing is post-quantum only yet"))
	case ask.do == routes.PQStrict && p.closesTM(ask) && !linkTakes(c, p):
		return refuse("link", why("Traefik Manager could not reach this agent with post-quantum encryption, so it would lose it. Nothing is post-quantum only yet"))
	case ask.do == routes.PQStrict && !ask.anyway:
		if failed := a.testAll(c, ask, p, pick.stay); len(failed) > 0 {
			return refuse("test_failed", why("The test did not work for every site"), "failed", failed)
		}
	}
	return a.pqEdit(c, ask, p, pick)
}

func (p *pqSetting) needsTick() bool { return p.own.State == routes.WayBlocked }

func (a *API) pqInput(ask pqAsk, p *pqSetting, pick pqPick) routes.PQOnlyInput {
	now := a.now().Unix()
	in := routes.PQOnlyInput{Do: ask.do, Force: ask.force, Auto: ask.auto, Support: p.support, Now: now, Open: sorted(pick.open), Close: sorted(pick.close)}
	wait := int64(confirmTime)
	if ask.server != "" {
		wait += agentMargin
	}
	if ask.do == routes.PQMore {
		wait = moreTime
	}
	in.Until = now + wait + writeMargin
	if p.way != nil {
		in.Read, in.Others = p.way.Proven(), p.way.Others()
		in.Tm, in.TmAll = p.tm(routes.WayKeep, routes.WayOpen)
		if in.Strict = ask.tm && p.own.State != routes.WayBlocked; in.Strict {
			in.Tm, in.Shut = nil, sorted(p.tmShut)
		}
		in.Ready = now + int64(min(idleSeconds(p.points, p.own.Points), idleMost)+readyTime)
		in.Hosts = p.hosts(routes.WayKeep, routes.WayOpen)
	}
	if in.Names = p.support.Strict(); len(in.Names) == 0 {
		in.Names = []string{"X25519MLKEM768"}
	}
	return in
}

func sorted(list []string) []string {
	list = slices.Clone(list)
	slices.Sort(list)
	return slices.Compact(list)
}

func (a *API) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func notSafe(c *gate.Call) *routes.EditResult {
	return &routes.EditResult{Status: 409, Body: map[string]any{"ok": false, "code": routes.PQNotSafe, "message": i18n.Render(why("The config files cannot be changed safely here, for example because of a YAML anchor or a template"), c.T())}}
}

func (a *API) pqRun(c *gate.Call, ask pqAsk, p *pqSetting, pick pqPick, note func(*routes.PQOnlyPlan) (string, *i18n.Spec)) (plan *routes.PQOnlyPlan, st *editState, ok bool) {
	input := a.pqInput(ask, p, pick)
	in := editInput{agentID: ask.server, scope: scopeOf(ask.server), way: true}
	if note != nil {
		in.action, in.curves = "tls options save", input.Names
	}
	st, ok = a.entityEditIn(c, in, func(env *routes.EditEnv, ag *routes.SaveAgent, unknown bool, _ *agentcfg.Agent) (*routes.EditResult, error) {
		input.Agent, input.UnknownAgent = ag, unknown
		res, made, err := routes.PQOnly(env, input)
		if err != nil && c.Refused() {
			return nil, err
		}
		if err != nil {
			return notSafe(c), nil
		}
		if plan = made; res.Status == 200 && ask.seen != "" && ask.seen != plan.Print() {
			msg := i18n.Render(why("The config changed since you looked. Look at the change again"), c.T())
			return &routes.EditResult{Status: 409, Body: map[string]any{"ok": false, "code": "changed_since", "message": msg}}, nil
		}
		if res.Status == 200 {
			res.Body["did"], res.Body["file"], res.Body["next"], res.Body["changed"] = ask.do, plan.File, plan.Next, plan.Changed
			res.Body["moved"], res.Body["tmStays"] = plan.Moved, plan.TmOpen
			if len(plan.Lost) > 0 {
				res.Body["lost"], res.Body["lostText"] = list(plan.Lost), i18n.Render(lostNote(plan), c.T())
			}
		}
		return res, nil
	}, func(res *routes.EditResult) (string, *i18n.Spec) {
		if note == nil {
			return "", nil
		}
		return note(plan)
	})
	return plan, st, ok
}

func (a *API) pqEdit(c *gate.Call, ask pqAsk, p *pqSetting, pick pqPick) (*editState, bool) {
	_, st, ok := a.pqRun(c, ask, p, pick, func(plan *routes.PQOnlyPlan) (string, *i18n.Spec) {
		switch ask.do {
		case routes.PQPrepare:
			return "success", why("The sites that accept older devices have their TLS profile")
		case routes.PQStrict:
			return "warning", why("Post-quantum only is on and waits for your answer")
		case routes.PQConfirm:
			return "success", why("Post-quantum only was confirmed")
		case routes.PQMore:
			return "", nil
		case routes.PQOff, routes.PQUnkeep:
			if len(plan.Lost) > 0 {
				return "warning", lostNote(plan)
			}
			if ask.do == routes.PQUnkeep {
				return "success", why("The TLS profile for older devices was removed from your routes")
			}
			return "warning", why("Post-quantum only was turned off")
		}
		return "warning", backNote(ask, plan)
	})
	return st, ok
}

func lostNote(plan *routes.PQOnlyPlan) *i18n.Spec {
	list := plan.LostWhy[0]
	for _, one := range plan.LostWhy[1:] {
		list = &i18n.Spec{ID: "%(one)s; %(more)s", Params: []i18n.Param{{Key: "one", Value: list}, {Key: "more", Value: one}}}
	}
	return why("Post-quantum only is off. Some sites did not get their own TLS profile back. %(sites)s", i18n.Param{Key: "sites", Value: list})
}

func backNote(ask pqAsk, plan *routes.PQOnlyPlan) *i18n.Spec {
	switch {
	case plan.Changed:
		return why("Post-quantum only could not go back completely, because somebody changed the config files meanwhile. Look at it in TLS Options")
	case ask.auto && plan.TmOpen:
		return why("Nobody confirmed post-quantum only, so Traefik Manager went back by itself. The sites are as before, but Traefik Manager now accepts older devices")
	case ask.auto:
		return why("Nobody confirmed post-quantum only, so Traefik Manager went back by itself. The same devices can connect as before")
	}
	if plan.TmOpen {
		return why("Post-quantum only went back. The sites are as before, but Traefik Manager now accepts older devices")
	}
	return why("Post-quantum only went back. The same devices can connect as before")
}

func (a *API) pqTry(c *gate.Call, ask pqAsk, p *pqSetting, pick pqPick) (plan *routes.PQOnlyPlan, refused map[string]any, st *editState, ok bool) {
	plan, st, ok = a.pqRun(c, ask, p, pick, nil)
	if !ok || plan == nil {
		return plan, nil, st, ok
	}
	if st.res != nil {
		if no := st.res.Preflight(); no != nil {
			refused = no.Body
		}
	} else if st.reply.Status != 200 {
		json.Unmarshal(st.reply.Body, &refused)
	}
	st.res, st.writes, st.pushes = nil, nil, false
	return plan, refused, st, true
}

func reasonOf(no map[string]any) (code, text string) {
	code, _ = no["code"].(string)
	if text, _ = no["message"].(string); text == "" {
		text, _ = no["error"].(string)
	}
	return code, text
}

func (a *API) pqPreview(c *gate.Call, ask pqAsk, p *pqSetting, pick pqPick) (*editState, bool) {
	plan, refused, st, ok := a.pqTry(c, ask, p, pick)
	if !ok || plan == nil {
		return st, ok
	}
	if refused != nil {
		code, text := reasonOf(refused)
		st.reply = mustJSON(409, map[string]any{"ok": false, "code": code, "message": text, "error": text})
		return st, true
	}
	changes := []any{}
	for _, f := range plan.Changes {
		changes = append(changes, map[string]any{"file": f.File, "lines": routes.LineDiff(f.Before, f.After, diffLines)})
	}
	opens, closes := p.changes(pick, ask.tm, plan.Now != routes.PQOff)
	instead := ""
	if plan.Instead != nil {
		instead = i18n.Render(plan.Instead, c.T())
	}
	raw, err := json.Marshal(map[string]any{"ok": true, "strict": len(pick.strict), "open": list(pick.stay), "next": plan.Next, "on": plan.Now != routes.PQOff, "opens": opens, "closes": closes, "merged": list(plan.Merged), "profile": plan.Profile, "instead": instead, "reopens": plan.Now != routes.PQOff && plan.State == routes.PQOff, "tick": p.needsTick() && plan.Next, "seen": plan.Print(),
		"file": plan.File, "folder": a.folderOf(plan, p), "made": plan.Made, "changes": changes, "idle": idleSeconds(p.points, nil), "here": p.here && plan.Moved})
	st.reply = gate.Reply{Status: 200, Ctype: "application/json", Body: raw}
	return st, err == nil
}

func (p *pqSetting) changes(pick pqPick, tm, on bool) (opens, closes []string) {
	opens, closes = []string{}, []string{}
	if has := p.own.State == routes.WayOpen || p.own.State == routes.WayKeep; has && on && p.tmStrict && !tm {
		opens = append(opens, tmName)
	} else if has && tm && !(on && p.tmStrict) {
		closes = append(closes, tmName)
	}
	for _, s := range p.sites {
		name, _, _ := strings.Cut(s.ID, "@")
		switch stays := slices.Contains(pick.stay, s.ID); {
		case stays && on && s.State != routes.SiteOpen:
			opens = append(opens, name)
		case !stays && (s.State == routes.SiteOpen || !on && s.State == routes.SiteDefault):
			closes = append(closes, name)
		}
	}
	return opens, closes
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

func (a *API) pqCard(c *gate.Call, ask pqAsk, p *pqSetting, plan *routes.PQOnlyPlan, refused map[string]any, rows []pqRow) (gate.Reply, bool) {
	t, reasons := c.T(), []any{}
	add := func(code, text string) { reasons = append(reasons, map[string]any{"code": code, "text": text}) }
	if p.why != nil {
		add(p.whyCode, i18n.Render(p.why, t))
	} else if code, text := reasonOf(refused); refused != nil && code != routes.PQWaiting {
		add(code, text)
	}
	open := 0
	for _, r := range rows {
		if r.State == routes.SiteOpen {
			open++
		}
	}
	left := int64(0)
	if p.note.Until > 0 && !p.note.Wait {
		left = max(1, p.note.Until-writeMargin-a.now().Unix())
	}
	body := map[string]any{"ok": true, "state": plan.State, "left": left, "more": p.note.More, "wait": p.note.Wait, "went": p.note.Went, "reopened": p.note.Reopened && p.note.Wait, "undo": p.note.Undo && p.note.Wait, "tmStays": p.note.TmOpen && p.note.Until == 0, "profile": p.way.Name(), "defined": p.way.HasOpen(), "late": p.note.Until > 0 && a.now().Unix() > p.note.Until+lateAfter,
		"strict": len(rows) - open, "open": open, "rows": rows, "tm": p.tmShown(plan.State, t), "here": p.here, "prove": p.needsProof(), "offer": len(reasons) == 0, "reasons": reasons,
		"names": list(p.support.Strict()), "link": a.pqLink(c, p), "errors": pqErrors(p.data.in.Routers), "counted": a.pqCounted(c, ask.server, p), "idle": idleSeconds(p.points, p.own.Points), "profiles": p.note.Chosen || p.own.State == routes.WayOpen}
	raw, err := json.Marshal(body)
	return gate.Reply{Status: 200, Ctype: "application/json", Body: raw}, err == nil
}

func (p *pqSetting) tmShown(state string, t *i18n.Translations) map[string]any {
	out := wayShown(p.own, t)
	no := p.tmNo
	if state == routes.PQChanged || state == routes.PQForeign {
		no = why("To change this for Traefik Manager, turn post-quantum only off first")
	}
	if no != nil {
		out["no"] = i18n.Render(no, t)
	}
	out["strict"] = p.tmStrict
	out["can"] = p.own.State == routes.WayOpen && no == nil || p.own.State == routes.WayKeep && (p.tmStrict || no == nil)
	return out
}

func wayShown(o routes.Way, t *i18n.Translations) map[string]any {
	out := map[string]any{"state": o.State, "hosts": list(o.Hosts), "routes": list(o.Routes), "label": o.Label, "why": ""}
	if o.Why != nil {
		out["why"] = i18n.Render(o.Why, t)
	}
	return out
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

func (a *API) pqLink(c *gate.Call, p *pqSetting) string {
	if p.data.ag == nil || p.own.State == routes.WayOpen {
		return ""
	}
	if host := readiness.CleanHost(hostOfURL(p.data.ag.URL)); slices.Contains(p.own.Hosts, host) {
		return host
	}
	return ""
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
