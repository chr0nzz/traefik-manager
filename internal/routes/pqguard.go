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
	var places []wayPlace
	var leads []wayRoute
	for _, h := range hosts {
		for _, point := range was.points {
			if at := (wayPlace{h, point}); was.At(h, point).State == WayOpen {
				places, leads = append(places, at), append(leads, was.leading(at)...)
			}
		}
	}
	if len(places) == 0 {
		return nil
	}
	now := NewWay(WayTexts(ctx, after), live, was)
	out, there := &WayGuard{Texts: map[string]string{}, profile: leads[0].options}, false
	for _, at := range slices.Clone(places) {
		if len(now.leading(at)) > 0 {
			there = true
			continue
		}
		for _, r := range was.leading(at) {
			moved := now.find(r.proto, r.name)
			for _, point := range now.points {
				if moved == nil {
					break
				}
				if _, on := moved.on(point); on {
					there = true
					for _, h := range moved.reach.Hosts {
						places = append(places, wayPlace{h, point})
					}
				}
			}
		}
	}
	if there && slices.ContainsFunc(leads, func(r wayRoute) bool { return r.options == OpenProfile }) && !was.sameProfile(now, OpenProfile) {
		out.Refused = saying("The TLS profile %(name)s keeps the way to Traefik Manager open for every device. It cannot be changed, renamed or removed while it does", p("name", OpenProfile))
		return out
	}
	then := now.judgeAll(places)
	if then.State != WayBlocked || fix && out.fix(ctx, t, was, now, then, places, after) {
		return out
	}
	out.Refused = saying("This would close the way to Traefik Manager. %(why)s", p("why", then.Why))
	if then.split {
		out.Refused = saying("This would close the way to Traefik Manager. Choose no profile or %(open)s", p("open", out.profile))
	}
	return out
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

func (g *WayGuard) fix(ctx context.Context, t *i18n.Translations, was, now *WayFiles, then Way, places []wayPlace, after [][2]string) bool {
	kept, names, why, _ := now.keeping(then.Routes, g.profile, func(r wayRoute) bool {
		return !slices.ContainsFunc(was.routes, func(o wayRoute) bool {
			return o.file == r.file && o.name == r.name && o.proto == r.proto && o.rule == r.rule && o.options == r.options && o.block == r.block && (slices.Equal(o.points, r.points) || o.free && r.free)
		})
	})
	if why != nil || len(names) == 0 || kept.judgeAll(places).State != WayOpen {
		return false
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
		return false
	}
	for _, w := range res.AgentWrites {
		g.Texts[w.Name] = w.Content
	}
	g.added = names
	return true
}

func (g *WayGuard) Notes(t *i18n.Translations) []string {
	if len(g.added) == 0 {
		return nil
	}
	return []string{i18n.Render(saying("%(names)s got the TLS profile %(open)s. Without it the way to Traefik Manager would close", p("names", nameList(g.added)), p("open", g.profile)), t)}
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
	if g := GuardWay(ctx, t, before, after, live, hosts, false); g != nil && g.Refused != nil {
		out = append(out, i18n.Render(saying("The restored files no longer keep the way to Traefik Manager open for every device. Look at Post-quantum only in TLS Options"), t))
	}
	if NewWay(WayTexts(ctx, after), live, nil).strictDefault() && !NewWay(WayTexts(ctx, before), live, nil).strictDefault() {
		out = append(out, i18n.Render(saying("The restored files switch this server to post-quantum only. Older devices are refused now"), t))
	}
	return out
}
