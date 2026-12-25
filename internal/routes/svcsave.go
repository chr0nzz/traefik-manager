package routes

import (
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	svcTaken     = "A service named '%(name)s' already exists"
	svcForeign   = "That service is not managed here"
	svcGone      = "Service not found"
	svcCannot    = "Cannot write to '%(config_file)s'"
	svcSelf      = "%(name)s cannot use itself as a backend"
	svcLoop      = "%(loop)s already routes back to %(name)s, which would make a cycle Traefik cannot load"
	kindBalancer = "loadBalancer"
)

var healthKeys = []string{"path", "port", "status", "followRedirects", "headers", "interval", "unhealthyInterval", "timeout", "scheme", "mode", "hostname", "method"}

type ServiceSaveInput struct {
	Body         string
	Fields       yamlrt.Map
	Agent        *SaveAgent
	UnknownAgent bool
}

func (er *editRun) wrong(status int, msg string) *EditResult {
	res := er.refused(status, msg)
	res.Body = map[string]any{"ok": false, "error": msg}
	return res
}

func (er *editRun) unparsed(msg string) *EditResult {
	res := er.wrong(409, msg)
	res.Body["message"] = msg
	return res
}

func ServiceSave(env *EditEnv, in ServiceSaveInput) (*EditResult, error) {
	res, err := planServiceSave(env, in)
	if err == nil {
		return res, nil
	}
	if no := takenService(env, in); no != nil {
		return no, nil
	}
	return nil, err
}

func planServiceSave(env *EditEnv, in ServiceSaveInput) (*EditResult, error) {
	return env.attempt(func(er *editRun) *EditResult { return er.serviceSave(in) }, bodyText(in.Fields, "originalName"), bodyText(in.Fields, "name"))
}

func takenService(env *EditEnv, in ServiceSaveInput) (res *EditResult) {
	err := error(nil)
	defer guard(&err, nil)
	name, original := bodyText(in.Fields, "name"), bodyText(in.Fields, "originalName")
	if _, sent := in.Fields.Get("originalName"); !sent || name == original {
		return nil
	}
	return newEditRun(env).refusedBeforeV1(in.Agent, bodyText(in.Fields, "configFile"), entryNames{names: []string{name}, path: []string{"http", "services"},
		id: svcTaken, taken: func(er *editRun, msg string) *EditResult { return er.wrong(409, msg) }})
}

func mapHas(d *backends, key string) (any, bool) {
	if d == nil {
		return nil, false
	}
	return d.m.Get(key)
}

