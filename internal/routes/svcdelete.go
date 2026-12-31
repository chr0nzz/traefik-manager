package routes

import (
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type ServiceInput struct {
	Name         string
	Force        bool
	Adopt        bool
	Agent        *SaveAgent
	UnknownAgent bool
}

func (in ServiceInput) own() (string, bool) {
	bare, provider, found := strings.Cut(in.Name, "@")
	return bare, !found || provider == "file"
}

func ServiceDelete(env *EditEnv, in ServiceInput) (*EditResult, error) {
	return env.attempt(func(er *editRun) *EditResult { return er.serviceDelete(in) }, in.Name)
}

func (er *editRun) serviceDelete(in ServiceInput) *EditResult {
	if in.UnknownAgent {
		return er.wrong(404, er.msg(agentGone))
	}
	name, ours := in.own()
	if !ours {
		return er.wrong(404, er.msg(svcGone))
	}
	s := er.entityFiles(in.Agent)
	if msg := s.anyUnreadable(); msg != "" {
		return er.unparsed(msg)
	}
	index := s.serviceIndex()
	users := index.of(name)
	if len(users.middlewares) > 0 {
		return er.usedByMiddlewares(name, users.middlewares)
	}
	if (len(users.routes) > 0 || len(users.parents) > 0) && !in.Force {
		return er.serviceInUse(name, users)
	}
	homes := s.holding(name, "http", "services")
	if len(homes) == 0 {
		return er.wrong(404, er.msg(svcGone))
	}
	def, _ := sectionOf(homes[0].data, "http", "services").M[name].(*Dict)
	if !s.owns(homes[0], name, def) && !def.Has(kindBalancer) {
		return er.wrong(403, er.msg(svcForeign))
	}
	if !in.Force {
		if msg := s.blockedChildren(index, name, ownedChildren(er.ledger, s.agentID, name), NewDict()); msg != "" {
			return er.wrong(409, msg)
		}
	}
	er.rest = func(found func(*Dict) bool) bool {
		return slices.ContainsFunc(s.list, func(f *rawFile) bool { return found(f.data) })
	}
	d := &serviceRemoval{s: s, ledger: &ledgerMap{m: copyMap(er.env.Ledger)}, victims: []string{name}}
	for i := 0; i < len(d.victims); i++ {
		d.detach(d.victims[i])
	}
	after := s.serviceIndex()
	for _, victim := range d.victims[1:] {
		if by := after.of(victim).middlewares; len(by) > 0 {
			return er.usedByMiddlewares(victim, by)
		}
	}
	for _, victim := range d.victims {
		d.remove(victim, after)
	}
	res := s.finishInOrder()
	res.LedgerAfter, res.SaveLedger = d.ledger.m, true
	res.Deleted = name
	res.Body = map[string]any{"ok": true, "deleted": map[string]any{"routers": anyList(sortedSet(d.routers)), "services": anyList(sortedSet(d.services))}}
	return res
}

func (er *editRun) usedByMiddlewares(name string, middlewares []string) *EditResult {
	res := er.wrong(409, er.msg(mwInUse, p("child", name), p("users", nameList(middlewares))))
	res.Body["middlewares"] = anyList(middlewares)
	return res
}

func (er *editRun) serviceInUse(name string, u *serviceUsers) *EditResult {
	child, users, parents := p("child", name), p("users", nameList(u.routes)), p("parents", nameList(u.parents))
	var msg string
	switch {
	case len(u.parents) == 0:
		msg = er.msg(mwInUse, child, users)
	case len(u.routes) == 0:
		msg = er.msg("%(child)s is still a backend of %(parents)s", child, parents)
	default:
		msg = er.msg("%(child)s is still used by %(users)s and is still a backend of %(parents)s", child, users, parents)
	}
	res := er.wrong(409, msg)
	res.Body["inUseBy"], res.Body["parents"] = anyList(u.routes), anyList(u.parents)
	return res
}

type serviceRemoval struct {
	s                          *entityFiles
	ledger                     *ledgerMap
	victims, routers, services []string
}

func (d *serviceRemoval) detach(victim string) {
	for _, f := range d.s.list {
		var gone, parents []string
		for _, ref := range serviceRefs(f.data) {
			switch {
			case !ref.names(victim):
			case ref.kind == "route":
				gone = append(gone, ref.owner)
			case ref.kind == "parent" && !slices.Contains(d.victims, ref.owner) && !slices.Contains(parents, ref.owner):
				parents = append(parents, ref.owner)
			}
		}
		if len(gone)+len(parents) == 0 {
			continue
		}
		d.s.changed(f)
		for _, name := range gone {
			d.dropRouter(f, name, victim)
		}
		services := sectionOf(f.data, "http", "services")
		for _, parent := range parents {
			if stripChild(services.M[parent].(*Dict), victim) {
				d.victims = append(d.victims, parent)
			}
		}
	}
}

func alone(func(*Dict) bool) bool { return false }

func (d *serviceRemoval) dropRouter(f *rawFile, name, victim string) {
	er, agentID := d.s.er, d.s.agentID
	routers := sectionOf(f.data, "http", "routers")
	raw := settings.PyStrip(refText(asDict(routers.M[name]).GetOr("service", "")))
	del(routers, name)
	d.routers = append(d.routers, d.s.label(f, name))
	services := sectionOf(f.data, "http", "services")
	if raw != victim || !services.Has(victim) || er.shared(f.data, victim, name, alone) {
		return
	}
	link := transportLink(services.M[victim])
	del(services, victim)
	er.dropOwnedTransport(trackEdit{f.data}, victim, d.ledger, agentID, "")
	if link != "" && link != victim+"-transport" {
		er.dropOwnedTransport(trackEdit{f.data}, victim, d.ledger, agentID, link)
	}
}

func stripChild(def *Dict, child string) (emptied bool) {
	for _, kind := range childKinds {
		block, ok := def.GetOr(kind, nil).(*Dict)
		if !ok {
			continue
		}
		for _, key := range []string{"services", "mirrors"} {
			list, ok := block.GetOr(key, nil).([]any)
			if !ok {
				continue
			}
			var gone []int
			for i, item := range list {
				if c := asDict(item); truthy(c.GetOr("name", nil)) && (svcRef{in: c, key: "name"}).names(child) {
					gone = append(gone, i)
				}
			}
			if len(gone) > 0 {
				cutItems(block, key, list, gone)
			}
		}
		for _, key := range []string{"service", "fallback"} {
			if truthy(block.GetOr(key, nil)) && (svcRef{in: block, key: key}).names(child) {
				del(block, key)
			}
		}
	}
	return len(childNames(def)) == 0
}

func cutItems(block *Dict, key string, list []any, gone []int) {
	kept := make([]any, 0, len(list))
	for i, item := range list {
		if !slices.Contains(gone, i) {
			kept = append(kept, item)
		}
	}
	put(block, key, kept)
}

func (d *serviceRemoval) remove(victim string, users serviceIndex) {
	er, agentID := d.s.er, d.s.agentID
	for _, f := range d.s.holding(victim, "http", "services") {
		d.s.changed(f)
		del(sectionOf(f.data, "http", "services"), victim)
		d.services = append(d.services, victim)
	}
	for _, child := range ownedChildren(er.ledger, agentID, victim) {
		if len(users.besides(child, victim)) > 0 {
			continue
		}
		for _, f := range d.s.holding(child, "http", "services") {
			d.s.changed(f)
			del(sectionOf(f.data, "http", "services"), child)
		}
		d.ledger.pop(svcLedgerKey(child, agentID))
	}
	d.ledger.pop(svcLedgerKey(victim, agentID))
}

func ServiceOwnership(env *EditEnv, in ServiceInput) (*EditResult, error) {
	return env.attempt(func(er *editRun) *EditResult { return er.serviceOwnership(in) }, in.Name)
}

func (er *editRun) serviceOwnership(in ServiceInput) *EditResult {
	if in.UnknownAgent {
		return er.wrong(404, er.msg(agentGone))
	}
	name, ours := in.own()
	if !ours {
		return er.wrong(404, er.msg(svcGone))
	}
	s := er.entityFiles(in.Agent)
	var def *Dict
	file := ""
	var children []string
	for _, f := range s.list {
		if msg := s.unreadable(f, false); msg != "" {
			return er.unparsed(msg)
		}
		if found, ok := sectionOf(f.data, "http", "services").GetOr(name, nil).(*Dict); ok {
			def, file, children = found, pyBasename(f.path), s.shown(f, childNames(found))
			break
		}
	}
	if def == nil {
		return er.wrong(404, er.msg(svcGone))
	}
	kind := compositeType(def)
	if in.Adopt && kind == "" {
		return er.wrong(400, er.msg("Only weighted, mirroring, failover and highestRandomWeight services can be managed here"))
	}
	ledger, key := &ledgerMap{m: copyMap(er.env.Ledger)}, svcLedgerKey(name, s.agentID)
	res := er.result()
	res.Body = map[string]any{"ok": true, "owned": in.Adopt}
	switch {
	case in.Adopt:
		ledger.set(key, yamlrt.Map{{Key: "kind", Value: "composite-service"}, {Key: "type", Value: kind}, {Key: "children", Value: anyList(children)}, {Key: "file", Value: file}})
	case !ledger.has(key):
		return res
	default:
		ledger.pop(key)
	}
	res.Saved = name
	res.LedgerAfter, res.SaveLedger = ledger.m, true
	return res
}
