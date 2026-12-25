package routes

import (
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const childMark = "-backend-"

var childKinds = []string{"weighted", "mirroring", "failover", "highestRandomWeight"}

type svcRef struct {
	kind  string
	owner string
	in    *Dict
	key   string
}

func compositeRefs(owner string, def any) []svcRef {
	d, ok := def.(*Dict)
	if !ok {
		return nil
	}
	var out []svcRef
	for _, kind := range childKinds {
		block := asDict(d.GetOr(kind, nil))
		for _, key := range []string{"service", "fallback"} {
			if truthy(block.GetOr(key, nil)) {
				out = append(out, svcRef{"parent", owner, block, key})
			}
		}
		for _, key := range []string{"services", "mirrors"} {
			list, _ := block.GetOr(key, nil).([]any)
			for _, item := range list {
				if child := asDict(item); truthy(child.GetOr("name", nil)) {
					out = append(out, svcRef{"parent", owner, child, "name"})
				}
			}
		}
	}
	return out
}

func serviceRefs(cfg *Dict) []svcRef {
	var out []svcRef
	routers := sectionOf(cfg, "http", "routers")
	for _, name := range routers.keys() {
		if r := asDict(routers.M[name]); truthy(r.GetOr("service", nil)) {
			out = append(out, svcRef{"route", name, r, "service"})
		}
	}
	services := sectionOf(cfg, "http", "services")
	for _, name := range services.keys() {
		out = append(out, compositeRefs(name, services.M[name])...)
	}
	mws := middlewareDefs(cfg, "http")
	for _, name := range mws.keys() {
		def := asDict(mws.M[name])
		tap := asDict(def.GetOr("tap", nil))
		for _, block := range []*Dict{asDict(def.GetOr("errors", nil)), asDict(tap.GetOr("request", nil)), asDict(tap.GetOr("response", nil))} {
			if s, ok := block.GetOr("service", nil).(string); ok && settings.PyStrip(s) != "" {
				out = append(out, svcRef{"middleware", name, block, "service"})
			}
		}
	}
	return out
}

func snapshotRefs(disabled *Dict, agentID string) []svcRef {
	var out []svcRef
	for _, key := range disabled.keys() {
		if agent, _ := snapshotScope(key); agent != agentID {
			continue
		}
		snap := asDict(disabled.M[key])
		if refText(snap.GetOr("protocol", "http")) != "http" {
			continue
		}
		if r := asDict(snap.GetOr("router", nil)); truthy(r.GetOr("service", nil)) {
			out = append(out, svcRef{"route", key, r, "service"})
		}
		for _, ref := range compositeRefs(key, snap.GetOr("service", nil)) {
			ref.kind = "route"
			out = append(out, ref)
		}
	}
	return out
}

func (r svcRef) names(service string) bool {
	return qualified(settings.PyStrip(refText(r.in.M[r.key]))) == service+ownProvider
}

type serviceUsers struct{ routes, parents, middlewares []string }

func (u *serviceUsers) any() bool { return len(u.routes)+len(u.parents)+len(u.middlewares) > 0 }

func (u *serviceUsers) all() []string {
	return sortedSet(append(append(append([]string{}, u.routes...), u.parents...), u.middlewares...))
}

func sortedSet(l []string) []string {
	out := append([]string{}, l...)
	slices.Sort(out)
	return slices.Compact(out)
}

type serviceIndex map[string]*serviceUsers

func (s *entityFiles) serviceIndex() serviceIndex {
	out := serviceIndex{}
	add := func(ref svcRef, owner string) {
		name, ok := strings.CutSuffix(qualified(settings.PyStrip(refText(ref.in.M[ref.key]))), ownProvider)
		if !ok || ref.kind == "parent" && owner == name {
			return
		}
		u := out[name]
		if u == nil {
			u = &serviceUsers{}
			out[name] = u
		}
		switch ref.kind {
		case "route":
			u.routes = append(u.routes, owner)
		case "parent":
			u.parents = append(u.parents, owner)
		default:
			u.middlewares = append(u.middlewares, owner)
		}
	}
	for _, f := range s.list {
		for _, ref := range serviceRefs(f.data) {
			add(ref, s.label(f, ref.owner))
		}
	}
	for _, ref := range snapshotRefs(s.er.disabled, s.agentID) {
		_, id := snapshotScope(ref.owner)
		add(ref, disabledRouterName(id))
	}
	return out
}

func (ix serviceIndex) of(name string) *serviceUsers {
	u := ix[name]
	if u == nil {
		return &serviceUsers{}
	}
	return &serviceUsers{sortedSet(u.routes), sortedSet(u.parents), sortedSet(u.middlewares)}
}

func (ix serviceIndex) besides(name, parent string) []string {
	u := ix.of(name)
	u.parents = slices.DeleteFunc(u.parents, func(p string) bool { return p == parent })
	return u.all()
}

func (s *entityFiles) repointService(old, next string) yamlrt.Map {
	for _, f := range s.list {
		for _, ref := range serviceRefs(f.data) {
			if ref.names(old) {
				s.changed(f)
				put(ref.in, ref.key, next)
			}
		}
	}
	var after yamlrt.Map
	for _, ref := range snapshotRefs(s.er.disabled, s.agentID) {
		if !ref.names(old) {
			continue
		}
		if after == nil {
			after = copyMap(s.er.env.Disabled)
		}
		ref.in.Set(ref.key, next)
		after = setItem(after, ref.owner, toYAMLValue(s.er.disabled.M[ref.owner]))
	}
	return after
}

func ownedChildren(ledger *Dict, agentID, parent string) []string {
	var out []string
	prefix := svcLedgerKey("", agentID)
	for _, key := range ledger.keys() {
		name, ok := strings.CutPrefix(key, prefix)
		row, isRow := ledger.M[key].(*Dict)
		if !ok || !isRow || !equalsText(row.GetOr("kind", nil), "composite-service") || row.GetOr("child", nil) != true || !equalsText(row.GetOr("parent", nil), parent) {
			continue
		}
		out = append(out, name)
	}
	return out
}
