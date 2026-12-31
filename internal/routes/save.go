package routes

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

type SaveInput struct {
	Form     url.Values
	Settings yamlrt.Map
	Agent    *SaveAgent
}

type SaveAgent struct {
	ID    string
	Load  AgentLoad
	Texts func() [][2]string
}

type form struct{ v url.Values }

func (f form) has(k string) bool { _, ok := f.v[k]; return ok }

func (f form) get(k, def string) string {
	if vs, ok := f.v[k]; ok && len(vs) > 0 {
		return vs[0]
	}
	return def
}

func (f form) list(k string) []string { return f.v[k] }

var sniName = regexp.MustCompile(`^[A-Za-z0-9_*]([A-Za-z0-9_.-]*[A-Za-z0-9])?$`)

func sniOK(s string) bool {
	n := utf8.RuneCountInString(s)
	return n >= 1 && n <= 253 && !strings.Contains(s, "\n") && sniName.MatchString(s)
}

var nameForbidden = regexp.MustCompile(`[@/,:{}]|[\x00-\x1f\x7f]`)

func (er *editRun) nameError(name string) string {
	if settings.PyStrip(name) == "" {
		return er.msg("Give it a name")
	}
	name = settings.PyStrip(name)
	if name == "." || name == ".." {
		return er.msg("That name is reserved")
	}
	if utf8.RuneCountInString(name) > 100 {
		return er.msg("Keep the name to %(max)d characters or fewer", p("max", int64(100)))
	}
	if nameForbidden.MatchString(name) {
		return er.msg("A name cannot contain any of these characters: %(chars)s", p("chars", "@ / , : { }"))
	}
	return ""
}

func pget(d *Dict, k string) *Dict {
	if d == nil {
		return NewDict()
	}
	v, ok := d.Get(k)
	if !ok {
		return NewDict()
	}
	x, isDict := v.(*Dict)
	if !isDict {
		stop("get on a value that is not a map")
	}
	return x
}

func pgetAny(d *Dict, k string) any {
	if d == nil {
		return nil
	}
	v, _ := d.Get(k)
	return v
}

func strictText(v any) string {
	if !truthy(v) {
		return ""
	}
	return scalarText(v)
}

func pyStrValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case string:
		return x
	case bool:
		if x {
			return "True"
		}
		return "False"
	case int64:
		return pyStr(x)
	}
	stop("str of a value Go does not print like Python")
	return ""
}

type saveRun struct {
	unseen     []string
	er         *editRun
	in         SaveInput
	f          form
	ledger     *ledgerMap
	ledgerChg  bool
	backup     string
	agentID    string
	mark       int
	hasMark    bool
	extra      string
	movedOld   *rawFile
	target     *rawFile
	movedTrack *tracked
	tracks     map[*rawFile]*tracked
	rawAgentID string
	origin     string
	changing   bool
	unlisted   bool
	originPath string
	from       string
	sentOrigin string
	notMine    bool
	snapped    bool
	gone       bool
	reuse      bool
	service    string
	ownKey     string
	kept       []keptPart
	read       *agentSet
	last       *agentSet
	left       string
}

func (s *saveRun) agentAll() *agentSet {
	if all := s.read; all != nil {
		s.read = nil
		return all
	}
	s.last = s.er.mustLoad(s.in.Agent.Load)
	return s.last
}

func (s *saveRun) agentSource(name string) *Dict {
	f := s.agentAll().files[name]
	if f == nil {
		return NewDict()
	}
	s.trackFile(f)
	return f.data
}

func (s *saveRun) allConfigs() []*Dict {
	var out []*Dict
	if s.agentID != "" {
		all := s.agentAll()
		for _, k := range all.names {
			out = append(out, all.files[k].data)
		}
		return out
	}
	for _, path := range s.er.r.env.Paths {
		out = append(out, s.er.file(path).data)
	}
	return out
}

func (s *saveRun) others(a saveArgs) func(func(*Dict) bool) bool {
	if s.agentID == "" {
		return s.er.localOthers(a.targetPath)
	}
	var loaded *agentSet
	return func(f func(*Dict) bool) bool {
		if loaded == nil {
			loaded = s.agentAll()
			if old := s.movedOld; old != nil && loaded.files[old.path] != nil {
				loaded.files[old.path] = old
			}
		}
		return loaded.others(a.cfgFilename)(f)
	}
}

func (s *saveRun) resolvesToComposite(name string) bool {
	if s.agentID == "" {
		return s.er.resolvesToComposite(name)
	}
	if name == "" {
		return false
	}
	all := s.agentAll()
	for _, k := range all.names {
		if compositeIn(all.files[k].data, name) {
			return true
		}
	}
	return false
}

func (s *saveRun) trackFile(f *rawFile) *tracked {
	if s.tracks == nil {
		s.tracks = map[*rawFile]*tracked{}
	}
	if t, ok := s.tracks[f]; ok {
		return t
	}
	t := s.er.track(f)
	s.tracks[f] = t
	return t
}

func (s *saveRun) resolvePy(name string) string {
	if name == "" {
		return s.er.configPath()
	}
	return s.er.r.resolve(name)
}

func (s *saveRun) fromPath(name string) string {
	if s.originPath != "" {
		return s.originPath
	}
	return s.resolvePy(name)
}

func (s *saveRun) resolveQuietly(name string) string {
	if name == "" {
		return s.er.configPath()
	}
	return s.er.r.resolveQuietly(name)
}

func (s *saveRun) moveOut(a saveArgs, plainID, origCF, serviceRef, serviceName string, hdrPresent bool) *EditResult {
	er := s.er
	var old *rawFile
	var t *tracked
	cfg := NewDict()
	oldPath := ""
	if s.agentID != "" {
		old = s.agentAll().target(origCF)
		if msg := er.agentProblem(old); msg != "" {
			return s.fail(409, msg)
		}
		t = s.trackFile(old)
		cfg = old.data
	} else {
		oldPath = s.fromPath(origCF)
	}
	if oldPath != "" {
		old = s.sourceFile(oldPath)
		if len(old.tmpl) > 0 && !er.text {
			stop("templates in the old file can renumber when v1 reads it again")
		}
		t = s.trackFile(old)
		cfg = old.data
	}
	s.movedOld, s.movedTrack = old, t
	if s.gone {
		return nil
	}
	if s.changing {
		s.takeOut(a, cfg, plainID)
	}
	for _, sec := range s.origins() {
		block := pget(cfg, sec)
		oldRouters := pget(block, "routers")
		var oldRouter *Dict
		if oldRouters.Has(plainID) {
			oldRouter = pget(oldRouters, plainID)
		}
		oldSvc := settings.PyStrip(strictText(pgetAny(oldRouter, "service")))
		if oldRouters.Has(plainID) {
			del(oldRouters, plainID)
		}
		if oldSvc != "" && serviceRef != "" && !er.sharedMw(cfg, oldSvc, plainID, nil, true) {
			s.left = oldSvc
		}
		if oldSvc != "" && block.Has("services") && serviceRef == "" {
			services := pget(block, "services")
			if services.Has(oldSvc) && !er.sharedMw(cfg, oldSvc, plainID, nil, oldSvc != serviceName) &&
				(sec == a.protocol && oldSvc == serviceName || !s.neededElsewhere(a, cfg, sec, oldSvc)) {
				del(services, oldSvc)
			}
		}
	}
	tpName := plainID + "-transport"
	s.dropMovedTransport(a, cfg, "http", s.ledgerKey("tp::"+tpName), tpName)
	s.dropMovedTransport(a, cfg, "tcp", s.ledgerKey("tcptp::"+tpName), tpName)
	if hdrPresent {
		s.dropHeaders(a, cfg, plainID+"-headers")
	}
	if old != nil {
		for _, sec := range s.origins() {
			er.carry(old, []string{sec, "routers", plainID}, s.target, []string{a.protocol, "routers", a.svcName})
		}
	}
	return nil
}

