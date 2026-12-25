package routes

import (
	"os"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/settings"
)

type routeUser struct {
	proto, name, shown, file string
	disabled                 bool
}

type useGraph struct {
	up     map[rawDep][]rawDep
	routes map[rawDep][]routeUser
	odd    []routeUser
	blind  bool
	points []EntryPoint
}

func pointNode(name string) rawDep { return rawDep{"entrypoint", "", name} }

func ownRef(v any) (name string, odd bool) {
	switch v.(type) {
	case nil:
		return "", false
	case string, bool, int64, float64:
	default:
		return "", true
	}
	name, provider, found := strings.Cut(settings.PyStrip(settings.PyStr(v)), "@")
	if found && "@"+provider != ownProvider {
		return "", false
	}
	return name, false
}

func refsIn(v any) []any {
	switch x := v.(type) {
	case nil:
		return nil
	case []any:
		return x
	case *Dict:
		return iterate(x)
	}
	return []any{v}
}

func (g *useGraph) link(scope, kind string, ref any, user rawDep) {
	name, odd := ownRef(ref)
	g.blind = g.blind || odd
	if name != "" {
		used := rawDep{scope, kind, name}
		g.up[used] = append(g.up[used], user)
	}
}

func (g *useGraph) uses(scope, kind string, ref any, u routeUser) {
	name, odd := ownRef(ref)
	if odd {
		g.odd = append(g.odd, u)
	}
	if name != "" {
		used := rawDep{scope, kind, name}
		g.routes[used] = append(g.routes[used], u)
	}
}

func loadBalancerOf(def any) *Dict {
	return asDict(asDict(def).GetOr(kindBalancer, nil))
}

func (g *useGraph) config(cfg *Dict, proto string) {
	services := sectionOf(cfg, proto, "services")
	for _, name := range services.keys() {
		at := rawDep{proto, "services", name}
		for _, ref := range compositeRefs(name, services.M[name]) {
			g.link(proto, "services", ref.in.M[ref.key], at)
		}
		g.link(proto, "serversTransports", loadBalancerOf(services.M[name]).GetOr("serversTransport", nil), at)
	}
	if proto != "http" {
		return
	}
	defs := middlewareDefs(cfg, proto)
	for _, name := range defs.keys() {
		at, def := rawDep{proto, mwSection, name}, asDict(defs.M[name])
		for _, ref := range middlewareServiceRefs(def) {
			g.link(proto, "services", ref, at)
		}
		if kind, ok := foldKey(def, "chain"); ok {
			chain := asDict(def.M[kind])
			if key, ok := foldKey(chain, mwSection); ok {
				for _, ref := range refsIn(chain.M[key]) {
					g.link(proto, mwSection, ref, at)
				}
			}
		}
	}
}

func (g *useGraph) entryPoints(points []EntryPoint) {
	g.points = points
	for _, ep := range points {
		for _, ref := range ep.Middlewares {
			g.link("http", mwSection, ref, pointNode(ep.Name))
		}
	}
}

func (g *useGraph) router(router *Dict, u routeUser) {
	for _, ref := range refsIn(router.GetOr(mwSection, nil)) {
		g.uses(u.proto, mwSection, ref, u)
	}
	g.uses(u.proto, "services", router.GetOr("service", u.name), u)
	tls, own := router.Get("tls")
	own = own && tls != nil
	if own {
		if def := asDict(tls); (isDict(tls) || truthy(tls)) && !truthy(def.GetOr("passthrough", nil)) {
			g.profile(def.GetOr("options", nil), u)
		}
	}
	if u.proto != "http" {
		return
	}
	wanted := refsIn(router.GetOr("entryPoints", nil))
	for _, ep := range g.points {
		if len(wanted) > 0 && !slices.Contains(wanted, any(ep.Name)) {
			continue
		}
		at := pointNode(ep.Name)
		g.routes[at] = append(g.routes[at], u)
		if ep.TLS && !own {
			g.profile(ep.Options, u)
		}
	}
}

func (g *useGraph) profile(options any, u routeUser) {
	if options == nil || options == "" {
		options = defaultProfile
	}
	g.uses("tls", "options", options, u)
}

func (g *useGraph) snapshot(snap *Dict, u routeUser) {
	router := asDict(snap.GetOr("router", nil))
	if router.Len() == 0 {
		return
	}
	g.router(router, u)
	service := snap.GetOr("service", nil)
	for _, ref := range compositeRefs(u.name, service) {
		g.uses(u.proto, "services", ref.in.M[ref.key], u)
	}
	g.uses(u.proto, "serversTransports", loadBalancerOf(service).GetOr("serversTransport", nil), u)
}

