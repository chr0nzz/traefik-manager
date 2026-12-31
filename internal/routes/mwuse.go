package routes

import (
	"slices"
	"sort"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const ownProvider = "@file"

var guardTypes = []string{"basicAuth", "digestAuth", "forwardAuth", "ipAllowList", "ipWhiteList"}

type MiddlewareUsers struct {
	Routes   []string
	Disabled []string
	Chains   []string
	Opens    []string
	Unsure   []string
	Points   []string
	Through  []string

	Elsewhere bool
}

func (u *MiddlewareUsers) Any() bool { return len(u.Routes)+len(u.Chains)+len(u.Points) > 0 }

type mwRef struct {
	owner string
	path  []string
	key   string
	list  []any
	chain bool
}

func qualified(ref string) string {
	if strings.Contains(ref, "@") {
		return ref
	}
	return ref + ownProvider
}

func refText(ref any) string {
	switch ref.(type) {
	case string, bool, int64, float64, nil:
		return settings.PyStr(ref)
	}
	stop("middleware reference that is not text")
	return ""
}

func refersTo(ref any, name string) bool { return qualified(refText(ref)) == name+ownProvider }

func refList(v any) []any {
	if !truthy(v) {
		return nil
	}
	list, ok := v.([]any)
	if !ok {
		stop("middlewares that are not a list")
	}
	return list
}

func foldKey(d *Dict, name string) (string, bool) {
	if d.Has(name) {
		return name, true
	}
	for _, k := range d.keys() {
		if strings.EqualFold(k, name) {
			return k, true
		}
	}
	return "", false
}

func routerRefs(cfg *Dict, proto string) []mwRef {
	var out []mwRef
	routers := asDict(asDict(cfg.GetOr(proto, nil)).GetOr("routers", nil))
	for _, name := range routers.keys() {
		r := asDict(routers.M[name])
		if list := refList(r.GetOr("middlewares", nil)); list != nil {
			out = append(out, mwRef{owner: name, path: []string{proto, "routers", name}, key: "middlewares", list: list})
		}
	}
	return out
}

func middlewareDefs(cfg *Dict, proto string) *Dict {
	return asDict(asDict(cfg.GetOr(proto, nil)).GetOr("middlewares", nil))
}

func chainRefs(cfg *Dict, proto string) []mwRef {
	if proto != "http" {
		return nil
	}
	var out []mwRef
	defs := middlewareDefs(cfg, proto)
	for _, name := range defs.keys() {
		def := asDict(defs.M[name])
		kind, ok := foldKey(def, "chain")
		if !ok {
			continue
		}
		chain := asDict(def.M[kind])
		key, ok := foldKey(chain, "middlewares")
		if !ok {
			continue
		}
		if list := refList(chain.M[key]); list != nil {
			out = append(out, mwRef{owner: name, path: []string{proto, "middlewares", name, kind}, key: key, list: list, chain: true})
		}
	}
	return out
}

func snapshotScope(key string) (agent, id string) {
	owner, rest, ok := strings.Cut(key, "::")
	if !ok || !strings.HasPrefix(owner, "agent_") || strings.HasSuffix(owner, ".yml") || strings.HasSuffix(owner, ".yaml") {
		return "", key
	}
	return strings.TrimPrefix(owner, "agent_"), rest
}

func disabledRefs(disabled *Dict, agentID, proto string) []mwRef {
	var out []mwRef
	for _, key := range disabled.keys() {
		if agent, _ := snapshotScope(key); agent != agentID {
			continue
		}
		snap := asDict(disabled.M[key])
		if refText(snap.GetOr("protocol", "http")) != proto {
			continue
		}
		if list := refList(asDict(snap.GetOr("router", nil)).GetOr("middlewares", nil)); list != nil {
			out = append(out, mwRef{owner: key, path: []string{key, "router"}, key: "middlewares", list: list})
		}
	}
	return out
}

func retarget(list []any, name, next string) ([]any, bool) {
	out, hit := make([]any, 0, len(list)), false
	for _, ref := range list {
		if !refersTo(ref, name) {
			out = append(out, ref)
			continue
		}
		hit = true
		if next != "" {
			out = append(out, next)
		}
	}
	return out, hit
}

type mwGraph struct {
	guards  map[string]bool
	plugins map[string]bool
	defined map[string]bool
	within  map[string][]string
	members map[string][]string
}

func newGraph(configs []*Dict, proto string) *mwGraph {
	g := &mwGraph{guards: map[string]bool{}, plugins: map[string]bool{}, defined: map[string]bool{}, within: map[string][]string{}, members: map[string][]string{}}
	for _, cfg := range configs {
		defs := middlewareDefs(cfg, proto)
		for _, name := range defs.keys() {
			def := asDict(defs.M[name])
			g.defined[name+ownProvider] = true
			for _, kind := range guardTypes {
				if _, ok := foldKey(def, kind); ok {
					g.guards[name+ownProvider] = true
				}
			}
			if _, ok := foldKey(def, "plugin"); ok {
				g.plugins[name+ownProvider] = true
			}
		}
		for _, c := range chainRefs(cfg, proto) {
			chain := c.owner + ownProvider
			for _, ref := range c.list {
				member := qualified(refText(ref))
				g.within[member] = append(g.within[member], chain)
				g.members[chain] = append(g.members[chain], member)
			}
		}
	}
	return g
}

func reach(edges map[string][]string, from string) map[string]bool {
	seen := map[string]bool{from: true}
	for todo := []string{from}; len(todo) > 0; {
		at := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for _, next := range edges[at] {
			if !seen[next] {
				seen[next] = true
				todo = append(todo, next)
			}
		}
	}
	return seen
}

func (g *mwGraph) without(name string, kind map[string]bool) map[string]bool {
	for m := range reach(g.members, name) {
		if kind[m] {
			return reach(g.within, name)
		}
	}
	return nil
}

func (g *mwGraph) elsewhere(name string) map[string]bool {
	for m := range reach(g.members, name) {
		if !g.defined[m] {
			return reach(g.within, name)
		}
	}
	return nil
}

func usersOf(configs []*Dict, disabled *Dict, agentID, proto, name string) *MiddlewareUsers {
	return labeledUsers(configs, func(_ int, name string) string { return name }, disabled, agentID, proto, name)
}

func (s *entityFiles) middlewareUsers(proto, name string) *MiddlewareUsers {
	u := labeledUsers(s.configs(), func(i int, name string) string { return s.label(s.list[i], name) }, s.er.disabled, s.agentID, proto, name)
	u.Points = s.middlewarePoints(proto, name)
	return u
}

func labeledUsers(configs []*Dict, shown func(i int, name string) string, disabled *Dict, agentID, proto, name string) *MiddlewareUsers {
	u := &MiddlewareUsers{}
	g := newGraph(configs, proto)
	opens, unsure := g.without(name+ownProvider, g.guards), g.without(name+ownProvider, g.plugins)
	if opens == nil && unsure == nil {
		unsure = g.elsewhere(name + ownProvider)
		u.Elsewhere = unsure != nil
	}
	within := reach(g.within, name+ownProvider)
	router := func(ref mwRef, label string) (uses bool) {
		through := false
		for _, m := range ref.list {
			uses = uses || refersTo(m, name)
			through = through || within[qualified(refText(m))]
			if opens[qualified(refText(m))] {
				u.Opens = append(u.Opens, label)
			} else if unsure[qualified(refText(m))] {
				u.Unsure = append(u.Unsure, label)
			}
		}
		if uses {
			u.Routes = append(u.Routes, label)
		} else if through {
			u.Through = append(u.Through, label)
		}
		return uses
	}
	for i, cfg := range configs {
		for _, ref := range routerRefs(cfg, proto) {
			router(ref, shown(i, ref.owner))
		}
		for _, ref := range chainRefs(cfg, proto) {
			if slices.ContainsFunc(ref.list, func(m any) bool { return refersTo(m, name) }) {
				u.Chains = append(u.Chains, shown(i, ref.owner))
			}
		}
	}
	for _, ref := range disabledRefs(disabled, agentID, proto) {
		_, id := snapshotScope(ref.owner)
		if router(ref, disabledRouterName(id)) {
			u.Disabled = append(u.Disabled, ref.owner)
		}
	}
	for _, l := range []*[]string{&u.Routes, &u.Disabled, &u.Chains, &u.Opens, &u.Unsure, &u.Through} {
		sort.Strings(*l)
		*l = slices.Compact(*l)
	}
	return u
}

func definedIn(configs []*Dict, name string) []string {
	var out []string
	for _, proto := range []string{"http", "tcp"} {
		if slices.ContainsFunc(configs, func(cfg *Dict) bool { return middlewareDefs(cfg, proto).Has(name) }) {
			out = append(out, proto)
		}
	}
	return out
}

func LiveMiddlewareUsers(items any, name string) []string {
	out := []string{}
	list, _ := items.([]any)
	for _, v := range list {
		mw, _ := v.(yamlrt.Map)
		if at, _ := mw.Get("name"); at != name+ownProvider {
			continue
		}
		used, _ := mw.Get("usedBy")
		routers, _ := used.([]any)
		for _, r := range routers {
			if text := settings.PyStr(r); strings.Contains(text, "@") && !strings.HasSuffix(text, ownProvider) {
				out = append(out, text)
			}
		}
	}
	sort.Strings(out)
	return slices.Compact(out)
}
