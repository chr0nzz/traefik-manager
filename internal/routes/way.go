package routes

import (
	"cmp"
	"context"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/readiness"
	"github.com/chr0nzz/traefik-manager/internal/tlsnames"
)

const (
	WayNone    = "none"
	WayOpen    = "open"
	WayKeep    = "keep"
	WayBlocked = "blocked"

	ownFiles = "file"
)

var wayRank = map[string]int{WayNone: 0, WayOpen: 1, WayKeep: 2, WayBlocked: 3}

type Way struct {
	State, Label                 string
	Hosts, Routes, Names, Points []string
	Why                          *i18n.Spec
	split                        bool
	group                        []wayRoute
	point                        EntryPoint
}

type WayLive struct {
	Kept    []string
	Own     []string
	Sites   []string
	Unread  bool
	AtRoot  bool
	Routers []readiness.Router
	Points  []EntryPoint
	Support tlsnames.Support
	Version func() string
}

type wayRoute struct {
	file, name, provider, proto, rule, options string
	points                                     []string
	tls, block, through, down, free, live      bool
	priority                                   int64
	reach                                      readiness.Reach
}

type WayFiles struct {
	routes   []wayRoute
	points   []EntryPoint
	profiles map[string][]*Dict
	support  tlsnames.Support
	lost     string
	sites    bool
	name     string
	made     []string
	held     map[string][]string
}

func NewWay(files []*Parsed, live WayLive, gone *WayFiles) *WayFiles {
	w := &WayFiles{points: slices.Clone(live.Points), profiles: map[string][]*Dict{}, held: map[string][]string{}, support: live.Support}
	for _, f := range files {
		if f.Unusable() {
			w.lost = f.Path
			continue
		}
		options := sectionOf(f.Display, "tls", "options")
		for _, name := range options.keys() {
			w.profiles[name] = append(w.profiles[name], asDict(options.M[name]))
			w.held[f.Path] = append(w.held[f.Path], name)
		}
		for _, proto := range []string{"http", "tcp"} {
			routers := sectionOf(f.Display, proto, "routers")
			for _, name := range routers.keys() {
				w.routes = append(w.routes, fileRoute(f.Path, proto, name, asDict(routers.M[name])))
			}
		}
	}
	for _, r := range readiness.RealNames(live.Routers) {
		name, provider, _ := strings.Cut(r.Name, "@")
		short := name
		if len(r.EntryPoints) == 1 {
			short = strings.TrimPrefix(name, r.EntryPoints[0]+"-")
		}
		if provider == ownFiles {
			o := w.find(r.Proto, name)
			if o == nil {
				o = w.find(r.Proto, short)
			}
			if o != nil {
				o.down, o.live, o.priority = o.down || r.Down, true, max(o.priority, r.Priority)
				if before := gone.find(r.Proto, o.name); o.free && (gone == nil || before != nil && before.free) {
					o.points = append(o.points, r.EntryPoints...)
				}
			}
			if o != nil || (gone.find(r.Proto, name) != nil || gone.find(r.Proto, short) != nil) {
				continue
			}
		}
		w.routes = append(w.routes, wayRoute{name: name, provider: provider, proto: r.Proto, rule: r.Rule, options: ownName(r.Options, provider), points: r.EntryPoints,
			tls: r.TLS && r.Proto != "udp", block: r.TLS, through: r.Passthrough, down: r.Down, live: true, priority: r.Priority, reach: readiness.ReachOf(r.Rule)})
	}
	for _, r := range w.routes {
		for _, p := range r.points {
			if !slices.ContainsFunc(w.points, func(e EntryPoint) bool { return e.Name == p }) {
				w.points = append(w.points, EntryPoint{Name: p})
			}
		}
	}
	if len(w.points) == 0 {
		w.points = []EntryPoint{{}}
	}
	return w
}

func WayTexts(ctx context.Context, texts [][2]string) (out []*Parsed) {
	budget := NewBudget()
	for _, f := range texts {
		p, err := ParseTextContext(ctx, budget, f[0], f[1])
		if err != nil {
			p = &Parsed{Path: f[0], ReadError: true, Display: NewDict()}
		}
		out = append(out, p)
	}
	return out
}

func fileRoute(file, proto, name string, d *Dict) wayRoute {
	r := wayRoute{file: file, name: name, provider: ownFiles, proto: proto, rule: shownText(d.GetOr("rule", nil)), points: profileTexts(d.GetOr("entryPoints", nil))}
	v, sent := d.Get("tls")
	tls, isMap := v.(*Dict)
	r.free = len(r.points) == 0
	r.block, r.tls = isMap, isMap || sent && truthy(v)
	r.options, r.through = ownName(shownText(tls.GetOr("options", nil)), ownFiles), truthy(tls.GetOr("passthrough", nil))
	r.reach = readiness.ReachOf(r.rule)
	return r
}

func ownName(profile, provider string) string {
	name, from, _ := strings.Cut(strings.TrimSpace(profile), "@")
	switch {
	case name == "" || name == defaultProfile && from == "":
		return defaultProfile
	case from == ownFiles || from == "" && provider == ownFiles:
		return name
	case from == "":
		return name + "@" + provider
	}
	return name + "@" + from
}