func (g *useGraph) usersOf(dep rawDep, spend func(int)) []routeUser {
	seen, out := map[rawDep]bool{dep: true}, slices.Clone(g.odd)
	for todo := []rawDep{dep}; len(todo) > 0; {
		at := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		spend(1 + len(g.routes[at]) + len(g.up[at]))
		out = append(out, g.routes[at]...)
		for _, next := range g.up[at] {
			if !seen[next] {
				seen[next] = true
				todo = append(todo, next)
			}
		}
	}
	return out
}

func (g *useGraph) wrapping(dep rawDep) []string {
	names := []string{dep.name}
	seen := map[rawDep]bool{dep: true}
	for todo := []rawDep{dep}; len(todo) > 0; todo = todo[1:] {
		for _, next := range g.up[todo[0]] {
			if next.kind == mwSection && !seen[next] {
				seen[next] = true
				names, todo = append(names, next.name), append(todo, next)
			}
		}
	}
	return names
}

func (r *rawRun) useGraph() *useGraph {
	if r.graph != nil {
		return r.graph
	}
	g := &useGraph{up: map[rawDep][]rawDep{}, routes: map[rawDep][]routeUser{}}
	if r.env.EntryPoints != nil {
		points, known := r.env.EntryPoints()
		g.entryPoints(points)
		g.blind = g.blind || !known
	}
	for _, path := range r.env.Paths {
		f, broken := r.loadUnlessBroken(path)
		if broken || f.raises || f.refused != nil {
			g.blind = g.blind || unseen(path)
			continue
		}
		show := fileRestorer(f.tmpl)
		if r.text {
			show = r.hider.Show
		}
		for _, proto := range rawProtos {
			routers := rawSection(f.data, proto, "routers")
			r.spend(routers.Len() + rawSection(f.data, proto, "services").Len() + rawSection(f.data, proto, mwSection).Len())
			g.config(f.data, proto)
			for _, name := range routers.keys() {
				if router, ok := routers.M[name].(*Dict); ok {
					g.router(router, routeUser{proto: proto, name: name, shown: show(name), file: path})
				}
			}
		}
	}
	disabled := plainDict(r.env.Disabled)
	r.spend(disabled.Len())
	for _, key := range disabled.keys() {
		agent, id := snapshotScope(key)
		if agent != "" {
			continue
		}
		snap := asDict(disabled.M[key])
		proto, _ := ownRef(snap.GetOr("protocol", "http"))
		name := disabledRouterName(id)
		g.snapshot(snap, routeUser{proto: proto, name: name, shown: name, disabled: true})
	}
	r.graph = g
	return g
}

func (r *rawRun) loadUnlessBroken(path string) (f *rawFile, broken bool) {
	defer catchBroken(func(string) { broken = true })
	return r.load(path), false
}

func unseen(path string) bool {
	st, err := os.Stat(path)
	switch {
	case os.IsNotExist(err):
		return false
	case err != nil || !st.IsDir() && !st.Mode().IsRegular() || st.Size() > MaxFileBytes && !st.IsDir():
		return true
	case st.IsDir():
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return true
	}
	defer f.Close()
	_, err = f.Read(make([]byte, 1))
	return err != nil && st.Size() > 0
}

func (r *rawRun) routeUsers(dep rawDep) []routeUser {
	out, ok := r.using[dep]
	if !ok {
		out = r.useGraph().usersOf(dep, r.spend)
		r.using[dep] = out
	}
	return out
}

func shownUsers(users []routeUser) []string {
	names := make([]string, len(users))
	for i, u := range users {
		names[i] = u.shown
	}
	return sortedSet(names)
}

type depUsers struct {
	names  []string
	others bool
}

func (r *rawRun) usersOf(dep rawDep, own routeUser) (out depUsers) {
	ref, why := caught(func() {
		users := r.routeUsers(dep)
		out.names = shownUsers(users)
		out.others = r.graph.blind || slices.ContainsFunc(users, func(u routeUser) bool {
			return u.disabled || u.name != own.name || u.proto != own.proto || !samePath(u.file, own.file)
		})
	})
	if why != "" && !r.text {
		stop(why)
	}
	if ref != nil || why != "" {
		out.others = true
		return out
	}
	if !out.others && dep.kind == mwSection && r.env.Live != nil {
		live := r.env.Live(dep.scope, r.graph.wrapping(dep))
		out.names, out.others = sortedSet(append(out.names, live...)), len(live) > 0
	}
	return out
}