func (er *editRun) serviceSave(in ServiceSaveInput) *EditResult {
	data := er.parseBackends(in.Body)
	text := func(key string) string { return settings.PyStrip(jsonStrOr(mapGetAny(data, key))) }
	name, kind, original, chosen := text("name"), text("type"), text("originalName"), text("configFile")
	raw := mapGetAny(data, "children")
	if msg := er.nameError(name); msg != "" {
		return er.wrong(400, msg)
	}
	if kind != kindBalancer && !slices.Contains(compositeTypes, kind) {
		return er.wrong(400, er.msg("Choose load balancer, weighted, mirroring or failover"))
	}
	children := normaliseChildren(raw)
	if kind == "failover" && len(children) > 2 {
		return er.wrong(400, er.msg("Failover takes two backends: the one that serves and the one that takes over"))
	}
	var hcSent, streamSent bool
	if data != nil {
		_, hcSent = data.m.Get("healthCheck")
		_, streamSent = data.m.Get("streamBody")
	}
	hcSent, streamSent = hcSent && kind == kindBalancer, streamSent && kind == "mirroring"
	extra := NewDict()
	if hcSent {
		if hc := healthcheckBlock(mapGetAny(data, "healthCheck")); hc != nil {
			extra.Set("healthCheck", hc)
		}
	}
	built := buildComposite(name, kind, children, extra)
	if built == nil {
		return er.wrong(400, er.msg("Add at least one backend"))
	}
	if streamSent && jsonTruthy(mapGetAny(data, "streamBody")) {
		built.block.M["mirroring"].(*Dict).Set("streamBody", true)
	}
	if in.UnknownAgent {
		return er.wrong(404, er.msg(agentGone))
	}
	s := er.entityFiles(in.Agent)
	if msg := s.anyUnreadable(); msg != "" {
		return er.unparsed(msg)
	}
	if clash := s.streamService(name, original); clash != "" {
		return er.wrong(400, er.msg("That name belongs to a %(clash)s service, and only HTTP services can be edited here", p("clash", clash)))
	}
	renamed := original != "" && original != name
	target, msg := s.serviceHome(orText(original, name), chosen)
	if msg != "" {
		return er.wrong(400, msg)
	}
	unmapped := s.unreadable(target, true)
	if unmapped != "" && s.agent != nil {
		return er.unparsed(unmapped)
	}
	section := sectionOf(target.data, "http", "services")
	if _, sent := mapHas(data, "originalName"); !sent {
		def, _ := section.GetOr(name, nil).(*Dict)
		if def.Has(kind) && (kind == kindBalancer || s.owns(target, name, def)) {
			original = name
		}
	}
	if name != original && len(s.holding(name, "http", "services")) > 0 {
		return er.wrong(409, er.msg(svcTaken, p("name", name)))
	}
	if renamed {
		def, _ := section.GetOr(original, nil).(*Dict)
		if !s.owns(target, original, def) && !def.Has(kindBalancer) {
			return er.wrong(403, er.msg(svcForeign))
		}
	}
	ledger := &ledgerMap{m: copyMap(er.env.Ledger)}
	before := childBases(section.GetOr(orText(original, name), nil))
	stale := append(ownedChildren(er.ledger, s.agentID, name), ownedChildren(er.ledger, s.agentID, original)...)
	s.changed(target)
	httpBlock := treeSection(target.data, "http")
	section = treeSection(httpBlock, "services")
	var disabled yamlrt.Map
	if renamed {
		def := section.M[original]
		del(section, original)
		put(section, name, def)
		disabled = s.repointService(original, name)
		ledger.pop(svcLedgerKey(original, s.agentID))
	}
	users := s.serviceIndex()
	if msg := s.blockedChildren(users, name, stale, built.owned); msg != "" {
		return er.wrong(409, msg)
	}
	if child, owner := claimedChild(er.ledger, name, original, s.agentID); child != "" {
		return er.wrong(409, er.msg("%(claimed)s already belongs to %(claimed2)s. Pick a different name", p("claimed", child), p("claimed2", owner)))
	}
	for _, child := range built.owned.Keys {
		if len(s.holding(child, "http", "services")) > 0 && !slices.Contains(stale, child) && !slices.Contains(before, child) {
			return er.wrong(409, er.msg(svcTaken, p("name", child)))
		}
	}
	if loop := s.loop(name, children); loop == name {
		return er.wrong(400, er.msg(svcSelf, p("name", name)))
	} else if loop != "" {
		return er.wrong(400, er.msg(svcLoop, p("loop", loop), p("name", name)))
	}
	if hcSent {
		keepHealthKeys(section.GetOr(name, nil), built.block)
	}
	var authored []string
	if hcSent {
		authored = append(authored, "healthCheck")
	}
	if streamSent {
		authored = append(authored, "streamBody")
	}
	mergeComposite(section, name, built, authored...)
	for _, child := range stale {
		if built.owned.Has(child) {
			continue
		}
		if section.Has(child) {
			del(section, child)
			ledger.pop(svcLedgerKey(child, s.agentID))
		}
	}
	if kind == kindBalancer {
		ledger.pop(svcLedgerKey(name, s.agentID))
	} else {
		for _, row := range compositeLedger(name, built, pyBasename(target.path), s.agentID) {
			ledger.set(row.Key, row.Value.(yamlrt.Map))
		}
	}
	if unmapped != "" {
		res := er.unparsed(unmapped)
		res.backups = []string{target.path}
		return res
	}
	res := s.finish()
	res.DisabledAfter, res.SaveDisabled = disabled, disabled != nil
	res.LedgerAfter, res.SaveLedger = ledger.m, true
	res.Saved = name
	res.Body = map[string]any{"ok": true, "name": name}
	return res
}