func (s *saveRun) ledgerKey(key string) string {
	if s.agentID != "" {
		return "agent_" + s.agentID + "::" + key
	}
	return key
}

func (s *saveRun) marked(res *EditResult) *EditResult {
	res.LogMark, res.HasMark = s.mark, s.hasMark
	return res
}

func (s *saveRun) fail(status int, msg string) *EditResult {
	return s.marked(s.er.refused(status, msg))
}

func Save(env *EditEnv, in SaveInput) (*EditResult, error) {
	f := form{in.Form}
	return env.attempt(func(er *editRun) *EditResult {
		if !er.text {
			checkFormText(in.Form)
		}
		return (&saveRun{er: er, in: in, f: f}).run()
	}, f.get("originalId", ""), f.get("serviceRef", ""), f.get("cloneOf", ""), settings.PyStrip(f.get("serviceName", "")))
}

func settingList(m yamlrt.Map, key string) []any {
	v, ok := m.Get(key)
	if !ok {
		stop("setting missing")
	}
	l, isList := v.([]any)
	if !isList {
		stop("setting is not a list")
	}
	return l
}

func settingText(m yamlrt.Map, key string) string {
	v, ok := m.Get(key)
	if !ok {
		stop("setting missing")
	}
	t, isText := v.(string)
	if !isText {
		stop("setting is not text")
	}
	return t
}