func (w *WayFiles) find(proto, name string) *wayRoute {
	if w == nil {
		return nil
	}
	i := slices.IndexFunc(w.routes, func(r wayRoute) bool { return r.file != "" && r.proto == proto && r.name == name })
	if i < 0 {
		return nil
	}
	return &w.routes[i]
}

func (w *WayFiles) Name() string { return cmp.Or(w.name, SharedProfile) }

func (w *WayFiles) HasOpen() bool { return len(w.profiles[w.Name()]) == 1 }

func (w *WayFiles) Choose(before *Dict, ledger yamlrt.Map, agentID string) {
	row, list := pqRow(ledger, agentID), w.profiles[SharedProfile]
	for _, name := range []string{OpenProfile, SharedProfile} {
		if own := w.profiles[name]; len(own) == 1 && (dictPrint(own[0]) == rowText(row, madeKey(name)) || name == OpenProfile && fitsOpen(own[0], before) == nil) {
			w.made = append(w.made, name)
		}
	}
	read := w.Proven()
	known := slices.ContainsFunc(read, func(file string) bool { return slices.Contains(w.held[file], SharedProfile) })
	stuck := slices.Contains(w.Others(), OpenProfile) || slices.ContainsFunc(w.points, func(e EntryPoint) bool { return e.TLS && ownName(e.Options, "") == OpenProfile })
	switch {
	case stuck && slices.Contains(w.made, OpenProfile) && w.open(OpenProfile) == nil:
		w.name = OpenProfile
	case len(list) == 0 && !slices.ContainsFunc(w.routes, func(r wayRoute) bool { return r.options == SharedProfile }):
	case len(list) == 1 && known && (slices.Contains(w.made, SharedProfile) && w.open(SharedProfile) == nil || fitsOpen(list[0], before) == nil):
	default:
		w.name = OpenProfile
	}
}

func (w *WayFiles) Others() (out []string) {
	for _, r := range w.routes {
		if r.file == "" && r.options != defaultProfile {
			out = append(out, r.options)
		}
	}
	return sortedSet(out)
}

func (r wayRoute) shown() string { return r.name + "@" + r.provider }

func (r wayRoute) on(p EntryPoint) (options string, yes bool) {
	switch {
	case len(r.points) > 0 && p.Name != "" && !slices.Contains(r.points, p.Name):
		return "", false
	case r.tls:
		return r.options, true
	case p.TLS && r.proto == "http":
		return ownName(p.Options, ""), true
	}
	return "", false
}

func (w *WayFiles) PointOf(host string) string {
	for _, r := range w.routes {
		for _, e := range w.points {
			if _, on := r.on(e); on && r.live && slices.Contains(r.reach.Hosts, host) {
				return e.Name
			}
		}
	}
	return ""
}

func saying(id string, params ...i18n.Param) *i18n.Spec { return &i18n.Spec{ID: id, Params: params} }

func (w *WayFiles) open(profile string) (why *i18n.Spec) {
	list := w.profiles[profile]
	if len(list) != 1 {
		return saying("Traefik Manager cannot see what the TLS profile %(profile)s allows", p("profile", profile))
	}
	curves := profileTexts(field(list[0], "curvePreferences"))
	if len(curves) > 0 && (!slices.ContainsFunc(curves, tlsnames.Classic) || w.support.Known && len(w.support.Refused(curves)) > 0) {
		return saying("The TLS profile %(profile)s takes only post-quantum encryption", p("profile", profile))
	}
	return nil
}

func (w *WayFiles) At(host string, point EntryPoint) (out Way) {
	out = Way{State: WayBlocked, Hosts: []string{host}, Points: []string{point.Name}}
	block := func(why *i18n.Spec) Way { out.Why = why; return out }
	var group []wayRoute
	add := func(r wayRoute) {
		group, out.Routes = append(group, r), sortedSet(append(out.Routes, r.shown()))
	}
	for _, r := range w.routes {
		if _, on := r.on(point); on && r.reach.May(host) && !(w.sites && w.beaten(r, host, point)) {
			add(r)
		}
	}
	if len(group) == 0 {
		return Way{State: WayNone}
	}
	if slices.IndexFunc(group, func(r wayRoute) bool { return r.proto != "tcp" || !r.through || !r.reach.Plain() }) < 0 {
		out.State = WayOpen
		return out
	}
	for _, r := range group {
		name, at := p("name", r.shown()), p("host", host)
		switch {
		case !r.reach.Plain() && len(group) == 1:
			return block(saying("The rule of %(name)s has no fixed host name, so Traefik cannot give it a TLS profile of its own", name))
		case !r.reach.Plain():
			return block(saying("%(name)s has no fixed host name and can also answer for %(host)s. With a profile for only one of them, Traefik would refuse requests", name, at))
		case r.proto == "tcp":
			return block(saying("%(name)s is a TCP route, which cannot get a TLS profile for older devices here", name))
		case r.down:
			return block(saying("Traefik reports an error on %(name)s", name))
		}
	}
	queue := []string{host}
	for i := 0; i < len(queue); i++ {
		for _, r := range w.routes {
			if _, on := r.on(point); !on || r.proto != "http" || !slices.Contains(r.reach.Hosts, queue[i]) {
				continue
			}
			for _, h := range r.reach.Hosts {
				if !slices.Contains(queue, h) {
					queue = append(queue, h)
				}
			}
			if !slices.Contains(out.Routes, r.shown()) {
				add(r)
			}
		}
	}
	profile, _ := group[0].on(point)
	for _, r := range group {
		if other, _ := r.on(point); other != profile {
			out.split, out.group, out.point = true, group, point
			return block(saying("Several routes on %(host)s use different TLS profiles, so Traefik uses the profile default for all of them. A profile of its own would not work", p("host", host)))
		}
	}
	if w.lost != "" {
		return block(saying("%(file)s cannot be read, so Traefik Manager cannot tell which routes are in it", p("file", pyBasename(w.lost))))
	}
	if profile == defaultProfile {
		return block(saying("%(name)s uses the TLS profile default", p("name", out.Routes[0])))
	}
	if why := w.open(profile); why != nil {
		return block(why)
	}
	out.State = WayOpen
	return out
}