func treeSection(d *Dict, key string) *Dict {
	if v, ok := d.Get(key); ok {
		sub, isDict := v.(*Dict)
		if !isDict {
			stop("setdefault on a value that is not a map")
		}
		return sub
	}
	sub := NewDict()
	put(d, key, sub)
	return sub
}

func childBases(def any) []string {
	var out []string
	for _, ref := range compositeRefs("", def) {
		if name, ok := strings.CutSuffix(qualified(settings.PyStrip(refText(ref.in.M[ref.key]))), ownProvider); ok {
			out = append(out, name)
		}
	}
	return out
}

func (s *entityFiles) streamService(names ...string) string {
	for _, name := range names {
		if name = beforeAt(name); name == "" {
			continue
		}
		for _, f := range s.list {
			for _, proto := range []string{"tcp", "udp"} {
				if sectionOf(f.data, proto, "services").Has(name) {
					return strings.ToUpper(proto)
				}
			}
		}
	}
	return ""
}

func (s *entityFiles) serviceHome(name, chosen string) (target *rawFile, msg string) {
	if homes := s.holding(name, "http", "services"); len(homes) > 0 {
		return homes[0], ""
	}
	if s.agent == nil {
		place, usable := s.er.placed(chosen, false)
		if !usable {
			return nil, s.er.msg(svcCannot, p("config_file", chosen))
		}
		return s.at(place), ""
	}
	if s.agent.files[chosen] == nil {
		if chosen = "dynamic.yml"; len(s.agent.names) > 0 {
			chosen = s.agent.names[0]
		}
	}
	return s.at(chosen), ""
}

func (s *entityFiles) blockedChildren(users serviceIndex, parent string, stale []string, keep *Dict) string {
	for _, child := range stale {
		if keep.Has(child) {
			continue
		}
		if by := users.besides(child, parent); len(by) > 0 {
			return s.er.msg(mwInUse, p("child", child), p("users", nameList(by)))
		}
	}
	return ""
}

func claimedChild(ledger *Dict, parent, original, agentID string) (child, owner string) {
	prefix := svcLedgerKey(parent+childMark, agentID)
	for _, key := range ledger.keys() {
		row, ok := ledger.M[key].(*Dict)
		if !ok || !strings.HasPrefix(key, prefix) || !truthy(row.GetOr("child", nil)) {
			continue
		}
		if by := refText(row.GetOr("parent", "")); by != "" && by != "None" && by != parent && by != original {
			return strings.TrimPrefix(key, svcLedgerKey("", agentID)), by
		}
	}
	return "", ""
}

func (s *entityFiles) loop(name string, children []compChild) string {
	defs := map[string]any{}
	for _, f := range s.list {
		services := sectionOf(f.data, "http", "services")
		for _, k := range services.keys() {
			if _, ok := defs[k]; !ok {
				defs[k] = services.M[k]
			}
		}
	}
	own := func(ref string) string {
		bare, ok := strings.CutSuffix(qualified(ref), ownProvider)
		if !ok {
			return ""
		}
		return bare
	}
	for _, c := range children {
		start := own(c.name)
		if !c.service || start == "" {
			continue
		}
		if start == name {
			return name
		}
		seen := map[string]bool{}
		for todo := []string{start}; len(todo) > 0; {
			at := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			if seen[at] {
				continue
			}
			seen[at] = true
			for _, next := range childBases(defs[at]) {
				if next == name {
					return start
				}
				todo = append(todo, next)
			}
		}
	}
	return ""
}

func keepHealthKeys(was any, block *Dict) {
	prev := asDict(asDict(asDict(was).GetOr(kindBalancer, nil)).GetOr("healthCheck", nil))
	next, ok := block.M[kindBalancer].(*Dict).GetOr("healthCheck", nil).(*Dict)
	if !ok {
		return
	}
	for _, k := range prev.keys() {
		if !slices.Contains(healthKeys, k) && !next.Has(k) {
			putFrom(next, k, prev.M[k], prev, k)
		}
	}
}