func splitEPs(s string) []any {
	out := []any{}
	for _, ep := range strings.Split(s, ",") {
		if t := settings.PyStrip(ep); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func idx(l []string, i int) string {
	if len(l) > i {
		return l[i]
	}
	return ""
}

func (s *saveRun) run() *EditResult {
	er, f := s.er, s.f
	for _, k := range []string{"managed_middlewares", "disabled_routes"} {
		if v, has := s.in.Settings.Get(k); has {
			if _, isMap := v.(yamlrt.Map); !isMap {
				stop("settings map is not a map")
			}
		}
	}
	domains := settingList(s.in.Settings, "domains")
	domain0 := ""
	if len(domains) > 0 {
		text, ok := domains[0].(string)
		if !ok {
			stop("domain is not text")
		}
		domain0 = text
	}
	svcName := settings.PyStrip(f.get("serviceName", ""))
	subdomain := settings.PyStrip(f.get("subdomain", ""))
	domain := settings.PyStrip(f.get("domain", domain0))
	middlewaresIn := settings.PyStrip(f.get("middlewares", ""))
	protoRaw := settings.PyStrip(f.get("protocol", "http"))
	protocol := pyurl.PyLower(protoRaw)
	isEdit := f.get("isEdit", "") == "true"
	originalID := f.get("originalId", "")
	httpRule := settings.PyStrip(f.get("httpRule", ""))
	schemeRaw := settings.PyStrip(f.get("scheme", "http"))
	scheme := pyurl.PyLower(schemeRaw)
	passHost := f.get("passHostHeader", "") == "true"
	allEPs := f.list("entryPoints")
	httpEPs := splitEPs("https")
	if len(allEPs) > 0 {
		httpEPs = splitEPs(allEPs[0])
	}
	if len(httpEPs) == 0 {
		httpEPs = []any{"https"}
	}
	allIPs, allPorts := f.list("targetIp"), f.list("targetPort")
	var targetIP, targetPort string
	switch protocol {
	case "tcp":
		targetIP, targetPort = settings.PyStrip(idx(allIPs, 1)), settings.PyStrip(idx(allPorts, 1))
	case "udp":
		targetIP, targetPort = settings.PyStrip(idx(allIPs, 2)), settings.PyStrip(idx(allPorts, 2))
	default:
		targetIP, targetPort = settings.PyStrip(idx(allIPs, 0)), settings.PyStrip(idx(allPorts, 0))
	}
	var resolvers []string
	for _, r := range strings.Split(settingText(s.in.Settings, "cert_resolver"), ",") {
		if t := settings.PyStrip(r); t != "" {
			resolvers = append(resolvers, t)
		}
	}
	certRaw := settings.PyStrip(idx(f.list("certResolver"), 0))
	noTLS := certRaw == "__disabled__"
	certResolver := certRaw
	switch {
	case certRaw == "__none__" || certRaw == "none" || certRaw == "__disabled__":
		certResolver = ""
	case certRaw == "" && len(resolvers) > 0:
		certResolver = resolvers[0]
	}
	configFileRaw := settings.PyStrip(f.get("configFile", ""))
	s.rawAgentID = settings.PyStrip(f.get("agent_id", ""))
	if s.in.Agent != nil {
		if s.in.Agent.ID != s.rawAgentID || s.rawAgentID == "" {
			stop("agent id out of step")
		}
		s.agentID = s.rawAgentID
	}
	var targetPath string
	if s.agentID != "" {
	} else if configFileRaw == "" {
		targetPath = er.configPath()
	} else if targetPath = er.r.resolve(configFileRaw); targetPath == "" {
		targetPath = er.configPath()
	}
	cfgFilename := configFileRaw
	if cfgFilename == "" {
		cfgFilename = "dynamic.yml"
	}
	if svcName == "" {
		return s.fail(400, er.msg("Service name is required"))
	}
	if m := er.nameError(svcName); m != "" {
		return s.fail(400, m)
	}
	if protocol != "http" && protocol != "tcp" && protocol != "udp" {
		return s.fail(400, er.msg("Invalid protocol"))
	}
	backendsField := map[string]string{"http": "backendsJsonHttp", "tcp": "backendsJsonTcp", "udp": "backendsJsonUdp"}[protocol]
	be := s.er.parseBackends(f.get(backendsField, ""))
	hasBackends := be != nil && jsonTruthy(mapGetAny(be, "servers"))
	serviceRef := settings.PyStrip(f.get("serviceRef", ""))
	refPosted := f.has("serviceRef")
	if refPosted && serviceRef == "" {
		return s.fail(400, er.msg("Select a service to reference, or switch the backend to Manual."))
	}
	s.sentOrigin = settings.PyStrip(f.get("originalConfigFile", ""))
	if file, name := splitID(originalID); settings.PyStrip(file) == "" {
		originalID = name
	}
	if isEdit && originalID != "" && !strings.Contains(originalID, "::") {
		id, res := s.bareOrigin(originalID, s.sentOrigin, protocol)
		if res != nil {
			return res
		}
		originalID = id
	}
	oldDKey := originalID
	if s.agentID != "" {
		oldDKey = "agent_" + s.agentID + "::" + originalID
	}
	var snapshot *Dict
	if isEdit && originalID != "" {
		if v, ok := er.disabled.GetOr(oldDKey, nil).(*Dict); ok {
			snapshot = deepCopyDict(v)
		}
	}
	picked := saveArgs{isEdit: isEdit, originalID: originalID, protocol: protocol, targetPath: targetPath, cfgFilename: cfgFilename,
		oldDKey: oldDKey, snapshot: snapshot, sentFile: configFileRaw}
	if res := s.pickOrigin(&picked); res != nil {
		return res
	}
	snapshot, targetPath, cfgFilename = picked.snapshot, picked.targetPath, picked.cfgFilename
	compName := settings.PyStrip(f.get("originalName", ""))
	if compName == "" {
		compName = svcName
	}
	existingComposite := !s.changing && s.resolvesToComposite(compName) || !s.changing && (snapshot != nil && compositeType(snapshot.GetOr("service", nil)) != "")
	index := map[string]int64{"http": 0, "tcp": 1, "udp": 2}[protocol]
	if targetIP == "" && !hasBackends && serviceRef == "" && !existingComposite {
		return s.fail(400, er.msg("A backend host is required for %(protocol)s routes. Send targetIp (repeated per protocol, index %(index)s) or %(field)s.",
			p("protocol", strings.ToUpper(protocol)), p("index", index), p("field", backendsField)))
	}
	if protocol != "http" && !hasBackends && targetPort == "" && serviceRef == "" {
		split := false
		if i := strings.LastIndexByte(targetIP, ':'); i >= 0 {
			host, tail := targetIP[:i], plainDigits(targetIP[i+1:])
			if asciiDigits(tail) && (!strings.Contains(host, ":") || strings.HasSuffix(host, "]")) {
				targetIP, targetPort, split = host, tail, true
			}
		}
		if !split {
			return s.fail(400, er.msg("A backend port is required for %(protocol)s routes. Send targetPort (repeated per protocol, index %(index)s) or %(field)s.",
				p("protocol", strings.ToUpper(protocol)), p("index", index), p("field", backendsField)))
		}
	}
	var tcpEPs []any
	if len(allEPs) > 1 {
		tcpEPs = splitEPs(allEPs[1])
	}
	var mwsTCP *string
	if f.has("middlewaresTcp") {
		v := f.get("middlewaresTcp", "")
		mwsTCP = &v
	}
	tcpCertRaw := settings.PyStrip(idx(f.list("certResolver"), 1))
	tcpCert := tcpCertRaw
	switch {
	case tcpCertRaw == "__none__" || tcpCertRaw == "none" || tcpCertRaw == "__disabled__":
		tcpCert = ""
	case tcpCertRaw == "" && len(resolvers) > 0:
		tcpCert = resolvers[0]
	}
	return s.route(saveArgs{protocol: protocol, svcName: svcName, subdomain: subdomain, domain: domain, middlewaresIn: middlewaresIn,
		isEdit: isEdit, originalID: originalID, httpRule: httpRule, scheme: scheme, passHost: passHost, httpEPs: httpEPs,
		targetIP: targetIP, targetPort: targetPort, noTLS: noTLS, certResolver: certResolver, targetPath: targetPath,
		cfgFilename: cfgFilename, serviceRef: serviceRef, refPosted: refPosted, oldDKey: oldDKey, snapshot: snapshot, sentFile: configFileRaw,
		tcpRule: settings.PyStrip(f.get("tcpRule", "")), tcpEPs: tcpEPs, useTLS: f.get("useTls", "") == "true",
		passthrough: f.get("tlsPassthrough", "") == "true", mwsTCP: mwsTCP, tcpCertResolver: tcpCert})
}

type saveArgs struct {
	protocol, svcName, subdomain, domain, middlewaresIn, originalID, httpRule, scheme string
	targetIP, targetPort, certResolver, targetPath, cfgFilename, serviceRef           string
	oldDKey, tcpRule, tcpCertResolver, sentFile                                       string
	snapshot                                                                          *Dict
	isEdit, passHost, noTLS, refPosted, useTLS, passthrough                           bool
	httpEPs, tcpEPs                                                                   []any
	mwsTCP                                                                            *string
}

func (er *editRun) resolvesToComposite(name string) bool {
	if name == "" {
		return false
	}
	for _, path := range er.r.env.Paths {
		if compositeIn(er.file(path).data, name) {
			return true
		}
	}
	return false
}

func compositeIn(cfg *Dict, name string) bool {
	for _, sec := range protos {
		block := orDictGet(cfg, sec)
		rv := orDictGet(block, "routers")
		router, ok := rv.GetOr(name, nil).(*Dict)
		if rv == nil || !ok {
			continue
		}
		svc := beforeAt(pyStrValue(orNone(router.GetOr("service", nil))))
		services := orDictGet(block, "services")
		if services == nil {
			continue
		}
		if compositeType(services.GetOr(svc, nil)) != "" {
			return true
		}
	}
	return false
}

func orNone(v any) any {
	if !truthy(v) {
		return ""
	}
	return v
}

func (s *saveRun) routeNameTaken(name, protocol, skip string) bool {
	er := s.er
	var configs []any
	if s.agentID != "" {
		all := s.last
		if all == nil || !s.reuse {
			all = s.agentAll()
		}
		s.unseen = all.unseen
		for _, k := range all.names {
			configs = append(configs, all.files[k].data)
		}
	} else {
		paths := er.r.env.Paths
		if s.extra != "" {
			paths = append(append([]string{}, paths...), s.extra)
		}
		for _, path := range paths {
			configs = append(configs, er.file(path).data)
		}
	}
	for _, c := range configs {
		cfg, isDict := c.(*Dict)
		if !isDict {
			continue
		}
		block := orDictGet(cfg, protocol)
		if rd, ok := block.GetOr("routers", nil).(*Dict); ok && rd.Has(name) {
			return true
		}
	}
	prefix := "agent_" + s.agentID + "::"
	for _, key := range er.disabled.Keys {
		snap, ok := er.disabled.M[key].(*Dict)
		if key == skip || !ok {
			continue
		}
		if s.agentID != "" {
			if !strings.HasPrefix(key, prefix) {
				continue
			}
			key = key[len(prefix):]
		} else if strings.HasPrefix(key, "agent_") {
			if localAgentNamed(key, name) {
				return true
			}
			continue
		}
		rname := key
		if _, after, found := strings.Cut(key, "::"); found {
			rname = after
		}
		sp := snap.GetOr("protocol", "http")
		proto := "udp"
		if equalsText(sp, "http") || equalsText(sp, "tcp") {
			proto = sp.(string)
		}
		if rname == name && proto == protocol {
			return true
		}
	}
	return false
}

func (er *editRun) sharedMw(cfg *Dict, svcName any, exclude string, others func(func(*Dict) bool) bool, mw bool) bool {
	target := svcKey(svcName)
	er.plainName(target)
	if er.usedIn(cfg, target, exclude, mw) {
		return true
	}
	if er.inDisabledSnapshots(target, exclude) {
		return true
	}
	if others == nil {
		return false
	}
	return others(func(o *Dict) bool { return er.usedIn(o, target, "", mw) })
}

func localAgentKey(key string) bool {
	cf, _, found := strings.Cut(key, "::")
	return !found || strings.HasSuffix(cf, ".yml") || strings.HasSuffix(cf, ".yaml")
}

func localAgentNamed(key, name string) bool {
	rname := key
	if _, after, found := strings.Cut(key, "::"); found {
		rname = after
	}
	return rname == name && localAgentKey(key)
}

func (l *ledgerMap) set(key string, v yamlrt.Map) {
	for i := range l.m {
		if l.m[i].Key == key {
			l.m[i].Value = v
			return
		}
	}
	l.m = append(l.m, yamlrt.Item{Key: key, Value: v})
}

type trackEdit struct{ d *Dict }

func (t trackEdit) root() *Dict { return t.d }

func (t trackEdit) del(d *Dict, path []string, key string) { del(d, key) }

func (s *saveRun) route(a saveArgs) *EditResult {
	er, f := s.er, s.f
	s.ledger = &ledgerMap{m: copyMap(er.env.Ledger)}
	routerName := a.svcName
	serviceName := a.svcName + "-service"
	var file *rawFile
	var t *tracked
	var config *Dict
	agentReal := func(name string) string { return name }
	if s.agentID != "" {
		all := s.agentAll()
		agentReal = all.realName
		a.cfgFilename = agentReal(a.cfgFilename)
		if slices.Contains(all.unseen, a.cfgFilename) {
			return er.nameUnchecked(a.cfgFilename, routerName)
		}
		file = all.target(a.cfgFilename)
		if msg := er.agentProblem(file); msg != "" {
			return s.fail(409, msg)
		}
		t = s.trackFile(file)
		config = file.data
	} else {
		inPaths := false
		for _, p := range er.r.env.Paths {
			if p == a.targetPath {
				inPaths = true
			}
		}
		s.extra = ""
		if !inPaths {
			s.extra = a.targetPath
		}
		file = er.file(a.targetPath)
		s.backup = a.targetPath
		if held := er.r.env.Held; held != nil {
			s.mark, s.hasMark = held(), true
		}
		t = s.trackFile(file)
		config = file.data
	}

	s.target = file
	er.rest = func(found func(*Dict) bool) bool { return s.anywhere(a, found) }
	plainID, origCF := a.originalID, a.cfgFilename
	if before, after, found := strings.Cut(a.originalID, "::"); found {
		origCF, plainID = before, after
		if s.agentID != "" {
			origCF = s.agentFrom(before)
		}
	} else if s.from != "" {
		if origCF = s.from; s.agentID == "" {
			origCF = er.r.label(s.from)
		}
	}
	if s.agentID == "" && origCF != a.cfgFilename {
		if old := orText(s.originPath, s.resolveQuietly(origCF)); old != "" && er.r.realpath(old) == er.r.realpath(a.targetPath) {
			origCF = a.cfgFilename
		}
	}
	skip := ""
	if a.isEdit && (a.snapshot != nil || s.origin == "") {
		skip = a.oldDKey
	}
	renaming := !(a.isEdit && plainID != "") || plainID != routerName
	moving := a.isEdit && plainID != "" && origCF != a.cfgFilename
	newID := s.newID(a, routerName)
	inTheWay := s.origin != "" && a.snapshot != nil && (slices.Contains(typesOf(plainID, config), s.origin) ||
		newID != a.oldDKey && er.disabled.Has(newID)) ||
		moving && !s.unlisted && (slices.Contains(typesOf(routerName, config), a.protocol) || newID != a.oldDKey && er.savedType(newID) == a.protocol)
	if inTheWay {
		return er.refused(409, er.msg("A route named %(name)s already exists", p("name", routerName)))
	}
	s.reuse = s.gone && !renaming && !s.changing
	if (renaming || s.changing || s.gone) && s.routeNameTaken(routerName, a.protocol, skip) {
		return s.fail(409, er.msg("A route named %(name)s already exists", p("name", routerName)))
	}
	if (renaming || s.changing || s.gone) && len(s.unseen) > 0 {
		return er.nameUnchecked(s.unseen[0], routerName)
	}
	var seeded *seedInfo
	if a.snapshot != nil {
		seeded = s.seedDisabled(config, a.snapshot, plainID)
	}
	hdrName := routerName + "-headers"
	hdrKey := s.ledgerKey(hdrName)
	isHTTP := a.protocol == "http"
	hdrPresent := isHTTP && f.get("headersPresetPresent", "") == "true"
	hdrOn := hdrPresent && f.get("headersPresetEnabled", "") == "true"
	hdrCustom := f.get("headersPresetCustom", "") == "true"
	streamPresent := isHTTP && f.get("streamingPresetPresent", "") == "true"
	streamOn := streamPresent && f.get("streamingPresetEnabled", "") == "true"
	if hdrOn {
		existing := pget(pget(config, "http"), "middlewares")
		if v, ok := existing.Get(hdrName); ok && v != nil {
			if !s.ledger.has(hdrKey) || (a.isEdit && origCF != a.cfgFilename) {
				return s.fail(409, er.msg("A middleware named '%(name)s' already exists and wasn't created by the route presets. Rename or remove it first, then re-save.", p("name", hdrName)))
			}
		}
	}
	var prevDomains []any
	var prevDomainNodes *Dict
	keptOpen := false
	prevTCP := tcpPrev{tls: NewDict()}
	serviceRef := a.serviceRef
	prevSrc := config
	if a.isEdit && plainID != "" {
		if moving && a.snapshot == nil {
			prevSrc = NewDict()
			if s.agentID != "" {
				prevSrc = s.agentSource(origCF)
			} else if pp := s.fromPath(origCF); pp != "" {
				prevSrc = s.sourceFile(pp).data
			}
		}
		tcpRouter := pget(pget(pget(prevSrc, "tcp"), "routers"), plainID)
		prevTCP.mws, prevTCP.mwsNode = tcpRouter.GetOr("middlewares", nil), tcpRouter.srcOf("middlewares")
		hr := pget(pget(prevSrc, "http"), "routers")
		var hrouter *Dict
		if hr.Has(plainID) {
			hrouter = pget(hr, plainID)
		}
		tlsv := asDict(pgetAny(hrouter, "tls"))
		if dl, ok := tlsv.GetOr("domains", nil).([]any); ok {
			prevDomains = dl
			prevDomainNodes = tlsv
		}
		before := tlsv
		if a.snapshot != nil {
			before = asDict(asDict(a.snapshot.GetOr("router", nil)).GetOr("tls", nil))
		}
		keptOpen = !f.has("tlsOptionsProfile") && svcRef{in: before, key: "options"}.names(OpenProfile)
		prevTCP.tls = asDict(pgetAny(tcpRouter, "tls"))
		for _, sec := range s.origins() {
			router, ok := pget(pget(prevSrc, sec), "routers").GetOr(plainID, nil).(*Dict)
			if !ok {
				continue
			}
			prevSvc := settings.PyStrip(beforeAtAll(strictText(router.GetOr("service", nil))))
			if prevSvc != "" && pget(pget(prevSrc, sec), "services").Has(prevSvc) {
				serviceName = prevSvc
			}
			break
		}
	}
	taken := func(service string) *EditResult {
		if !moving && (s.origin == "" || s.origin == a.protocol) || s.changing || !s.serviceTaken(a, seeded, prevSrc, service, plainID) {
			return nil
		}
		return er.refused(409, er.msg("A service named '%(name)s' already exists", p("name", service)))
	}
	if seeded != nil && serviceRef == "" && asDict(a.snapshot.GetOr("service", nil)).Len() > 0 {
		if res := taken(serviceName); res != nil {
			return res
		}
	}
	if s.changing {
		serviceName = s.freeService(a, a.protocol, serviceName, a.svcName)
	}
	if clone := settings.PyStrip(f.get("cloneOf", "")); clone != "" && !a.isEdit {
		tlsv := s.cloneSourceTLS(clone, a.protocol, file, config, a.cfgFilename, settings.PyStrip(f.get("cloneOfFile", "")))
		switch a.protocol {
		case "tcp":
			prevTCP.tls = tlsv
		case "http":
			prevDomains, prevDomainNodes = nil, nil
			if dl, ok := tlsv.GetOr("domains", nil).([]any); ok {
				prevDomains = dl
				prevDomainNodes = tlsv
			}
		}
	}
	detach := f.get("detachServiceRef", "") == "true"
	if serviceRef == "" && a.isEdit && plainID != "" && !s.changing {
		for _, sec := range s.origins() {
			router, ok := pget(pget(prevSrc, sec), "routers").GetOr(plainID, nil).(*Dict)
			if !ok {
				continue
			}
			prevRef := settings.PyStrip(strictText(router.GetOr("service", nil)))
			_, provider, _ := strings.Cut(prevRef, "@")
			if detach && sec == a.protocol && provider != "" && provider != "file" {
				serviceName = a.svcName + "-service"
				break
			}
			if prevRef != "" && prevRef != plainID+"-service" {
				inSvcs := orDictGet(pget(prevSrc, sec), "services").Has(svcKey(prevRef))
				er.within, er.server = sec, &s.agentID
				if !inSvcs || er.sharedMw(prevSrc, prevRef, plainID, nil, false) {
					serviceRef = prevRef
				}
				er.within, er.server = "", nil
			}
			break
		}
	}
	if serviceRef != "" {
		if a.refPosted && !strings.Contains(serviceRef, "@") {
			found := false
			for _, c := range s.allConfigs() {
				if orDictGet(orDictGet(c, a.protocol), "services").Has(serviceRef) {
					found = true
					break
				}
			}
			if !found && a.snapshot != nil && orDictGet(orDictGet(config, a.protocol), "services").Has(serviceRef) {
				found = true
			}
			if !found {
				return s.fail(400, er.msg("Service '%(service)s' does not exist for %(protocol)s routes.", p("service", serviceRef), p("protocol", strings.ToUpper(a.protocol))))
			}
		}
		serviceName = serviceRef
	} else if seeded == nil {
		if res := taken(serviceName); res != nil {
			return res
		}
	}
	if moving {
		if res := s.moveOut(a, plainID, origCF, serviceRef, serviceName, hdrPresent); res != nil {
			return res
		}
	}
	if s.changing && !moving {
		s.takeOut(a, config, plainID)
	}
	if a.isEdit && plainID != "" && !s.changing && !s.gone && (!moving || !renaming && s.origin == a.protocol || s.unlisted || a.snapshot != nil || s.origin == "") {
		others := s.others(a)
		for _, sec := range s.origins() {
			block := pget(config, sec)
			oldRouters := pget(block, "routers")
			var oldRouter *Dict
			if oldRouters.Has(plainID) {
				oldRouter = pget(oldRouters, plainID)
			}
			oldSvc := settings.PyStrip(strictText(pgetAny(oldRouter, "service")))
			if plainID != routerName && oldRouters.Has(plainID) {
				del(oldRouters, plainID)
			}
			if oldSvc != "" && oldSvc != serviceName && block.Has("services") {
				services := pget(block, "services")
				if services.Has(oldSvc) && !er.sharedMw(config, oldSvc, plainID, others, true) {
					tcpLink := ""
					if sec == "tcp" {
						tcpLink = pyStrValue(orNone(asDict(asDict(services.M[oldSvc]).GetOr("loadBalancer", nil)).GetOr("serversTransport", nil)))
					}
					del(services, oldSvc)
					if tcpLink != "" && er.dropOwnedTCPTransport(trackEdit{config}, tcpLink, s.ledger, s.agentID) {
						s.ledgerChg = true
					}
				}
			}
		}
		if hdrPresent && plainID != routerName {
			s.dropHeaders(a, config, plainID+"-headers")
		}
	}

	s.service = serviceName
	switch a.protocol {
	case "tcp":
		if res := s.tcpRoute(a, config, routerName, serviceName, serviceRef, prevTCP); res != nil {
			return res
		}
	case "udp":
		s.udpRoute(a, config, routerName, serviceName, serviceRef)
	default:
		rule := a.httpRule
		if rule == "" {
			selected := f.list("domains")
			if len(selected) == 0 {
				selected = []string{a.domain}
			}
			if !strings.Contains(a.subdomain, ".") && slices.Contains(selected, "") {
				return s.fail(400, er.msg(noDomain))
			}
			switch {
			case a.subdomain != "" && strings.Contains(a.subdomain, "."):
				rule = "Host(`" + a.subdomain + "`)"
			case a.subdomain != "":
				hosts := make([]string, len(selected))
				for i, d := range selected {
					hosts[i] = "Host(`" + a.subdomain + "." + d + "`)"
				}
				rule = strings.Join(hosts, " || ")
			default:
				hosts := make([]string, len(selected))
				for i, d := range selected {
					hosts[i] = "Host(`" + d + "`)"
				}
				rule = strings.Join(hosts, " || ")
			}
		}
		var targetURL string
		switch {
		case strings.HasPrefix(a.targetIP, "http://") || strings.HasPrefix(a.targetIP, "https://"):
			targetURL = a.targetIP
		case a.targetPort != "":
			targetURL = a.scheme + "://" + a.targetIP + ":" + a.targetPort
		default:
			targetURL = a.scheme + "://" + a.targetIP
		}
		var mws []any
		if a.middlewaresIn != "" {
			for _, m := range strings.Split(a.middlewaresIn, ",") {
				mws = append(mws, settings.PyStrip(m))
			}
		}
		insecure := f.get("insecureSkipVerify", "") == "true"
		sniPosted := f.has("backendServerName")
		sni := settings.PyStrip(f.get("backendServerName", ""))
		if sni != "" && !sniOK(sni) {
			return s.fail(400, er.msg("Backend server name must be a hostname, got %(value)s", p("value", settings.PyRepr(sni))))
		}
		f38, f38msg := s.route38()
		var ftls *Dict
		if f38msg == "" {
			tpName := a.svcName + "-transport"
			tpKey := s.ledgerKey("tp::" + tpName)
			old := asDict(asDict(pgetAny(config, "http")).GetOr("serversTransports", nil)).GetOr(tpName, nil)
			var bad *tlsInvalid
			ftls, bad = parseTransportTLS(f)
			if bad == nil {
				if od, ok := old.(*Dict); ok && s.ledger.has(tpKey) {
					bad = checkTLSAgainst(od, ftls)
				}
			}
			if bad != nil {
				f38msg = s.tlsMessage(bad)
			}
		}
		if f38msg != "" {
			return s.fail(400, f38msg)
		}
		httpBlock := s.setdefault(config, "http")
		routers := s.setdefault(httpBlock, "routers")
		services := s.setdefault(httpBlock, "services")
		if hdrPresent {
			if hdrOn || s.ledger.has(hdrKey) {
				kept := []any{}
				for _, m := range mws {
					if m != hdrName {
						kept = append(kept, m)
					}
				}
				mws = kept
			}
			if hdrOn && !hdrCustom {
				put(s.setdefault(httpBlock, "middlewares"), hdrName, buildHeaders(headersToggles(f)))
			}
			nowV, nowOK := pget(pget(config, "http"), "middlewares").Get(hdrName)
			hdrNow := nowOK && nowV != nil
			if hdrOn && hdrNow {
				mws = append(mws, hdrName)
				if !s.ledger.has(hdrKey) {
					s.ledger.set(hdrKey, yamlrt.Map{{Key: "kind", Value: "route-headers"}, {Key: "route", Value: routerName}})
					s.ledgerChg = true
				}
			} else if s.ledger.has(hdrKey) && !s.keepsHeaders(a, hdrName) {
				sec := pget(pget(config, "http"), "middlewares")
				popKey(sec, hdrName)
				if sec.Len() == 0 && httpBlock.Has("middlewares") {
					del(httpBlock, "middlewares")
				}
				s.ledger.pop(hdrKey)
				s.ledgerChg = true
			}
		}
		r := NewDict()
		r.Set("rule", rule)
		r.Set("entryPoints", a.httpEPs)
		r.Set("service", serviceName)
		if len(mws) > 0 {
			r.Set("middlewares", mws)
		}
		var router38 []string
		if f38.Has("router") {
			router38 = []string{"respondingTimeouts"}
		}
		if rt := f38.GetOr("router", nil); truthy(rt) {
			r.Set("respondingTimeouts", rt)
		}
		if !a.noTLS {
			tlsEntry := NewDict()
			if a.certResolver != "" {
				tlsEntry.Set("certResolver", a.certResolver)
			}
			tlsMain := settings.PyStrip(f.get("tlsWildcardMain", ""))
			var sans []any
			for _, line := range pySplitLines(f.get("tlsWildcardSans", "")) {
				if t := settings.PyStrip(line); t != "" {
					sans = append(sans, t)
				}
			}
			if tlsMain != "" {
				entry := NewDict()
				entry.Set("main", tlsMain)
				if len(sans) > 0 {
					entry.Set("sans", sans)
				}
				list := []any{entry}
				for i, d := range prevDomains {
					if i == 0 {
						continue
					}
					if dd, ok := d.(*Dict); ok && equalsAny(dd.GetOr("main", nil), tlsMain) {
						continue
					}
					var src = prevDomainNodes.srcElem("domains", i)
					cv, _ := deepCopyValue(d, src)
					if _, isDict := cv.(*Dict); !isDict && cv != nil {
						stop("scalar domain entry")
					}
					list = append(list, cv)
				}
				tlsEntry.Set("domains", list)
			}
			if prof := settings.PyStrip(f.get("tlsOptionsProfile", "")); prof != "" {
				tlsEntry.Set("options", prof)
			} else if keptOpen {
				tlsEntry.Set("options", OpenProfile)
			}
			r.Set("tls", tlsEntry)
		}
		if serviceRef != "" {
			mergeRouter(routers, routerName, r, append([]string{"rule", "entryPoints", "service", "middlewares", "tls"}, router38...))
			if er.dropOwnedTransport(trackEdit{config}, "", s.ledger, s.agentID, a.svcName+"-transport") {
				s.ledgerChg = true
			}
		} else {
			be := s.er.parseBackends(f.get("backendsJsonHttp", ""))
			compPosted := false
			compType := "weighted"
			if be != nil {
				_, compPosted = be.m.Get("children")
				compType = settings.PyStrip(jsonTextOr(mapGetAny(be, "compositeType"), "weighted"))
			}
			var children []compChild
			if compPosted {
				children = normaliseChildren(mapGetAny(be, "children"))
				if compType == "failover" && len(children) > 2 {
					return s.fail(400, er.msg("Failover takes two backends: the one that serves and the one that takes over"))
				}
			}
			managed := false
			var lb *Dict
			if be != nil {
				servers := backendServers(mapGetAny(be, "servers"), "url", a.scheme)
				if len(servers) > 0 {
					managed = true
					lb = NewDict()
					lb.Set("servers", servers)
				}
			}
			if lb == nil {
				srv := NewDict()
				srv.Set("url", targetURL)
				lb = NewDict()
				lb.Set("servers", []any{srv})
			}
			if !a.passHost && !streamOn {
				lb.Set("passHostHeader", false)
			}
			if managed {
				if st := stickyBlock(mapGetAny(be, "sticky")); st != nil {
					lb.Set("sticky", st)
				}
				if hc := healthcheckBlock(mapGetAny(be, "healthCheck")); hc.Len() > 0 {
					lb.Set("healthCheck", hc)
				}
				if prio, ok := cleanPriority(mapGetAny(be, "priority")); ok {
					r.Set("priority", prio)
				}
			}
			tpName := a.svcName + "-transport"
			prevLink := ""
			if sv, ok := services.Get(serviceName); ok {
				prevLink = transportLink(sv)
			}
			tpKey := s.ledgerKey("tp::" + tpName)
			existingTPs := pget(httpBlock, "serversTransports")
			var tpExisting *Dict
			if d, ok := existingTPs.GetOr(tpName, nil).(*Dict); ok {
				tpExisting = d
			}
			tpOurs := tpExisting == nil || s.ledger.has(tpKey)
			if !tpOurs {
				lb.Set("serversTransport", tpName)
			} else {
				tp := NewDict()
				if tpExisting != nil && tpExisting.Len() > 0 {
					tp = shallowCopy(tpExisting)
				}
				if insecure {
					put(tp, "insecureSkipVerify", true)
				} else {
					popKey(tp, "insecureSkipVerify")
				}
				if sniPosted {
					if sni != "" {
						put(tp, "serverName", sni)
					} else {
						popKey(tp, "serverName")
					}
				}
				if streamPresent {
					timeouts := withStreamingTimeouts(tp, streamOn)
					if timeouts.Len() > 0 {
						put(tp, "forwardingTimeouts", timeouts)
					} else {
						popKey(tp, "forwardingTimeouts")
					}
				}
				applyTransport38(tp, f38)
				applyTransportTLS(tp, ftls)
				if tp.Len() > 0 {
					put(s.setdefault(httpBlock, "serversTransports"), tpName, tp)
					lb.Set("serversTransport", tpName)
					if !s.ledger.has(tpKey) {
						s.ledger.set(tpKey, yamlrt.Map{{Key: "kind", Value: "route-transport"}, {Key: "route", Value: routerName}})
						s.ledgerChg = true
					}
				} else if existingTPs.Has(tpName) && !s.keepsTransport(a, "http", tpName) {
					del(existingTPs, tpName)
					if existingTPs.Len() == 0 && httpBlock.Has("serversTransports") {
						del(httpBlock, "serversTransports")
					}
					if s.ledger.has(tpKey) {
						s.ledger.pop(tpKey)
						s.ledgerChg = true
					}
				}
			}
			keys := []string{"rule", "entryPoints", "service", "middlewares", "tls"}
			if managed {
				keys = append(keys, "priority")
			}
			mergeRouter(routers, routerName, r, append(keys, router38...))
			if compPosted {
				if loop := findCycle(services, serviceName, children); loop != "" {
					if loop == serviceName {
						return s.fail(400, er.msg("%(name)s cannot use itself as a backend", p("name", serviceName)))
					}
					return s.fail(400, er.msg("%(loop)s already routes back to %(name)s, which would make a cycle Traefik cannot load",
						p("loop", loop), p("name", serviceName)))
				}
			}
			extra := NewDict()
			for _, k := range lb.Keys {
				if k != "servers" {
					extra.Set(k, lb.M[k])
				}
			}
			var cmp *compBuild
			if compPosted {
				cmp = buildComposite(routerName, compType, children, extra)
			}
			if cmp != nil {
				if !er.text && placedShared(services, cmp, extra) {
					stop("one map placed twice: ruamel writes an anchor")
				}
				mergeComposite(services, serviceName, cmp)
				prefixes := []string{routerName}
				if a.isEdit && plainID != "" && plainID != routerName && !s.gone && (!moving || s.unlisted) {
					prefixes = append(prefixes, plainID)
				}
				for _, prefix := range prefixes {
					s.dropChildren(services, prefix, cmp.owned, serviceName, prefix+"-service")
				}
				for _, it := range compositeLedger(serviceName, cmp, a.cfgFilename, s.rawAgentID) {
					s.ledger.set(it.Key, it.Value.(yamlrt.Map))
				}
				s.ledgerChg = true
			} else {
				if compPosted {
					s.dropChildren(services, routerName, nil, serviceName)
					if key := svcLedgerKey(serviceName, s.rawAgentID); s.ledger.has(key) {
						s.ledger.pop(key)
						s.ledgerChg = true
						if ex, ok := services.GetOr(serviceName, nil).(*Dict); ok {
							for _, stale := range append(append([]string{}, compositeTypes...), "highestRandomWeight") {
								popKey(ex, stale)
							}
						}
					}
				}
				mergeService(services, serviceName, lb, "url", tpName, managed)
				if prevLink != "" && prevLink != tpName && er.dropOwnedTransport(trackEdit{config}, "", s.ledger, s.agentID, prevLink) {
					s.ledgerChg = true
				}
			}
		}
	}
	s.dropReplaced(config)
	var disabledAfter yamlrt.Map
	if seeded != nil {
		cf := ""
		var tmpl map[string]string
		if s.agentID != "" {
			cf = a.cfgFilename
		} else {
			tmpl = file.tmpl
			if er.multi() {
				cf = er.r.label(a.targetPath)
			}
		}
		updated := s.takeDisabled(config, a.snapshot, seeded, a.protocol, routerName, serviceName, cf, s.others(a), tmpl)
		disabledAfter = copyMap(er.env.Disabled)
		if _, ok := disabledAfter.Get(a.oldDKey); ok {
			disabledAfter = delItem(disabledAfter, a.oldDKey)
		}
		newRid := s.newID(a, routerName)
		if old, ok := mapGet(er.env.Disabled, a.oldDKey, nil).(yamlrt.Map); ok {
			now := routeNames(newRid, updated)
			now["router"] = routerName
			was := routeNames(a.oldDKey, old)
			was["router"] = plainID
			updated = er.keptText(old, updated, namePairs(was, now))
		}
		disabledAfter = setItem(disabledAfter, newRid, updated)
	}
	var res *EditResult
	if s.agentID != "" {
		res = er.result()
		t.finish()
		res.AgentWrites = []AgentWrite{er.agentWrite(file)}
		if s.movedOld != nil {
			s.movedTrack.finish()
			res.AgentWrites = append(res.AgentWrites, er.agentWrite(s.movedOld))
		}
	} else {
		if file.unmapped {
			return s.fail(409, er.r.unreadableMsg(file.path))
		}
		if s.movedOld != nil && s.movedOld.unmapped {
			return s.fail(409, er.r.unreadableMsg(s.movedOld.path))
		}
		t.finish()
		er.save(file)
		if s.movedOld != nil {
			s.movedTrack.finish()
			er.save(s.movedOld)
			er.pending[len(er.pending)-1].noBackup = true
		}
		res = er.result()
	}
	if seeded != nil {
		res.DisabledAfter, res.SaveDisabled = disabledAfter, true
	}
	for i := range res.writes {
		if res.writes[i].path == a.targetPath && s.backup != "" {
			res.writes[i].noBackup = true
			res.backups = []string{s.backup}
		}
	}
	if s.ledgerChg {
		res.LedgerAfter = s.ledger.m
		res.SaveLedger = true
	}
	res.Saved = a.svcName
	res.Edited = a.isEdit
	msg := "Route %(name)s created"
	if a.isEdit {
		msg = "Route %(name)s updated"
	}
	res.Body = map[string]any{"ok": true, "message": er.msg(msg, p("name", a.svcName))}
	return s.marked(res)
}

func (s *saveRun) cloneSourceTLS(routeID, proto string, target *rawFile, targetCfg *Dict, cfgFilename, srcFile string) *Dict {
	er := s.er
	idFile, name := "", routeID
	if i := strings.LastIndex(routeID, "::"); i >= 0 {
		idFile, name = routeID[:i], routeID[i+2:]
	}
	key := routeID
	if s.agentID != "" {
		key = "agent_" + s.agentID + "::" + routeID
	}
	if snap, ok := er.disabled.GetOr(key, nil).(*Dict); ok && equalsAny(snap.GetOr("protocol", "http"), proto) {
		return asDict(asDict(snap.GetOr("router", nil)).GetOr("tls", nil))
	}
	routersOf := func(cfg *Dict) *Dict {
		return asDict(asDict(cfg.GetOr(proto, nil)).GetOr("routers", nil))
	}
	if idFile != "" {
		srcFile = idFile
	}
	var routers *Dict
	src := target
	if srcFile != "" && srcFile != cfgFilename {
		src = nil
		routers = NewDict()
		if s.agentID != "" {
			routers = routersOf(s.agentSource(srcFile))
		} else if path := s.sourcePath(srcFile); path != "" {
			src = s.sourceFile(path)
			routers = routersOf(src.data)
		}
	} else {
		routers = routersOf(targetCfg)
		if srcFile == "" && !routers.Has(name) {
			routers, src = NewDict(), nil
			if s.agentID != "" {
				all := s.agentAll()
				for _, k := range all.names {
					if r := routersOf(all.files[k].data); r.Has(name) {
						s.trackFile(all.files[k])
						routers = r
						break
					}
				}
			} else {
				for _, p := range s.sourcePaths() {
					f := s.sourceFile(p)
					if r := routersOf(f.data); r.Has(name) {
						routers, src = r, f
						break
					}
				}
			}
		}
	}
	tlsv := asDict(asDict(routers.GetOr(name, nil)).GetOr("tls", nil))
	if !er.text && src != nil && src != target && len(src.tmpl) > 0 {
		if dl, ok := tlsv.GetOr("domains", nil).([]any); ok && len(dl) > 1 && holdsPlaceholder(dl[1:]) {
			stop("template placeholders from another file")
		}
	}
	return tlsv
}

func holdsPlaceholder(v any) bool {
	switch x := v.(type) {
	case string:
		return strings.Contains(x, "__TM_")
	case []any:
		for _, e := range x {
			if holdsPlaceholder(e) {
				return true
			}
		}
	case *Dict:
		for _, k := range x.Keys {
			if strings.Contains(k, "__TM_") || holdsPlaceholder(x.M[k]) {
				return true
			}
		}
	}
	return false
}

func (s *saveRun) sourcePath(name string) string {
	return s.er.r.resolve(name)
}

func (s *saveRun) sourcePaths() []string {
	return s.er.r.env.Paths
}

func (s *saveRun) sourceFile(path string) *rawFile {
	f := s.er.file(path)
	s.trackFile(f)
	return f
}

func (d *Dict) srcElem(key string, i int) *yaml.Node {
	if d == nil || d.src == nil {
		return nil
	}
	n := d.src[key]
	if n == nil || i >= len(n.Content) {
		return nil
	}
	return n.Content[i]
}

func equalsAny(v any, s string) bool {
	x, ok := v.(string)
	return ok && x == s
}

func beforeAtAll(s string) string {
	if i := strings.IndexByte(s, '@'); i >= 0 {
		return s[:i]
	}
	return s
}

func (s *saveRun) setdefault(d *Dict, k string) *Dict {
	if v, ok := d.Get(k); ok {
		x, isDict := v.(*Dict)
		if !isDict {
			stop("setdefault on a value that is not a map")
		}
		return x
	}
	nd := NewDict()
	put(d, k, nd)
	return nd
}

func mergeRouter(section *Dict, name string, r *Dict, managed []string) {
	existing, ok := section.GetOr(name, nil).(*Dict)
	if !ok {
		put(section, name, r)
		return
	}
	for _, k := range managed {
		if v, has := r.Get(k); has {
			put(existing, k, v)
		} else if existing.Has(k) {
			del(existing, k)
		}
	}
}

func mergeHealthcheck(current any, hc *Dict) *Dict {
	cur, ok := current.(*Dict)
	if !ok {
		return hc
	}
	merged := shallowCopy(cur)
	for _, k := range []string{"path", "interval", "timeout"} {
		if v, has := hc.Get(k); has {
			put(merged, k, v)
		} else {
			popKey(merged, k)
		}
	}
	return merged
}

func mergeService(section *Dict, name string, lb *Dict, serverKey, tpName string, managed bool) {
	existing, isDict := section.GetOr(name, nil).(*Dict)
	var elb *Dict
	if isDict {
		elb, _ = existing.GetOr("loadBalancer", nil).(*Dict)
	}
	if elb == nil {
		if isDict && existing.Len() > 0 {
			return
		}
		nd := NewDict()
		nd.Set("loadBalancer", lb)
		put(section, name, nd)
		return
	}
	servers := elb.GetOr("servers", nil)
	newServers, _ := lb.GetOr("servers", nil).([]any)
	if newServers == nil {
		newServers = []any{}
	}
	sl, isList := servers.([]any)
	switch {
	case managed:
		put(elb, "servers", newServers)
	case isList && len(sl) > 0 && isDict0(sl) && len(newServers) > 0:
		put(sl[0].(*Dict), serverKey, newServers[0].(*Dict).M[serverKey])
	default:
		put(elb, "servers", newServers)
	}
	if managed {
		if v, ok := lb.Get("sticky"); ok {
			put(elb, "sticky", v)
		} else if elb.Has("sticky") {
			del(elb, "sticky")
		}
		if v, ok := lb.Get("healthCheck"); ok {
			put(elb, "healthCheck", mergeHealthcheck(elb.GetOr("healthCheck", nil), v.(*Dict)))
		} else if elb.Has("healthCheck") {
			del(elb, "healthCheck")
		}
	}
	if v, ok := lb.Get("passHostHeader"); ok {
		put(elb, "passHostHeader", v)
	} else if elb.Has("passHostHeader") {
		del(elb, "passHostHeader")
	}
	if v, ok := lb.Get("serversTransport"); ok {
		put(elb, "serversTransport", v)
	} else if equalsText(elb.GetOr("serversTransport", nil), tpName) {
		del(elb, "serversTransport")
	}
}

func isDict0(l []any) bool {
	_, ok := l[0].(*Dict)
	return ok
}

func transportLink(svc any) string {
	d, ok := svc.(*Dict)
	if !ok {
		return ""
	}
	lb, ok := d.GetOr("loadBalancer", nil).(*Dict)
	if !ok {
		return ""
	}
	return pyStrValue(orNone(lb.GetOr("serversTransport", nil)))
}

func withStreamingTimeouts(tp *Dict, on bool) *Dict {
	timeouts := NewDict()
	if cur, ok := tp.GetOr("forwardingTimeouts", nil).(*Dict); ok {
		timeouts = shallowCopy(cur)
	}
	if on {
		for _, kv := range streamingTimeouts {
			put(timeouts, kv[0], kv[1])
		}
	} else if isStreaming(timeouts) {
		for _, kv := range streamingTimeouts {
			del(timeouts, kv[0])
		}
	}
	return timeouts
}

func applyTransport38(tp *Dict, fields *Dict) {
	if b, ok := fields.Get("backend"); ok {
		timeouts := NewDict()
		if cur, ok := tp.GetOr("forwardingTimeouts", nil).(*Dict); ok {
			timeouts = shallowCopy(cur)
		}
		bd := b.(*Dict)
		for _, k := range []string{"readTimeout", "writeTimeout"} {
			if v, has := bd.Get(k); has {
				put(timeouts, k, v)
			} else {
				popKey(timeouts, k)
			}
		}
		if timeouts.Len() > 0 {
			put(tp, "forwardingTimeouts", timeouts)
		} else {
			popKey(tp, "forwardingTimeouts")
		}
	}
	if sans, ok := fields.Get("sans"); ok {
		if l := sans.([]any); len(l) > 0 {
			put(tp, "peerCertSANs", l)
		} else {
			popKey(tp, "peerCertSANs")
		}
	}
}

func headersToggles(f form) *Dict {
	perms := NewDict()
	for _, feat := range presetFeatures {
		v := f.get("hp_perm_"+feat, "")
		if v != "self" && v != "all" && v != "block" {
			v = "block"
		}
		perms.Set(feat, v)
	}
	t := NewDict()
	t.Set("perms", perms)
	t.Set("hsts", f.get("hp_hsts", "") == "true")
	t.Set("nosniff", f.get("hp_nosniff", "") == "true")
	t.Set("frameDeny", f.get("hp_frameDeny", "") == "true")
	t.Set("referrer", settings.PyStrip(f.get("hp_referrer", "")))
	return t
}

type seedInfo struct {
	proto, name, service string
	hadServices          map[string]map[string]bool
	hadRouter            bool
}

func snapText(v any) string {
	if v == nil {
		return ""
	}
	t, ok := v.(string)
	if !ok {
		stop("snapshot value is not text")
	}
	return t
}

func (s *saveRun) seedDisabled(config, snap *Dict, name string) *seedInfo {
	er := s.er
	proto := snapText(snap.GetOr("protocol", "http"))
	if proto != "http" && proto != "tcp" && proto != "udp" {
		stop("snapshot protocol v1 writes as a new top-level key")
	}
	router := snap.GetOr("router", nil)
	service := snap.GetOr("service", nil)
	svcName := ""
	rd, routerIsDict := router.(*Dict)
	if routerIsDict {
		svcName = svcKey(rd.GetOr("service", ""))
	}
	cf := snap.GetOr("configFile", "")
	svcCF := snap.GetOr("serviceConfigFile", cf)
	block := s.setdefault(config, proto)
	routers := s.setdefault(block, "routers")
	services := s.setdefault(block, "services")
	seeded := &seedInfo{proto: proto, name: name, service: svcName, hadServices: map[string]map[string]bool{}, hadRouter: routers.Has(name)}
	for _, p := range protos {
		set := map[string]bool{}
		if svcs := orDictGet(orDictGet(config, p), "services"); svcs != nil {
			for _, k := range svcs.Keys {
				set[k] = true
			}
		}
		seeded.hadServices[p] = set
	}
	if routerIsDict && !routers.Has(name) {
		put(routers, name, deepCopyDict(rd))
	}
	elsewhere := false
	if truthy(svcCF) && snapText(svcCF) != snapText(cf) && s.agentID == "" {
		other := NewDict()
		if path := er.r.resolve(snapText(svcCF)); path != "" {
			other = er.file(path).data
		}
		elsewhere = orDictGet(orDictGet(other, proto), "services").Has(svcName)
	}
	if sd, ok := service.(*Dict); ok && svcName != "" && sd.Len() > 0 && !elsewhere && !services.Has(svcName) {
		put(services, svcName, deepCopyDict(sd))
	}
	return seeded
}

func dictOf(v any) *Dict {
	if !truthy(v) {
		return NewDict()
	}
	d, ok := v.(*Dict)
	if !ok {
		stop("dict of a value that is not a map")
	}
	return shallowCopy(d)
}

func (s *saveRun) takeDisabled(config, snap *Dict, seeded *seedInfo, proto, name, serviceName, configFile string,
	others func(func(*Dict) bool) bool, tmpl map[string]string) yamlrt.Map {
	er := s.er
	key := svcKey(serviceName)
	section := orDictGet(config, proto)
	routers := orDictGet(section, "routers")
	router := NewDict()
	if routers.Has(name) {
		v := routers.M[name]
		if v == nil {
			stop("dict of None")
		}
		router = dictOf(v)
		del(routers, name)
	}
	services := orDictGet(section, "services")
	sameSvc := proto == seeded.proto && key == seeded.service
	service := dictOf(services.GetOr(key, nil))
	if services.Has(key) && (!seeded.hadServices[proto][key] || !er.shared(config, key, name, others)) {
		del(services, key)
	}
	oldSection := orDictGet(config, seeded.proto)
	if !seeded.hadRouter {
		popKey(orDictGet(oldSection, "routers"), seeded.name)
	}
	if !seeded.hadServices[seeded.proto][seeded.service] {
		popKey(orDictGet(oldSection, "services"), seeded.service)
	}
	oldCF := snap.GetOr("configFile", "")
	svcCF := snap.GetOr("serviceConfigFile", oldCF)
	if service.Len() == 0 && sameSvc {
		service = dictOf(snap.GetOr("service", nil))
	}
	storedSvcCF := configFile
	if sameSvc && snapText(svcCF) != snapText(oldCF) {
		storedSvcCF = snapText(svcCF)
	}
	return yamlrt.Map{{Key: "protocol", Value: proto}, {Key: "router", Value: snapshotValue(router, tmpl)},
		{Key: "service", Value: snapshotValue(service, tmpl)}, {Key: "configFile", Value: configFile},
		{Key: "serviceConfigFile", Value: storedSvcCF}}
}
