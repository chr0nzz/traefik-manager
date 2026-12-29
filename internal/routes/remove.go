package routes

import (
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type cfgEdit interface {
	root() *Dict
	del(d *Dict, path []string, key string)
}

type hostEdit struct {
	er *editRun
	f  *rawFile
}

func (h hostEdit) root() *Dict { return h.f.data }

func (h hostEdit) del(d *Dict, path []string, key string) {
	h.er.editor(h.f).remove(d, nodeOf(h.f, path...), key, path[0])
}

type plainEdit struct{ d *Dict }

func (p plainEdit) root() *Dict { return p.d }

func (p plainEdit) del(d *Dict, path []string, key string) {
	if !d.Has(key) {
		stop("delete of a missing key")
	}
	d.Delete(key)
}

type ledgerMap struct{ m yamlrt.Map }

func (l *ledgerMap) has(key string) bool {
	_, ok := l.m.Get(key)
	return ok
}

func (l *ledgerMap) pop(key string) {
	for i := range l.m {
		if l.m[i].Key == key {
			l.m = append(l.m[:i:i], l.m[i+1:]...)
			return
		}
	}
}

func textOrEmpty(v any) string {
	if !truthy(v) {
		return ""
	}
	return scalarText(v)
}

func svcLedgerKey(name, agentID string) string {
	if agentID != "" {
		return "agent_" + agentID + "::svc::" + name
	}
	return "svc::" + name
}

func (er *editRun) removeRouter(c cfgEdit, sec, name string, ledger *ledgerMap, agentID string, others func(func(*Dict) bool) bool) bool {
	cfg := c.root()
	s := orDictGet(cfg, sec)
	routers := orDictGet(s, "routers")
	if !routers.Has(name) {
		return false
	}
	svc := ""
	if rv := routers.M[name]; truthy(rv) {
		rd, ok := rv.(*Dict)
		if !ok {
			stop("router is not a map")
		}
		svc = textOrEmpty(rd.GetOr("service", nil))
	}
	svc = settings.PyStrip(svc)
	c.del(routers, []string{sec, "routers"}, name)
	sv, hasServices := s.Get("services")
	if svc == "" || !hasServices {
		return true
	}
	services, ok := sv.(*Dict)
	if !ok {
		if truthy(sv) {
			stop("services is not a map")
		}
		return true
	}
	if !services.Has(svc) || er.shared(cfg, svc, name, others) {
		return true
	}
	def := services.M[svc]
	tcpLink := ""
	if sec == "tcp" {
		tcpLink = textOrEmpty(asDict(asDict(def).GetOr("loadBalancer", nil)).GetOr("serversTransport", nil))
	}
	link := ""
	if sec == "http" {
		if d, ok := def.(*Dict); ok {
			if lb, ok := d.GetOr("loadBalancer", nil).(*Dict); ok {
				link = textOrEmpty(lb.GetOr("serversTransport", nil))
			}
		}
	}
	c.del(services, []string{sec, "services"}, svc)
	exclude := ""
	if sec == "http" {
		exclude = svc
	}
	er.dropOwnedTransport(c, exclude, ledger, agentID, svc+"-transport")
	if link != "" && link != svc+"-transport" {
		er.dropOwnedTransport(c, svc, ledger, agentID, link)
	}
	if tcpLink != "" {
		er.dropOwnedTCPTransport(c, tcpLink, ledger, agentID)
	}
	if sec == "http" {
		prefix := name + childMark
		for _, k := range append([]string(nil), services.Keys...) {
			if strings.HasPrefix(k, prefix) && ledger.ownsChild(k, agentID, []string{svc, name, name + "-service"}) && !er.shared(cfg, k, name, others) {
				c.del(services, []string{sec, "services"}, k)
				ledger.pop(svcLedgerKey(k, agentID))
			}
		}
		ledger.pop(svcLedgerKey(svc, agentID))
	}
	return true
}

func equalsText(v any, s string) bool {
	x, ok := v.(string)
	return ok && x == s
}

func (er *editRun) usedInRest(cfg *Dict, uses func(*Dict) bool) bool {
	if er.rest == nil {
		return false
	}
	used := true
	caught(func() { used = er.rest(func(c *Dict) bool { return c != cfg && uses(c) }) })
	return used
}

func (er *editRun) hostRest(target string) func(found func(*Dict) bool) bool {
	same := func(path string) bool {
		return path == target || er.r.env.Realpath != nil && er.r.realpath(path) == er.r.realpath(target)
	}
	return func(found func(*Dict) bool) bool {
		return slices.ContainsFunc(er.r.env.Paths, func(path string) bool { return !same(path) && found(er.file(path).data) })
	}
}

func linksTransport(cfg *Dict, proto, name, exclude string) bool {
	services := rawSection(cfg, proto, "services")
	return slices.ContainsFunc(services.keys(), func(k string) bool { return k != exclude && transportName(services.M[k]) == name })
}

func (er *editRun) transportInUse(cfg *Dict, name, exclude string) bool {
	http := orDictGet(cfg, "http")
	services := orDictGet(http, "services")
	for _, sn := range services.keys() {
		sd, ok := services.M[sn].(*Dict)
		if sn == exclude || !ok {
			continue
		}
		if lb, ok := sd.GetOr("loadBalancer", nil).(*Dict); ok && equalsText(lb.GetOr("serversTransport", nil), name) {
			return true
		}
	}
	if er.usedInRest(cfg, func(c *Dict) bool { return linksTransport(c, "http", name, "") }) {
		return true
	}
	for _, k := range er.disabled.Keys {
		snap, ok := er.disabled.M[k].(*Dict)
		if !ok {
			continue
		}
		svc, ok := snap.GetOr("service", nil).(*Dict)
		if !ok {
			continue
		}
		if lb, ok := svc.GetOr("loadBalancer", nil).(*Dict); ok && equalsText(lb.GetOr("serversTransport", nil), name) {
			return true
		}
	}
	return false
}

func (er *editRun) tcpTransportInUse(cfg *Dict, name string) bool {
	tcp := orDictGet(cfg, "tcp")
	services := orDictGet(tcp, "services")
	for _, sn := range services.keys() {
		sd, ok := services.M[sn].(*Dict)
		if !ok {
			continue
		}
		if lb, ok := sd.GetOr("loadBalancer", nil).(*Dict); ok && equalsText(lb.GetOr("serversTransport", nil), name) {
			return true
		}
	}
	if er.usedInRest(cfg, func(c *Dict) bool { return linksTransport(c, "tcp", name, "") }) {
		return true
	}
	for _, k := range er.disabled.Keys {
		snap, ok := er.disabled.M[k].(*Dict)
		if !ok || !equalsText(snap.GetOr("protocol", nil), "tcp") {
			continue
		}
		lb := asDict(asDict(snap.GetOr("service", nil)).GetOr("loadBalancer", nil))
		if equalsText(lb.GetOr("serversTransport", nil), name) {
			return true
		}
	}
	return false
}

func (er *editRun) dropOwnedTransport(c cfgEdit, svcName string, ledger *ledgerMap, agentID, name string) bool {
	if svcName == "" && name == "" {
		return false
	}
	if name == "" {
		name = svcName + "-transport"
	}
	key := "tp::" + name
	if agentID != "" {
		key = "agent_" + agentID + "::tp::" + name
	}
	if !ledger.has(key) {
		return false
	}
	cfg := c.root()
	http := orDictGet(cfg, "http")
	transports := orDictGet(http, "serversTransports")
	if transports.Has(name) {
		if er.transportInUse(cfg, name, svcName) {
			return false
		}
		c.del(transports, []string{"http", "serversTransports"}, name)
		if transports.Len() == 0 && http.Has("serversTransports") {
			c.del(http, []string{"http"}, "serversTransports")
		}
	}
	ledger.pop(key)
	return true
}

func (er *editRun) dropOwnedTCPTransport(c cfgEdit, name string, ledger *ledgerMap, agentID string) bool {
	key := "tcptp::" + name
	if agentID != "" {
		key = "agent_" + agentID + "::" + key
	}
	if name == "" || !ledger.has(key) {
		return false
	}
	cfg := c.root()
	tcp := orDictGet(cfg, "tcp")
	transports := orDictGet(tcp, "serversTransports")
	if transports.Has(name) {
		if er.tcpTransportInUse(cfg, name) {
			return false
		}
		c.del(transports, []string{"tcp", "serversTransports"}, name)
		if transports.Len() == 0 && tcp.Has("serversTransports") {
			c.del(tcp, []string{"tcp"}, "serversTransports")
		}
	}
	ledger.pop(key)
	return true
}

type DeleteInput struct {
	RouterID   string
	ConfigFile string
	AgentID    string
	Protocol   string
	Enabled    *bool
	KnownAgent func(id string) bool
}

func (in DeleteInput) wants(enabled bool) bool { return in.Enabled == nil || *in.Enabled == enabled }

func (in DeleteInput) prefix() string {
	if in.AgentID == "" {
		return ""
	}
	return "agent_" + in.AgentID + "::"
}

func (in DeleteInput) foreign() string {
	if owner, _ := snapshotScope(in.prefix() + in.RouterID); owner != in.AgentID {
		return owner
	}
	return ""
}

func (in DeleteInput) chosenFile() string {
	file, _ := splitID(in.RouterID)
	return orText(in.ConfigFile, file)
}

func (in DeleteInput) stored(disabled yamlrt.Map, here func(file string) bool) (yamlrt.Map, bool) {
	exact := in.prefix() + in.RouterID
	owner := in.foreign()
	if v, ok := disabled.Get(exact); ok && (owner == "" || in.KnownAgent == nil || !in.KnownAgent(owner)) {
		return yamlrt.Map{{Key: exact, Value: v}}, true
	}
	if owner != "" {
		return nil, false
	}
	_, plain := splitID(in.RouterID)
	var out yamlrt.Map
	for _, it := range disabled {
		agent, id := snapshotScope(it.Key)
		if agent != in.AgentID || disabledRouterName(id) != plain {
			continue
		}
		file, _ := splitID(id)
		if m, isMap := it.Value.(yamlrt.Map); isMap && file == "" {
			file, _ = mapGet(m, "configFile", "").(string)
		}
		if here(file) {
			out = append(out, it)
		}
	}
	return out, false
}

func (in DeleteInput) disabledKey(disabled yamlrt.Map, here func(file string) bool) string {
	if in.Enabled != nil && *in.Enabled {
		return ""
	}
	found, exact := in.stored(in.named(disabled), here)
	if len(found) == 0 || !exact && in.Enabled != nil && strings.Contains(in.RouterID, "::") {
		return ""
	}
	return found[0].Key
}

func (in DeleteInput) snapshot(disabled yamlrt.Map, prefix string) any {
	if in.Enabled != nil {
		return nil
	}
	v, _ := disabled.Get(prefix + in.RouterID)
	return v
}

func (in DeleteInput) sections(snapshot any) []string {
	if slices.Contains(protos, in.Protocol) {
		return []string{in.Protocol}
	}
	if snapshot == nil {
		return protos
	}
	m, isMap := snapshot.(yamlrt.Map)
	if !isMap {
		return nil
	}
	for _, sec := range protos {
		if mapGet(m, "protocol", "http") == any(sec) {
			return []string{sec}
		}
	}
	return nil
}

func savedTypes(rows yamlrt.Map) []string {
	var types []string
	for _, it := range rows {
		t := "?"
		if saved, ok := it.Value.(yamlrt.Map); ok {
			if text, isText := mapGet(saved, "protocol", "http").(string); isText && text != "" {
				t = text
			}
		}
		types = append(types, t)
	}
	return types
}

func (er *editRun) deleteUnclear(in DeleteInput, configs []*Dict, plain string, here func(file string) bool) *EditResult {
	if slices.Contains(protos, in.Protocol) {
		return nil
	}
	found := typesOf(plain, configs...)
	if in.wants(false) {
		rows, exact := in.stored(er.env.Disabled, here)
		if exact || !strings.Contains(in.RouterID, "::") || in.Enabled == nil && len(found) == 0 {
			found = append(found, savedTypes(rows)...)
		}
	}
	types := slices.DeleteFunc(slices.Clone(protos), func(t string) bool { return !slices.Contains(found, t) })
	for _, t := range found {
		if !slices.Contains(types, t) {
			types = append(types, t)
		}
	}
	if len(types) < 2 {
		return nil
	}
	return er.turnedDown(severalTypes(plain, types, "protocol"))
}

func (er *editRun) deleteFile(name string, resolve func(string) string) string {
	path := ""
	if name != "" {
		path = resolve(name)
	}
	if path == "" && (name == "" || len(er.r.env.Paths) == 1) {
		return er.configPath()
	}
	return path
}

func (er *editRun) deletesFrom(chosen string) func(file string) bool {
	return func(file string) bool {
		if chosen == "" || file == chosen {
			return true
		}
		a, b := er.deleteFile(chosen, er.r.resolveQuietly), er.deleteFile(file, er.r.resolveQuietly)
		return a != "" && b != "" && er.r.realpath(a) == er.r.realpath(b)
	}
}

func (in DeleteInput) named(disabled yamlrt.Map) yamlrt.Map {
	if !slices.Contains(protos, in.Protocol) {
		return disabled
	}
	out := yamlrt.Map{}
	for _, it := range disabled {
		if m, isMap := it.Value.(yamlrt.Map); isMap && mapGet(m, "protocol", "http") == any(in.Protocol) {
			out = append(out, it)
		}
	}
	return out
}

func (er *editRun) msg(id string, params ...i18n.Param) string {
	return er.r.msg(id, params...)
}

func (er *editRun) shown(spec *i18n.Spec) string { return i18n.Render(spec, er.r.env.T) }

func Delete(env *EditEnv, in DeleteInput) (*EditResult, error) {
	return env.attempt(func(er *editRun) *EditResult { return er.deleteRoute(in) }, in.RouterID)
}

func (er *editRun) deleteRoute(in DeleteInput) *EditResult {
	env := er.env
	_, plain := splitID(in.RouterID)
	ledger := &ledgerMap{m: copyMap(env.Ledger)}
	search := er.r.env.Paths
	chosen := in.chosenFile()
	if chosen != "" {
		resolve := er.r.resolve
		if in.ConfigFile == "" {
			resolve = er.r.resolveQuietly
		}
		search = nil
		if path := er.deleteFile(chosen, resolve); path != "" {
			search = []string{path}
		}
	}
	here := er.deletesFrom(chosen)
	if !in.wants(true) || in.foreign() != "" {
		search = nil
	}
	if res := er.deleteUnclear(in, er.readable(search), plain, here); res != nil {
		return res
	}
	sections := in.sections(in.snapshot(env.Disabled, ""))
	deleted, changed := false, false
	for _, target := range search {
		f := er.file(target)
		er.rest = er.hostRest(target)
		for _, sec := range sections {
			if er.removeRouter(hostEdit{er, f}, sec, plain, ledger, in.AgentID, er.localOthers(target)) {
				changed, deleted = true, true
				er.save(f)
				break
			}
		}
		if deleted {
			break
		}
	}
	res := er.result()
	if !deleted {
		if key := in.disabledKey(env.Disabled, here); key != "" {
			res.DisabledAfter = delItem(copyMap(env.Disabled), key)
			res.SaveDisabled = true
			deleted = true
		}
	}
	if !deleted {
		if in.wants(true) {
			er.hiddenIn()
		}
		res.Status = 404
		res.Body = map[string]any{"ok": false, "message": er.msg("Route \"%(plain_id)s\" not found", p("plain_id", plain))}
		return res
	}
	if changed {
		res.LedgerAfter = ledger.m
		res.SaveLedger = true
	}
	res.Deleted = plain
	res.Body = map[string]any{"ok": true, "message": er.msg("Route %(name)s deleted", p("name", plain))}
	return res
}

func scalarText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case int64, bool, float64:
		return settings.PyStr(x)
	}
	stop("str of a value that is not text")
	return ""
}
