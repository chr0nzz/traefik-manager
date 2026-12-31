package routes

import (
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const typeNeeded = "route_type_needed"

func RouteType(sent string) string {
	if t := strings.ToLower(settings.PyStrip(sent)); slices.Contains(protos, t) {
		return t
	}
	return ""
}

func severalTypes(name string, types []string, field string) refusal {
	return refusedWith(typeNeeded, map[string]any{"name": name, "types": strings.ToUpper(strings.Join(types, ", ")), "field": field})
}

func typesOf(name string, configs ...*Dict) []string {
	var out []string
	for _, proto := range protos {
		if slices.ContainsFunc(configs, func(cfg *Dict) bool { return cfg != nil && rawSection(cfg, proto, "routers").Has(name) }) {
			out = append(out, proto)
		}
	}
	return out
}

func (er *editRun) noRoute(name string) *EditResult {
	return er.refused(404, er.msg("Route \"%(plain_id)s\" not found", p("plain_id", name)))
}

func (er *editRun) savedType(key string) string {
	saved, ok := mapGet(er.env.Disabled, key, nil).(yamlrt.Map)
	if !ok {
		return ""
	}
	t, _ := mapGet(saved, "protocol", "http").(string)
	return t
}

func (r *rawRun) tried(f func()) {
	if _, why := caught(f); why != "" && !r.text {
		stop(why)
	}
}

func (er *editRun) readable(paths []string) []*Dict {
	var out []*Dict
	for _, path := range paths {
		er.r.tried(func() { out = append(out, er.file(path).data) })
	}
	return out
}

func (er *editRun) switchedOff(key, name string, configs []*Dict, paths []string, here func(file string) bool) ([]string, *EditResult) {
	if t := er.r.env.Protocol; t != "" {
		if slices.Contains(typesOf(name, configs...), t) {
			return []string{t}, nil
		}
		if er.savedType(key) == t {
			if er.r.env.File != "" {
				scope, _ := snapshotScope(key)
				return nil, er.offAlready(scope, key, name, here)
			}
			return nil, er.result()
		}
		er.hiddenIn()
		for _, path := range paths {
			er.file(path)
		}
		return nil, er.noRoute(name)
	}
	if types := typesOf(name, configs...); len(types) > 1 {
		if msg := er.disabledTwin(key, name, types[0]); msg != "" {
			return nil, er.refused(409, msg)
		}
		return nil, er.turnedDown(severalTypes(name, types, "protocol"))
	}
	return protos, nil
}

func (er *editRun) switchedOn(key, name string, configs func() []*Dict) *EditResult {
	t := er.r.env.Protocol
	if t == "" || er.savedType(key) == t {
		return nil
	}
	if slices.Contains(typesOf(name, configs()...), t) {
		return er.result()
	}
	return er.noRoute(name)
}

func (r *rawRun) pickType(scan []string, rname string, sent *Dict) {
	if r.env.Protocol != "" {
		return
	}
	var configs []*Dict
	for _, path := range scan {
		r.tried(func() {
			if f := r.load(path); !f.raises && f.refused == nil {
				configs = append(configs, f.data)
			}
		})
	}
	types := typesOf(rname, configs...)
	if len(types) < 2 {
		return
	}
	if !slices.ContainsFunc(typesOf(rname, sent), func(t string) bool { return slices.Contains(types, t) }) {
		panic(severalTypes(rname, types, "protocol"))
	}
	r.env.Protocol = types[0]
}

func (r *rawRun) typesHere() []string {
	if r.env.Protocol != "" {
		return []string{r.env.Protocol}
	}
	return rawProtos
}

func (s *saveRun) changesType(a *saveArgs) bool {
	sent := RouteType(s.f.get("originalProtocol", ""))
	return sent != "" && sent != a.protocol
}

type picker func(paths []string, holding func([]string, string, []string) []string) []string

func (s *saveRun) storedAt(a *saveArgs, here func(file string) bool) bool {
	row, ok := s.er.env.Disabled.Get(a.oldDKey)
	return ok && slices.ContainsFunc(storedFiles(a.oldDKey, row), here)
}

func (s *saveRun) agentFrom(file string) string {
	if s.last != nil && s.snapped {
		return s.last.shown(file)
	}
	return s.last.onlyName(file)
}

func (s *saveRun) agentOrigin(a *saveArgs, file, name string, own bool) (*Dict, *EditResult) {
	er, all := s.er, s.agentAll()
	if !s.changesType(a) {
		s.read = all
	}
	row, stored := er.env.Disabled.Get(a.oldDKey)
	stored = stored && !s.notMine
	s.snapped = stored
	from := s.from
	if own {
		from = all.onlyName(file)
		if s.sentOrigin != "" && all.onlyName(s.sentOrigin) != from {
			if !stored || !s.storedAt(a, func(f string) bool { return f == s.sentOrigin || all.shown(f) == s.sentOrigin }) {
				return nil, er.noRoute(name)
			}
			from = ""
		}
	}
	if from != "" && slices.Contains(all.unseen, from) {
		return nil, er.nameUnchecked(from, name)
	}
	if !stored && all.files[from] == nil {
		return nil, er.noRoute(name)
	}
	if a.sentFile == "" {
		if a.cfgFilename = from; stored && all.files[from] == nil {
			files := storedFiles(a.oldDKey, row)
			a.cfgFilename = all.shown(files[len(files)-1])
		}
	}
	return all.data(from), nil
}

func (s *saveRun) hostOrigin(a *saveArgs, file, name string, own bool, pick picker) (*Dict, *EditResult) {
	er := s.er
	row, stored := er.env.Disabled.Get(a.oldDKey)
	stored = stored && !s.notMine
	var paths, targets []string
	clash := false
	er.quietly(func() {
		if a.sentFile != "" {
			targets = er.r.filesNamed(a.sentFile)
		}
		if !own {
			if s.from != "" {
				paths = []string{s.from}
			}
			return
		}
		paths = er.r.filesThere(file)
		s.unlisted = len(paths) > 0 && er.r.resolve(file) == ""
		if s.sentOrigin == "" {
			return
		}
		sent := er.r.filesNamed(s.sentOrigin)
		paths = slices.DeleteFunc(slices.Clone(paths), func(a string) bool {
			return !slices.ContainsFunc(sent, func(b string) bool { return er.r.realpath(a) == er.r.realpath(b) })
		})
		clash = len(paths) == 0 && !(stored && (s.storedAt(a, er.deletesFrom(s.sentOrigin, sent)) || s.storedAt(a, er.shownAs(s.sentOrigin))))
	})
	if a.sentFile != "" && len(targets) == 0 && (er.r.env.ActiveDir == "" || er.r.resolveQuietly(a.sentFile) == "") {
		return nil, er.refused(409, er.msg(fileNoUse, p("file", a.sentFile)))
	}
	if clash || len(paths) == 0 && !stored {
		return nil, er.noRoute(name)
	}
	live := pick(paths, er.holding)
	if len(live) > 1 && len(targets) == 1 && slices.Contains(live, targets[0]) {
		live = targets
	}
	if len(live) > 1 {
		return nil, er.turnedDown(severalFiles(name, er.r.labels(live), "originalConfigFile"))
	}
	kept := []string{}
	if stored {
		files := storedFiles(a.oldDKey, row)
		kept = er.storedIn(files[len(files)-1])
		if len(live) == 0 && len(paths) > 1 && len(kept) == 1 && slices.Contains(paths, kept[0]) {
			paths = kept
		}
	}
	switch {
	case len(live) == 1:
		s.originPath = live[0]
	case len(paths) > 0:
		s.originPath = paths[0]
	}
	switch {
	case a.sentFile == "" && s.originPath != "":
		a.targetPath = s.originPath
		if own {
			a.cfgFilename = file
		} else if er.multi() {
			a.cfgFilename = er.r.label(s.originPath)
		}
	case a.sentFile == "" && len(kept) == 1:
		a.targetPath = kept[0]
	case len(targets) > 1 && slices.Contains(targets, s.originPath):
		a.targetPath = s.originPath
	case len(targets) > 1:
		return nil, er.turnedDown(severalFiles(name, er.r.labels(targets), "configFile"))
	}
	if s.originPath != "" {
		return er.file(s.originPath).data, nil
	}
	return NewDict(), nil
}

func (s *saveRun) pickOrigin(a *saveArgs) *EditResult {
	er := s.er
	if !a.isEdit || a.originalID == "" {
		return nil
	}
	file, name := splitID(a.originalID)
	own := strings.Contains(a.originalID, "::")
	sent := RouteType(s.f.get("originalProtocol", ""))
	pick := func(paths []string, holding func([]string, string, []string) []string) []string {
		if sent != "" {
			return holding(paths, name, []string{sent})
		}
		if all := holding(paths, name, []string{a.protocol}); len(all) > 0 {
			return all
		}
		return holding(paths, name, protos)
	}
	var cfg *Dict
	var res *EditResult
	if s.agentID != "" {
		cfg, res = s.agentOrigin(a, file, name, own)
	} else {
		cfg, res = s.hostOrigin(a, file, name, own, pick)
	}
	if res != nil {
		return res
	}
	live, saved := typesOf(name, cfg), er.savedType(a.oldDKey)
	if s.notMine {
		saved, a.snapshot = "", nil
	}
	if saved != "" && !slices.Contains(protos, saved) {
		return nil
	}
	types := slices.DeleteFunc(slices.Clone(protos), func(t string) bool { return t != saved && !slices.Contains(live, t) })
	switch {
	case sent != "" && !slices.Contains(types, sent):
		return er.noRoute(name)
	case sent != "":
		s.origin, s.changing = sent, sent != a.protocol
	case len(types) == 1:
		s.origin = types[0]
	case slices.Contains(types, a.protocol):
		s.origin = a.protocol
	case len(types) > 1:
		return er.turnedDown(severalTypes(name, types, "originalProtocol"))
	case s.sentOrigin != "":
		return er.noRoute(name)
	default:
		s.gone = true
	}
	if saved == "" || s.origin == "" {
		return nil
	}
	if saved == s.origin {
		s.ownKey = a.oldDKey
	}
	if slices.Contains(live, saved) && s.origin == saved {
		return s.fail(409, er.msg("A route named %(name)s already exists", p("name", name)))
	}
	if saved != s.origin {
		a.snapshot = nil
	}
	return nil
}

func (s *saveRun) origins() []string {
	if s.gone {
		return nil
	}
	if s.origin == "" {
		return protos
	}
	return []string{s.origin}
}

func (s *saveRun) newID(a saveArgs, routerName string) string {
	if _, name := splitID(a.originalID); a.snapshot != nil && name == routerName && s.sentOrigin != "" && s.sentOrigin == settings.PyStrip(a.sentFile) {
		return a.oldDKey
	}
	id := routerName
	if strings.Contains(a.originalID, "::") {
		id = a.cfgFilename + "::" + routerName
	}
	if s.agentID != "" {
		id = "agent_" + s.agentID + "::" + id
	}
	return id
}

func (s *saveRun) freeService(a saveArgs, proto, wanted, name string) string {
	taken := func(service string) bool {
		return s.anywhere(a, func(cfg *Dict) bool { return rawSection(cfg, proto, "services").Has(service) })
	}
	if !taken(wanted) {
		return wanted
	}
	service := name + "-service"
	for n := int64(2); taken(service); n++ {
		service = name + "-service-" + settings.PyStr(n)
	}
	return service
}

func (s *saveRun) named(cfg *Dict, proto, name string) bool {
	if slices.Contains(typesOf(name, cfg), proto) {
		return true
	}
	for _, key := range s.er.disabled.keys() {
		agent, id := snapshotScope(key)
		if agent == s.agentID && key != s.ownKey && disabledRouterName(id) == name && s.er.savedType(key) == proto {
			return true
		}
	}
	return false
}

func (s *saveRun) anywhere(a saveArgs, found func(cfg *Dict) bool) bool {
	if s.agentID == "" {
		real := s.er.r.realpath
		seen := map[string]bool{real(a.targetPath): true}
		if s.movedOld != nil && !seen[real(s.movedOld.path)] {
			seen[real(s.movedOld.path)] = true
			if found(s.movedOld.data) {
				return true
			}
		}
		return found(s.target.data) || slices.ContainsFunc(s.er.r.env.Paths, func(path string) bool {
			return !seen[real(path)] && found(s.er.file(path).data)
		})
	}
	return found(s.target.data) || slices.ContainsFunc(s.last.names, func(name string) bool {
		f := s.last.files[name]
		if s.movedOld != nil && name == s.movedOld.path {
			f = s.movedOld
		}
		return name != a.cfgFilename && found(f.data)
	})
}

func (s *saveRun) keepsHeaders(a saveArgs, name string) bool {
	uses := func(cfg *Dict, own string) bool {
		return slices.ContainsFunc(append(routerRefs(cfg, "http"), chainRefs(cfg, "http")...), func(r mwRef) bool {
			return (r.chain || r.owner != own) && slices.ContainsFunc(r.list, func(ref any) bool { return refersTo(ref, name) })
		})
	}
	saved := slices.ContainsFunc(disabledRefs(s.er.disabled, s.agentID, "http"), func(r mwRef) bool {
		return r.owner != s.ownKey && slices.ContainsFunc(r.list, func(ref any) bool { return refersTo(ref, name) })
	})
	return rawSection(s.target.data, "http", "middlewares").Has(name) &&
		(saved || uses(s.target.data, a.svcName) || s.er.usedInRest(s.target.data, func(c *Dict) bool { return uses(c, "") }))
}

func (s *saveRun) usesMiddleware(a saveArgs, name string) bool {
	uses := func(refs []mwRef) bool {
		return slices.ContainsFunc(refs, func(r mwRef) bool {
			own := s.ownKey != "" && r.owner == s.ownKey
			return !own && slices.ContainsFunc(r.list, func(ref any) bool { return refersTo(ref, name) })
		})
	}
	return uses(disabledRefs(s.er.disabled, s.agentID, "http")) ||
		s.anywhere(a, func(cfg *Dict) bool { return uses(routerRefs(cfg, "http")) || uses(chainRefs(cfg, "http")) })
}

func (s *saveRun) neededElsewhere(a saveArgs, cfg *Dict, proto, service string) bool {
	s.er.within = proto
	defer func() { s.er.within = "" }()
	return s.er.usedInRest(cfg, func(c *Dict) bool {
		replaced := ""
		if c == s.target.data && proto == a.protocol {
			replaced = a.svcName
		}
		return !rawSection(c, proto, "services").Has(service) && s.er.usedIn(c, service, replaced, true)
	})
}

func (s *saveRun) serviceTaken(a saveArgs, seeded *seedInfo, prevSrc *Dict, service, plainID string) bool {
	proto, config := a.protocol, s.target.data
	own := ""
	switch {
	case seeded != nil:
		if !seeded.hadServices[proto][service] {
			return false
		}
		own = plainID
	case !rawSection(config, proto, "services").Has(service):
		return false
	case slices.Contains(typesOf(a.svcName, config), proto):
		own = a.svcName
	}
	s.er.within = proto
	defer func() { s.er.within = "" }()
	if s.er.usedIn(config, service, own, true) {
		return true
	}
	for _, key := range s.er.disabled.keys() {
		router := asDict(asDict(s.er.disabled.M[key]).GetOr("router", nil))
		if agent, _ := snapshotScope(key); agent == s.agentID && key != s.ownKey && s.er.savedType(key) == proto && svcKey(router.GetOr("service", "")) == service {
			return true
		}
	}
	return s.er.usedInRest(config, func(c *Dict) bool {
		moved := ""
		if c == prevSrc {
			moved = plainID
		}
		return !rawSection(c, proto, "services").Has(service) && s.er.usedIn(c, service, moved, true)
	})
}

func (s *saveRun) usesTransport(a saveArgs, proto, name string) bool {
	for _, key := range s.er.disabled.keys() {
		snap := asDict(s.er.disabled.M[key])
		if agent, _ := snapshotScope(key); agent == s.agentID && key != s.ownKey && s.er.savedType(key) == proto && transportName(snap.GetOr("service", nil)) == name {
			return true
		}
	}
	return s.anywhere(a, func(cfg *Dict) bool {
		services := rawSection(cfg, proto, "services")
		return slices.ContainsFunc(services.keys(), func(k string) bool {
			return transportName(services.M[k]) == name && (k != s.left || s.movedOld == nil || cfg != s.movedOld.data) &&
				(cfg != s.target.data || k != s.service && !s.ledger.ownsChild(k, s.rawAgentID, []string{s.service, a.svcName, a.svcName + "-service"}))
		})
	})
}

func (s *saveRun) keepsTransport(a saveArgs, proto, name string) bool {
	used := true
	caught(func() { used = s.usesTransport(a, proto, name) })
	return used
}

func (s *saveRun) dropMovedTransport(a saveArgs, cfg *Dict, proto, key, name string) {
	block := pget(cfg, proto)
	tps := pget(block, "serversTransports")
	if !tps.Has(name) || !s.ledger.has(key) || s.named(cfg, proto, strings.TrimSuffix(name, "-transport")) {
		return
	}
	if s.usesTransport(a, proto, name) {
		s.kept = append(s.kept, keptPart{cfg, proto, "serversTransports", name})
		return
	}
	del(tps, name)
	if tps.Len() == 0 {
		del(block, "serversTransports")
	}
	s.ledger.pop(key)
	s.ledgerChg = true
}

func (s *saveRun) dropHeaders(a saveArgs, cfg *Dict, name string) {
	key := s.ledgerKey(name)
	if !s.ledger.has(key) {
		return
	}
	if rawSection(cfg, "http", "middlewares").Has(name) && s.usesMiddleware(a, name) {
		s.kept = append(s.kept, keptPart{cfg, "http", "middlewares", name})
		return
	}
	http := pget(cfg, "http")
	mws := pget(http, "middlewares")
	popKey(mws, name)
	if mws.Len() == 0 && http.Has("middlewares") {
		del(http, "middlewares")
	}
	s.ledger.pop(key)
	s.ledgerChg = true
}

type keptPart struct {
	cfg               *Dict
	proto, kind, name string
}

func (s *saveRun) dropReplaced(config *Dict) {
	for _, k := range s.kept {
		if k.cfg == config || !rawSection(config, k.proto, k.kind).Has(k.name) {
			continue
		}
		block := pget(k.cfg, k.proto)
		section := pget(block, k.kind)
		popKey(section, k.name)
		if section.Len() == 0 && block.Has(k.kind) {
			del(block, k.kind)
		}
	}
}

func (s *saveRun) takeOut(a saveArgs, cfg *Dict, plainID string) {
	others := func(found func(*Dict) bool) bool {
		return s.anywhere(a, func(c *Dict) bool { return c != cfg && found(c) })
	}
	s.er.within = s.origin
	if s.er.removeRouter(trackEdit{cfg}, s.origin, plainID, s.ledger, s.agentID, others) {
		s.ledgerChg = true
	}
	s.er.within = ""
	if s.origin == "http" {
		s.dropHeaders(a, cfg, plainID+"-headers")
	}
}
