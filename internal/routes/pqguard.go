package routes

import (
	"context"
	"slices"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/tlsnames"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type WayGuard struct {
	Refused *i18n.Spec
	Texts   map[string]string
	added   []string
	profile string
	unread  bool
}

type wayPlace struct {
	host  string
	point EntryPoint
}

func (w *WayFiles) judgeAll(places []wayPlace) Way {
	worst := Way{State: WayNone}
	for _, at := range places {
		if one := w.At(at.host, at.point); wayRank[one.State] > wayRank[worst.State] {
			worst = one
		}
	}
	return worst
}

func GuardWay(ctx context.Context, t *i18n.Translations, before, after [][2]string, live WayLive, hosts []string, fix bool) *WayGuard {
	was := NewWay(WayTexts(ctx, before), live, nil)
	kept := was.named(live.Kept)
	whole := slices.ContainsFunc(kept, func(r wayRoute) bool { return !r.reach.Part })
	for _, r := range kept {
		if !live.AtRoot || !whole || !r.reach.Part {
			hosts = sortedSet(append(slices.Clone(hosts), r.reach.Hosts...))
		}
	}
	if why := was.keepSites(NewWay(WayTexts(ctx, after), live, was), live.Sites); why != nil {
		return &WayGuard{Refused: why}
	}
	var places []wayPlace
	var leads []wayRoute
	for _, h := range hosts {
		for _, point := range was.points {
			if at := (wayPlace{h, point}); was.At(h, point).State == WayOpen {
				places, leads = append(places, at), append(leads, was.leading(at)...)
			}
		}
	}
	if len(places) == 0 && live.Unread {
		return &WayGuard{unread: true}
	}
	if len(places) == 0 {
		return nil
	}
	now := NewWay(WayTexts(ctx, after), live, was)
	out, there := &WayGuard{Texts: map[string]string{}, profile: leads[0].options, unread: live.Unread}, false
	for _, at := range slices.Clone(places) {
		if len(now.leading(at)) > 0 {
			there = true
			continue
		}
		for _, r := range was.leading(at) {
			for _, moved := range now.successors(was, r) {
				for _, point := range now.points {
					if _, on := moved.on(point); on {
						there = true
						for _, h := range moved.reach.Hosts {
							places = append(places, wayPlace{h, point})
						}
					}
				}
			}
		}
	}
	if there && slices.ContainsFunc(leads, func(r wayRoute) bool { return r.options == OpenProfile }) && !was.sameProfile(now, OpenProfile) {
		out.Refused = wayProfile(OpenProfile)
		return out
	}
	if there && slices.ContainsFunc(leads, func(r wayRoute) bool { return r.options == SharedProfile }) && !was.stays(now, SharedProfile) {
		out.Refused = wayProfile(SharedProfile)
		return out
	}
	then := now.judgeAll(places)
	if then.State == WayBlocked && fix {
		then = out.fix(ctx, t, was, now, then, places, after)
	}
	if then.State == WayBlocked {
		out.Refused = out.closing(was, then)
	}
	return out
}

func wayProfile(name string) *i18n.Spec {
	return saying("The TLS profile %(name)s lets older devices reach Traefik Manager. It cannot be changed that way, renamed or removed while it does. If you no longer need it, first use %(off)s, then %(unkeep)s", p("name", name),
		p("off", &i18n.Spec{ID: "Turn off"}), p("unkeep", &i18n.Spec{ID: "Remove the profiles"}))
}

func (w *WayFiles) stays(now *WayFiles, profile string) bool {
	was, list := w.profiles[profile], now.profiles[profile]
	if len(was) != 1 {
		return true
	}
	return len(list) == 1 && now.open(profile) == nil && tlsRank[shownText(field(list[0], "minVersion"))] <= max(tlsRank[""], tlsRank[shownText(field(was[0], "minVersion"))]) && (field(list[0], "clientAuth") == nil || field(was[0], "clientAuth") != nil)
}

func (w *WayFiles) keepSites(now *WayFiles, sites []string) *i18n.Spec {
	if !w.strictDefault() || !now.strictDefault() {
		return nil
	}
	for _, r := range w.named(sites) {
		if r.options == defaultProfile || w.open(r.options) != nil || w.stays(now, r.options) {
			continue
		}
		moved := now.find(r.proto, r.name)
		if moved != nil && (moved.options == r.options || (r.options == SharedProfile || r.options == OpenProfile) && len(now.profiles[r.options]) == 0) {
			return saying("The TLS profile %(name)s lets older devices reach sites you chose, for example %(route)s. It cannot refuse them, be renamed or be removed while it is needed. First press Change in TLS Options and make those sites post-quantum only", p("name", r.options), p("route", r.shown()))
		}
	}
	return nil
}

func (w *WayFiles) named(names []string) (out []wayRoute) {
	for _, r := range w.routes {
		if r.file != "" && r.proto == "http" && slices.Contains(names, r.name) {
			out = append(out, r)
		}
	}
	return out
}