func (w *WayFiles) judge(hosts []string) Way {
	worst := Way{State: WayNone}
	for _, host := range hosts {
		for _, point := range w.points {
			one := w.At(host, point)
			if one.State == WayNone {
				continue
			}
			if wayRank[one.State] > wayRank[worst.State] {
				worst.State, worst.Why, worst.split = one.State, one.Why, one.split
			}
			worst.Hosts, worst.Points, worst.Routes = sortedSet(append(worst.Hosts, one.Hosts...)), sortedSet(append(worst.Points, one.Points...)), sortedSet(append(worst.Routes, one.Routes...))
		}
	}
	return worst
}

func (w *WayFiles) Judge(hosts []string) Way {
	now := w.judge(hosts)
	if now.State != WayBlocked {
		return now
	}
	kept, names, why, label := w.keeping(now.Routes, w.Name(), func(wayRoute) bool { return true })
	if why == nil && w.Name() != OpenProfile {
		if same, _, _, _ := w.keeping(now.Routes, OpenProfile, func(wayRoute) bool { return true }); slices.Contains(w.made, OpenProfile) && w.open(OpenProfile) == nil && same.judge(hosts).State == WayOpen {
			kept = same
		}
	}
	if why == nil && len(names) > 0 {
		if then := kept.judge(hosts); then.State == WayOpen {
			now.State, now.Names, now.Why = WayKeep, names, nil
			return now
		} else if !now.split {
			now.Why = then.Why
		}
	} else if why != nil && !now.split {
		if then := kept.judge(hosts); then.State == WayOpen || then.split {
			now.Why, now.Label = why, label
		} else {
			now.Why = then.Why
		}
	}
	return now
}

func (w *WayFiles) keeping(shown []string, profile string, may func(wayRoute) bool) (kept *WayFiles, names []string, why *i18n.Spec, label string) {
	copied := *w
	kept = &copied
	kept.routes, kept.profiles = slices.Clone(w.routes), map[string][]*Dict{profile: {NewDict()}}
	for name, list := range w.profiles {
		kept.profiles[name] = list
	}
	for i, r := range kept.routes {
		if !slices.Contains(shown, r.shown()) || r.proto != "http" || r.options != defaultProfile || r.tls && !r.block {
			continue
		}
		name := p("name", r.shown())
		switch {
		case !may(r):
			continue
		case r.provider != ownFiles:
			if r.provider == "docker" || r.provider == "swarm" {
				label = "traefik.http.routers." + r.name + ".tls.options=" + w.Name() + "@" + ownFiles
			}
			why = saying("%(name)s does not come from a config file, so Traefik Manager cannot give it a TLS profile of its own", name)
		case r.file == "" || slices.ContainsFunc(kept.routes[:i], func(o wayRoute) bool { return o.file != "" && o.proto == r.proto && o.name == r.name }):
			why = saying("The route %(name)s is not in the config files Traefik Manager edits, or is there twice", p("name", r.name))
		case !r.block:
			why = saying("The route %(name)s gets its TLS settings from its entry point. Add tls with the certificate resolver to the route first", p("name", r.name))
		default:
			names = append(names, r.name)
		}
		kept.routes[i].options, kept.routes[i].tls = profile, true
	}
	return kept, sortedSet(names), why, label
}

func (w *WayFiles) Loose() (Way, bool) {
	for _, r := range w.routes {
		for _, point := range w.points {
			if options, on := r.on(point); on && options == defaultProfile && !r.reach.Plain() && !r.through {
				return Way{State: WayBlocked, Routes: []string{r.shown()}, Points: []string{point.Name},
					Why: saying("The rule of %(name)s has no fixed host name, so Traefik cannot give it a TLS profile of its own", p("name", r.shown()))}, true
			}
		}
	}
	return Way{}, false
}
