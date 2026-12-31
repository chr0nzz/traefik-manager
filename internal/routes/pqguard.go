package routes

import (
	"context"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/readiness"
	"github.com/chr0nzz/traefik-manager/internal/tlsnames"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type WayGuard struct {
	Added   []string
	Host    string
	Refused *i18n.Spec
	Warn    []*i18n.Spec
	Texts   map[string]string
}

type wayRoute struct {
	file, name, proto, options, rule string
	points                           []string
	tls, block, through              bool
	reach                            readiness.Reach
}

type wayText struct {
	file string
	data *Dict
}

func wayTexts(ctx context.Context, budget *Budget, files [][2]string) (out []wayText) {
	for _, f := range files {
		p, err := ParseTextContext(ctx, budget, f[0], f[1])
		if err != nil || p.Unusable() {
			continue
		}
		out = append(out, wayText{f[0], p.Display})
	}
	return out
}

func wayRoutes(texts []wayText, points func() ([]EntryPoint, bool)) (out []wayRoute) {
	for _, t := range texts {
		for _, proto := range []string{"http", "tcp"} {
			routers := sectionOf(t.data, proto, "routers")
			for _, name := range routers.keys() {
				d := asDict(routers.M[name])
				r := wayRoute{file: t.file, name: name, proto: proto, rule: shownText(d.GetOr("rule", nil)), points: profileTexts(d.GetOr("entryPoints", nil))}
				v, sent := d.Get("tls")
				tls, isMap := v.(*Dict)
				switch {
				case isMap:
					r.tls, r.block, r.options, r.through = true, true, shownText(tls.GetOr("options", nil)), truthy(tls.GetOr("passthrough", nil))
				case sent && truthy(v):
					r.tls = true
				case points != nil && proto == "http":
					eps, _ := points()
					r.tls = slices.ContainsFunc(eps, func(ep EntryPoint) bool { return ep.TLS && (len(r.points) == 0 || slices.Contains(r.points, ep.Name)) })
				}
				r.reach = readiness.ReachOf(r.rule)
				out = append(out, r)
			}
		}
	}
	return out
}

func (r wayRoute) open() bool {
	return svcRef{in: &Dict{Keys: []string{"options"}, M: map[string]any{"options": r.options}}, key: "options"}.names(OpenProfile)
}

func (r wayRoute) meets(o wayRoute) bool {
	return len(r.points) == 0 || len(o.points) == 0 || slices.ContainsFunc(r.points, func(p string) bool { return slices.Contains(o.points, p) })
}

func openProfile(texts []wayText) (found, closed bool) {
	for _, t := range texts {
		if v, has := sectionOf(t.data, "tls", "options").M[OpenProfile]; has {
			curves := profileTexts(field(asDict(v), "curvePreferences"))
			found, closed = true, closed || len(curves) > 0 && !slices.ContainsFunc(curves, tlsnames.Classic)
		}
	}
	return found, closed
}

func saying(id string, params ...i18n.Param) *i18n.Spec { return &i18n.Spec{ID: id, Params: params} }

func GuardWay(ctx context.Context, t *i18n.Translations, before, after [][2]string, points func() ([]EntryPoint, bool), fix bool) *WayGuard {
	if !slices.ContainsFunc(before, func(f [2]string) bool { return strings.Contains(f[1], OpenProfile) }) {
		return nil
	}
	budget := NewBudget()
	oldTexts, newTexts := wayTexts(ctx, budget, before), wayTexts(ctx, budget, after)
	was, now := wayRoutes(oldTexts, points), wayRoutes(newTexts, points)
	var ways []wayRoute
	for _, r := range append(slices.Clone(was), now...) {
		if r.proto == "http" && r.open() {
			ways = append(ways, r)
		}
	}
	if !slices.ContainsFunc(was, func(r wayRoute) bool { return r.proto == "http" && r.open() }) {
		return nil
	}
	out := &WayGuard{Texts: map[string]string{}}
	had, _ := openProfile(oldTexts)
	used := slices.ContainsFunc(now, func(r wayRoute) bool {
		return r.proto == "http" && (r.open() || slices.ContainsFunc(was, func(o wayRoute) bool { return o.open() && o.name == r.name && o.proto == r.proto }))
	})
	if has, closed := openProfile(newTexts); used && had && (!has || closed) {
		out.Refused = saying("The TLS profile %(name)s keeps the way to Traefik Manager open for every device. It cannot be renamed, removed or limited to post-quantum encryption while it does", p("name", OpenProfile))
		return out
	}
	add := map[string][]string{}
	for _, r := range now {
		if !r.tls || r.open() || slices.ContainsFunc(was, func(o wayRoute) bool {
			return o.file == r.file && o.name == r.name && o.proto == r.proto && o.rule == r.rule && o.options == r.options && o.tls == r.tls && slices.Equal(o.points, r.points)
		}) {
			continue
		}
		host := ""
		for _, w := range ways {
			if !r.meets(w) {
				continue
			}
			for _, h := range w.reach.Hosts {
				if host == "" && r.reach.May(h) {
					host = h
				}
			}
		}
		if host == "" {
			continue
		}
		name, at := p("name", r.name), p("host", host)
		switch {
		case r.proto == "tcp" || !r.reach.Fixed:
			if !r.through || r.reach.Fixed {
				out.Warn = append(out.Warn, saying("%(name)s can also answer for %(host)s, the address of Traefik Manager. That can close the way to Traefik Manager", name, at))
			}
		case !isDefaultProfile(anyText(r.options)):
			out.Refused = saying("%(name)s uses the TLS profile %(profile)s on %(host)s, the address of Traefik Manager. Traefik would then use the profile default for both, and the way to Traefik Manager would close. Use no profile or %(open)s", name, p("profile", r.options), at, p("open", OpenProfile))
			return out
		case !r.block:
			out.Refused = saying("%(name)s is on %(host)s, the address of Traefik Manager, and gets its TLS settings from the entry point. Add tls with the certificate resolver to the route, so that it can use the profile %(open)s", name, at, p("open", OpenProfile))
			return out
		case !fix:
			out.Warn = append(out.Warn, saying("%(name)s is on %(host)s, the address of Traefik Manager, but does not use the profile %(open)s. The way to Traefik Manager may be closed", name, at, p("open", OpenProfile)))
		default:
			add[r.file] = append(add[r.file], r.name)
			out.Added, out.Host = append(out.Added, r.name), host
		}
	}
	if len(add) == 0 {
		return out
	}
	env := &EditEnv{Raw: &RawEnv{Ctx: ctx, T: t, Budget: NewBudget()}, Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
	files := &AgentConfigs{SingleKnown: true}
	for _, f := range after {
		if _, wanted := add[f[0]]; wanted {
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
			for _, name := range add[f.path] {
				tls, isMap := asDict(sectionOf(f.data, "http", "routers").M[name]).GetOr("tls", nil).(*Dict)
				if !isMap {
					stop("a route without tls")
				}
				s.changed(f)
				put(tls, "options", OpenProfile)
			}
		}
		return s.finishWith(false)
	})
	if err == nil && res.Status == 200 && len(res.AgentWrites) == len(add) {
		for _, w := range res.AgentWrites {
			out.Texts[w.Name] = w.Content
		}
		return out
	}
	out.Refused = saying("%(name)s is on %(host)s, the address of Traefik Manager, and Traefik Manager cannot add the profile %(open)s to it. Add it by hand", p("name", out.Added[0]), p("host", out.Host), p("open", OpenProfile))
	return out
}

func anyText(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (g *WayGuard) Notes(t *i18n.Translations) (out []string) {
	if len(g.Added) > 0 {
		out = append(out, i18n.Render(saying("%(names)s got the TLS profile %(open)s, because %(host)s is the address of Traefik Manager. Without it the way to Traefik Manager would close", p("names", nameList(g.Added)), p("open", OpenProfile), p("host", g.Host)), t))
	}
	for _, w := range g.Warn {
		out = append(out, i18n.Render(w, t))
	}
	return out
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

func strictDefault(texts []wayText) bool {
	return slices.ContainsFunc(texts, func(t wayText) bool {
		curves := profileTexts(field(asDict(sectionOf(t.data, "tls", "options").M[defaultProfile]), "curvePreferences"))
		return len(curves) > 0 && !slices.ContainsFunc(curves, tlsnames.Classic)
	})
}

func WayAfterRestore(ctx context.Context, t *i18n.Translations, before, after [][2]string) (out []string) {
	if g := GuardWay(ctx, t, before, after, nil, false); g != nil {
		if g.Refused != nil {
			g.Warn = append(g.Warn, saying("The restored files no longer keep the way to Traefik Manager open for every device. Look at Post-quantum only in TLS Options"))
		}
		out = g.Notes(t)
	}
	budget := NewBudget()
	if strictDefault(wayTexts(ctx, budget, after)) && !strictDefault(wayTexts(ctx, budget, before)) {
		out = append(out, i18n.Render(saying("The restored files switch this server to post-quantum only. Older devices are refused now"), t))
	}
	return out
}