func (w *WayFiles) successors(was *WayFiles, r wayRoute) (out []wayRoute) {
	if same := w.find(r.proto, r.name); same != nil {
		return []wayRoute{*same}
	}
	for _, like := range []func(o wayRoute) bool{
		func(o wayRoute) bool { return o.rule == r.rule },
		func(o wayRoute) bool {
			return slices.ContainsFunc(o.reach.Hosts, func(h string) bool { return slices.Contains(r.reach.Hosts, h) })
		},
		func(o wayRoute) bool { return o.options == r.options && o.options != defaultProfile },
	} {
		for _, o := range w.routes {
			if r.file != "" && o.file != "" && o.proto == r.proto && was.find(o.proto, o.name) == nil && like(o) {
				out = append(out, o)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

type Followed struct {
	Keep []string
	Own  map[string][]string
}

func KeptAfter(ctx context.Context, before, after [][2]string, live WayLive, also ...string) *Followed {
	was, now, names := NewWay(WayTexts(ctx, before), WayLive{}, nil), NewWay(WayTexts(ctx, after), WayLive{}, nil), slices.Clone(also)
	for _, name := range live.Kept {
		var next []wayRoute
		for _, r := range was.named([]string{name}) {
			next = append(next, now.successors(was, r)...)
		}
		if len(next) == 0 {
			names = append(names, name)
		}
		for _, r := range next {
			names = append(names, r.name)
		}
	}
	out := &Followed{Own: map[string][]string{}}
	for _, name := range live.Own {
		if now.find("http", name) != nil {
			continue
		}
		for _, r := range was.named([]string{name}) {
			for _, o := range now.successors(was, r) {
				out.Own[name] = sortedSet(append(out.Own[name], o.name))
			}
		}
	}
	if names = sortedSet(names); !slices.Equal(names, sortedSet(slices.Clone(live.Kept))) {
		out.Keep = names
	}
	if out.Keep == nil && len(out.Own) == 0 {
		return nil
	}
	return out
}

func (g *WayGuard) closing(was *WayFiles, then Way) *i18n.Spec {
	if !then.split {
		return saying("This would close the way to Traefik Manager. %(why)s", p("why", then.Why))
	}
	var fits, odd []wayRoute
	for _, r := range then.group {
		if options, _ := r.on(then.point); options == g.profile {
			fits = append(fits, r)
		} else if odd = append(odd, r); !was.holds(r) {
			return saying("This would close the way to Traefik Manager. Choose no profile or %(open)s", p("open", g.profile))
		}
	}
	for _, r := range odd {
		for _, h := range r.reach.Hosts {
			if slices.ContainsFunc(fits, func(o wayRoute) bool { return slices.Contains(o.reach.Hosts, h) }) {
				return saying("This would close the way to Traefik Manager. On %(host)s, %(name)s uses another TLS profile. Give it the profile %(open)s first, or leave out that host", p("host", h), p("name", r.shown()), p("open", g.profile))
			}
		}
	}
	return saying("This would close the way to Traefik Manager. %(why)s", p("why", then.Why))
}

func (w *WayFiles) holds(r wayRoute) bool {
	return slices.ContainsFunc(w.routes, func(o wayRoute) bool {
		return o.file == r.file && o.name == r.name && o.proto == r.proto && o.rule == r.rule && o.options == r.options && o.block == r.block && (slices.Equal(o.points, r.points) || o.free && r.free)
	})
}

func (w *WayFiles) leading(at wayPlace) (out []wayRoute) {
	for _, r := range w.routes {
		if _, on := r.on(at.point); on && r.reach.May(at.host) {
			out = append(out, r)
		}
	}
	return out
}

func (w *WayFiles) sameProfile(o *WayFiles, name string) bool {
	a, b := w.profiles[name], o.profiles[name]
	return len(a) == len(b) && len(a) == 1 && dictPrint(a[0]) == dictPrint(b[0])
}

func (g *WayGuard) fix(ctx context.Context, t *i18n.Translations, was, now *WayFiles, then Way, places []wayPlace, after [][2]string) Way {
	kept, names, why, _ := now.keeping(then.Routes, g.profile, func(r wayRoute) bool { return !was.holds(r) })
	if why != nil && then.split {
		then.Why, then.split = why, false
	}
	if why != nil || len(names) == 0 {
		return then
	}
	fixed := kept.judgeAll(places)
	if fixed.State != WayOpen {
		return fixed
	}
	budget := NewBudget()
	env := &EditEnv{Raw: &RawEnv{Ctx: ctx, T: t, Budget: budget}, Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
	files, wanted := &AgentConfigs{SingleKnown: true}, map[string][]string{}
	for _, r := range now.routes {
		if r.file != "" && r.proto == "http" && slices.Contains(names, r.name) {
			wanted[r.file] = append(wanted[r.file], r.name)
		}
	}
	for _, f := range after {
		if wanted[f[0]] != nil {
			loaded, err := ListAgentFile(ctx, budget, f[0], f[1])
			if err != nil {
				loaded = OddAgentFile(f[0], f[1])
			}
			files.Files = append(files.Files, loaded)
		}
	}
	res, err := env.attempt(func(er *editRun) *EditResult {
		s := er.entityFiles(&SaveAgent{Load: func() (*AgentConfigs, bool) { return files, true }})
		for _, f := range s.list {
			for _, name := range wanted[f.path] {
				tls, isMap := asDict(sectionOf(f.data, "http", "routers").M[name]).GetOr("tls", nil).(*Dict)
				if !isMap {
					stop("a route without tls")
				}
				s.changed(f)
				put(tls, "options", g.profile)
			}
		}
		return s.finishWith(false)
	})
	if err != nil || res.Status != 200 || len(res.AgentWrites) != len(wanted) {
		return then
	}
	for _, w := range res.AgentWrites {
		g.Texts[w.Name] = w.Content
	}
	g.added = names
	return fixed
}

func (g *WayGuard) Notes(t *i18n.Translations) (out []string) {
	if g.unread {
		out = append(out, i18n.Render(saying("Traefik did not say which routes it serves, so it is not certain that older devices still reach Traefik Manager. Look at Post-quantum only in TLS Options"), t))
	}
	if len(g.added) == 0 {
		return out
	}
	return append(out, i18n.Render(saying("%(names)s got the TLS profile %(open)s. Without it the way to Traefik Manager would close", p("names", nameList(g.added)), p("open", g.profile)), t))
}

func (e *EditResult) HostTexts(paths []string) (before, after [][2]string) {
	data := map[string][]byte{}
	for _, w := range e.writes {
		data[w.path] = w.data
	}
	return textsWith(paths, data)
}

func textsWith(paths []string, data map[string][]byte) (before, after [][2]string) {
	seen := slices.Clone(paths)
	for path := range data {
		if !slices.Contains(seen, path) {
			seen = append(seen, path)
		}
	}
	for _, path := range seen {
		old, there := readRegularFile(path)
		if there {
			before = append(before, [2]string{path, old})
		}
		if next, writes := data[path]; writes {
			after = append(after, [2]string{path, string(next)})
		} else if there {
			after = append(after, [2]string{path, old})
		}
	}
	return before, after
}

func readRegularFile(path string) (text string, there bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(bail); !ok {
				panic(r)
			}
		}
	}()
	b, ok := readRegular(path)
	return string(b), ok
}

func (e *EditResult) UseTexts(texts map[string]string) {
	useTexts(e.writes, texts)
	for i, w := range e.AgentWrites {
		if text, has := texts[w.Name]; has {
			e.AgentWrites[i].Content = text
		}
	}
}

func useTexts(writes []rawWrite, texts map[string]string) {
	for i, w := range writes {
		if text, has := texts[w.path]; has {
			writes[i].data = []byte(text)
		}
	}
}

func (r *RawSaveResult) HostTexts(paths []string) (before, after [][2]string) {
	data := map[string][]byte{}
	if r.plan != nil {
		for _, w := range r.plan.writes {
			data[w.path] = w.data
		}
	}
	return textsWith(paths, data)
}

func (r *RawSaveResult) UseTexts(texts map[string]string) {
	if r.plan != nil {
		useTexts(r.plan.writes, texts)
	}
}

func HoldsRoute(ctx context.Context, file [2]string, name string) bool {
	return slices.ContainsFunc(NewWay(WayTexts(ctx, [][2]string{file}), WayLive{}, nil).routes, func(r wayRoute) bool { return r.name == name })
}

func (w *WayFiles) strictDefault() bool {
	return slices.ContainsFunc(w.profiles[defaultProfile], func(d *Dict) bool {
		curves := profileTexts(field(d, "curvePreferences"))
		return len(curves) > 0 && !slices.ContainsFunc(curves, tlsnames.Classic)
	})
}

func WayAfterRestore(ctx context.Context, t *i18n.Translations, before, after [][2]string, live WayLive, hosts []string) (out []string) {
	if note := restoredCurves(t, before, after, live.Version); note != "" {
		out = append(out, note)
	}
	g := GuardWay(ctx, t, before, after, live, hosts, false)
	if g != nil {
		out = append(out, g.Notes(t)...)
	}
	if g != nil && g.Refused != nil {
		out = append(out, i18n.Render(saying("After the restore older devices may no longer reach Traefik Manager. Look at Post-quantum only in TLS Options"), t))
	}
	if NewWay(WayTexts(ctx, after), live, nil).strictDefault() && !NewWay(WayTexts(ctx, before), live, nil).strictDefault() {
		out = append(out, i18n.Render(saying("The restored files switch this server to post-quantum only. Older devices are refused now"), t))
	}
	return out
}
