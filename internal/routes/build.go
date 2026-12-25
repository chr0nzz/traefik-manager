package routes

import (
	"sort"
	"strings"
	"sync"

	"github.com/chr0nzz/traefik-manager/internal/settings"
)

type Fetch func(path string) (any, error)

type Input struct {
	Files           []*Parsed
	Multi           bool
	DirSet          bool
	DisabledRoutes  *Dict
	Ledger          *Dict
	LedgerBroken    bool
	EntryPointMW    func() *Dict
	Fetch           Fetch
	IncludeExternal bool
	IncludeInternal bool
	LiveTLS         bool
	AgentID         string
}

type Output struct {
	Apps        []any
	Middlewares []any
}

type loaded struct {
	cf  any
	cfg *Dict
	p   *Parsed
}

func basename(p string) string { return p[strings.LastIndex(p, "/")+1:] }

func (in *Input) loaded() []loaded {
	out := make([]loaded, len(in.Files))
	for i, p := range in.Files {
		var cf any = ""
		if in.Multi || in.DirSet {
			cf = basename(p.Path)
		}
		out[i] = loaded{cf: cf, cfg: p.Display, p: p}
	}
	return out
}

func sectionServices(cfg *Dict, proto string) *Dict {
	block := asDict(orDict(cfg.GetOr(proto, nil)))
	return asDict(orDict(block.GetOr("services", nil)))
}

func Build(in *Input) (out *Output, why string, err error) {
	defer guard(&err, &why)
	return in.build(), "", nil
}

type builder struct {
	in     *Input
	multi  bool
	ledger *Dict
	broken bool
}

func (in *Input) build() *Output {
	files := in.loaded()
	combined := map[string]*Dict{"http": NewDict(), "tcp": NewDict(), "udp": NewDict()}
	for _, l := range files {
		for _, proto := range []string{"http", "tcp", "udp"} {
			svcs := sectionServices(l.cfg, proto)
			for _, k := range svcs.Keys {
				combined[proto].SetDefault(k, svcs.M[k])
			}
		}
	}
	b := &builder{in: in, multi: in.Multi, ledger: in.Ledger, broken: in.LedgerBroken}
	var allRouters map[string]any
	apiSvcURLs := NewDict()
	routerEP := NewDict()
	if in.IncludeExternal {
		var allServices map[string]any
		allRouters, allServices = in.routersAndServices()
		apiSvcURLs = serviceURLMap(allServices)
		routerEP = routerEPMap(allRouters)
	}
	var apps []map[string]any
	var middlewares []any
	for _, l := range files {
		apps = append(apps, b.buildApps(l.cfg, l.cf, combined, apiSvcURLs, "")...)
		middlewares = append(middlewares, buildMiddlewares(in, l)...)
	}
	if in.IncludeExternal {
		apps = append(apps, externalRoutes(allRouters, apiSvcURLs, in.IncludeInternal)...)
	}
	if len(allRouters) == 0 {
		for _, a := range apps {
			if strings.Contains(showStr(orStr(a["rule"])), "{{") {
				allRouters = in.fetchLive([]string{"http", "tcp", "udp"})
				break
			}
		}
	}
	if len(allRouters) == 0 && in.LiveTLS {
		for _, a := range apps {
			if !showTrue(a["tls"]) && (a["protocol"] == "http" || a["protocol"] == "tcp") {
				allRouters = in.fetchLive([]string{"http", "tcp"})
				break
			}
		}
	}
	applyLiveRules(apps, allRouters)
	applyLiveTLS(apps, allRouters)
	var epMW *Dict
	for _, a := range apps {
		if !showTrue(a["entryPoints"]) {
			if name, ok := a["name"].(string); ok && routerEP.Has(name) {
				a["entryPoints"] = routerEP.M[name]
			}
		}
		eps := []any{}
		for _, ep := range showItems(a["entryPoints"]) {
			name, ok := ep.(string)
			if !ok {
				continue
			}
			if epMW == nil {
				epMW = in.EntryPointMW()
			}
			for _, mw := range showItems(epMW.GetOr(name, []any{})) {
				if !showIn(eps, mw) {
					eps = append(eps, mw)
				}
			}
		}
		a["entrypointMiddlewares"] = eps
	}
	fileConfigs := NewDict()
	for _, l := range files {
		fileConfigs.Set(l.cf.(string), l.cfg)
	}
	for _, routeID := range in.DisabledRoutes.Keys {
		if strings.HasPrefix(routeID, "agent_") && !localAgentKey(routeID) {
			continue
		}
		row := b.disabledApp(routeID, in.DisabledRoutes.M[routeID], fileConfigs, combined)
		if row != nil {
			apps = append(apps, row)
		}
	}
	b.headerPresets(apps, files, "")
	out := &Output{Apps: make([]any, len(apps)), Middlewares: middlewares}
	for i, a := range apps {
		out.Apps[i] = sendableRow(a)
	}
	if out.Middlewares == nil {
		out.Middlewares = []any{}
	}
	return out
}

func (b *builder) headerPresets(apps []map[string]any, files []loaded, prefix string) {
	mwByFile := NewDict()
	for _, l := range files {
		http := asDict(orDict(l.cfg.GetOr("http", nil)))
		mwByFile.Set(l.cf.(string), asDict(orDict(http.GetOr("middlewares", nil))))
	}
	for _, a := range apps {
		if a["protocol"] != "http" || a["provider"] != "file" {
			continue
		}
		hdrName := showStr(a["name"]) + "-headers"
		cf, has := a["configFile"]
		if !has {
			cf = ""
		}
		var hdrBody any
		present := false
		if m := asDict(showGet(mwByFile, cf, NewDict())); m != nil {
			hdrBody, present = m.Get(hdrName)
			if present && hdrBody == nil {
				present = false
			}
		}
		owned := b.in.ownedLedgerHas(prefix + hdrName)
		var decoded *Dict
		if owned && present {
			decoded = decodeHeaders(hdrBody)
		}
		state := "custom"
		switch {
		case !owned || !present:
			state = "off"
		case decoded != nil:
			state = "toggles"
		}
		toggles := decoded
		if toggles == nil {
			toggles = headersDefaults()
		}
		a["headersPreset"] = map[string]any{"owned": owned, "exists": present, "state": state, "toggles": toggles}
	}
}

func orStr(v any) any {
	if showTrue(v) {
		return v
	}
	return ""
}

func (in *Input) ownedLedgerHas(name string) bool {
	if in.Ledger == nil {
		return false
	}
	return in.Ledger.Has(name)
}

func (in *Input) fetch(path string) any {
	v, err := in.Fetch(path)
	if err != nil {
		stop("traefik fetch")
	}
	return orList(v)
}

func (in *Input) fetchLive(protos []string) map[string]any {
	vals := make([]any, len(protos))
	errs := make([]error, len(protos))
	var wg sync.WaitGroup
	for i, p := range protos {
		wg.Add(1)
		go func() {
			defer wg.Done()
			vals[i], errs[i] = in.Fetch("/api/" + p + "/routers")
		}()
	}
	wg.Wait()
	out := map[string]any{}
	for i, p := range protos {
		if errs[i] != nil {
			stop("traefik fetch")
		}
		out[p] = orList(vals[i])
	}
	return out
}

func (in *Input) routersAndServices() (map[string]any, map[string]any) {
	routers, services := map[string]any{}, map[string]any{}
	for _, p := range []string{"http", "tcp", "udp"} {
		routers[p] = in.fetch("/api/" + p + "/routers")
		services[p] = in.fetch("/api/" + p + "/services")
	}
	return routers, services
}

func serverField(servers any, key string, def any) any {
	if !showTrue(servers) {
		return def
	}
	first := showFirst(servers)
	if d, ok := first.(*Dict); ok {
		return d.GetOr(key, def)
	}
	if s, ok := first.(string); ok {
		if t := stripPy(s); t != "" {
			return t
		}
	}
	return def
}

func serviceType(svc any) string {
	if d, ok := svc.(*Dict); ok {
		for _, t := range []string{"weighted", "mirroring", "failover", "highestRandomWeight"} {
			if d.Has(t) {
				return t
			}
		}
	}
	return "loadBalancer"
}

var streamingTimeouts = [][2]string{{"dialTimeout", "30s"}, {"responseHeaderTimeout", "0s"}, {"idleConnTimeout", "90s"}}

func isStreaming(t any) bool { return streaming(t, pyStr) }

func streaming(t any, str func(any) string) bool {
	d, ok := t.(*Dict)
	if !ok {
		return false
	}
	for _, kv := range streamingTimeouts {
		if str(d.GetOr(kv[0], nil)) != kv[1] {
			return false
		}
	}
	return true
}

func textList(v any) []any {
	l, ok := v.([]any)
	if !ok {
		return []any{}
	}
	out := []any{}
	for _, e := range l {
		if e != nil {
			out = append(out, showStr(e))
		}
	}
	return out
}

func sansValues(v any, conv func(any) string) []any {
	out := []any{}
	l, ok := v.([]any)
	if !ok {
		return out
	}
	for _, s := range l {
		if d, ok := s.(*Dict); ok && showTrue(d.GetOr("value", nil)) {
			out = append(out, conv(d.M["value"]))
		}
	}
	return out
}

func route38(router, transport *Dict) map[string]any {
	rt := asDict(router.GetOr("respondingTimeouts", nil))
	bt := asDict(transport.GetOr("forwardingTimeouts", nil))
	return map[string]any{
		"routerReadTimeout":   showText(rt.GetOr("readTimeout", nil)),
		"routerWriteTimeout":  showText(rt.GetOr("writeTimeout", nil)),
		"backendReadTimeout":  showText(bt.GetOr("readTimeout", nil)),
		"backendWriteTimeout": showText(bt.GetOr("writeTimeout", nil)),
		"peerCertSans":        sansValues(transport.GetOr("peerCertSANs", nil), showStr),
		"stMinVersion":        showText(transport.GetOr("minVersion", nil)),
		"stMaxVersion":        showText(transport.GetOr("maxVersion", nil)),
		"stCipherSuites":      textList(transport.GetOr("cipherSuites", nil)),
		"stCurvePreferences":  textList(transport.GetOr("curvePreferences", nil)),
	}
}

func tcpTransportRow(tp *Dict) map[string]any {
	var tls *Dict
	if d, ok := tp.GetOr("tls", nil).(*Dict); ok {
		tls = d
	}
	version := ""
	if proxy, ok := tp.GetOr("proxyProtocol", nil).(*Dict); ok {
		v := proxy.GetOr("version", nil)
		if !showTrue(v) {
			v = int64(2)
		}
		version = showText(v)
	}
	out := map[string]any{
		"tcpDialTimeout":        showText(tp.GetOr("dialTimeout", nil)),
		"tcpDialKeepAlive":      showText(tp.GetOr("dialKeepAlive", nil)),
		"tcpTerminationDelay":   showText(tp.GetOr("terminationDelay", nil)),
		"tcpProxyProtocol":      version,
		"tcpBackendTls":         tls != nil,
		"tcpBackendServerName":  "",
		"tcpInsecureSkipVerify": false,
		"tcpPeerCertSans":       []any{},
		"tcpStMinVersion":       "",
		"tcpStMaxVersion":       "",
		"tcpStCipherSuites":     []any{},
		"tcpStCurvePreferences": []any{},
		"tcpTransportFiles":     false,
	}
	if tls != nil {
		strs := func(v any) []any {
			out := []any{}
			if l, ok := v.([]any); ok {
				for _, e := range l {
					if s, ok := e.(string); ok {
						out = append(out, s)
					}
				}
			}
			return out
		}
		out["tcpBackendServerName"] = showText(tls.GetOr("serverName", nil))
		out["tcpInsecureSkipVerify"] = showTrue(tls.GetOr("insecureSkipVerify", nil))
		out["tcpPeerCertSans"] = sansValues(tls.GetOr("peerCertSANs", nil), showText)
		out["tcpStMinVersion"] = showText(tls.GetOr("minVersion", nil))
		out["tcpStMaxVersion"] = showText(tls.GetOr("maxVersion", nil))
		out["tcpStCipherSuites"] = strs(tls.GetOr("cipherSuites", nil))
		out["tcpStCurvePreferences"] = strs(tls.GetOr("curvePreferences", nil))
		out["tcpTransportFiles"] = tls.Has("certificates") || tls.Has("rootCAs") || tls.Has("spiffe")
	}
	return out
}

func compositeType(svc any) string {
	d, ok := svc.(*Dict)
	if !ok {
		return ""
	}
	for _, t := range []string{"weighted", "mirroring", "failover", "highestRandomWeight"} {
		if isDict(d.GetOr(t, nil)) {
			return t
		}
	}
	return ""
}

func childNames(svc any) []string { return namesOf(svc, pyStr, truthy, iterate) }

func shownNames(svc any) []string { return namesOf(svc, showStr, showTrue, showItems) }

func namesOf(svc any, str func(any) string, yes func(any) bool, items func(any) []any) []string {
	t := compositeType(svc)
	if t == "" {
		return []string{}
	}
	block := asDict(svc.(*Dict).GetOr(t, nil))
	out := []string{}
	switch t {
	case "weighted", "highestRandomWeight":
		for _, c := range listed(yes, items, block.GetOr("services", nil)) {
			if d, ok := c.(*Dict); ok && yes(d.GetOr("name", nil)) {
				out = append(out, str(d.M["name"]))
			}
		}
	case "mirroring":
		if v := block.GetOr("service", nil); yes(v) {
			out = append(out, str(v))
		}
		for _, c := range listed(yes, items, block.GetOr("mirrors", nil)) {
			if d, ok := c.(*Dict); ok && yes(d.GetOr("name", nil)) {
				out = append(out, str(d.M["name"]))
			}
		}
	case "failover":
		for _, k := range []string{"service", "fallback"} {
			if v := block.GetOr(k, nil); yes(v) {
				out = append(out, str(v))
			}
		}
	}
	return out
}

func listed(yes func(any) bool, items func(any) []any, v any) []any {
	if !yes(v) {
		return nil
	}
	return items(v)
}

func compositeRows(services serviceView, svc any) []any {
	kind := compositeType(svc)
	rows := []any{}
	if kind == "" {
		return rows
	}
	block := asDict(orDict(asDict(svc).GetOr(kind, nil)))
	type entry struct{ name, weight, percent any }
	var entries []entry
	switch kind {
	case "weighted", "highestRandomWeight":
		for _, c := range showItems(orList(block.GetOr("services", nil))) {
			if d, ok := c.(*Dict); ok {
				entries = append(entries, entry{d.GetOr("name", nil), d.GetOr("weight", nil), nil})
			}
		}
	case "mirroring":
		entries = append(entries, entry{block.GetOr("service", nil), nil, nil})
		for _, c := range showItems(orList(block.GetOr("mirrors", nil))) {
			if d, ok := c.(*Dict); ok {
				entries = append(entries, entry{d.GetOr("name", nil), nil, d.GetOr("percent", nil)})
			}
		}
	default:
		entries = append(entries, entry{block.GetOr("service", nil), nil, nil}, entry{block.GetOr("fallback", nil), nil, nil})
	}
	for _, e := range entries {
		if !showTrue(e.name) {
			continue
		}
		childLB := asDict(asDict(services.GetOr(svcKey(e.name), nil)).GetOr("loadBalancer", nil))
		url := ""
		for _, sv := range showItems(orList(childLB.GetOr("servers", nil))) {
			if d, ok := sv.(*Dict); ok && showTrue(d.GetOr("url", nil)) {
				url = showStr(d.M["url"])
				break
			}
		}
		weight, percent := e.weight, e.percent
		if weight == nil {
			weight = int64(1)
		}
		if percent == nil {
			percent = int64(0)
		}
		rows = append(rows, map[string]any{"name": showStr(e.name), "url": url, "weight": weight, "percent": percent})
	}
	return rows
}

func compositeChildLB(services serviceView, svc any) *Dict {
	for _, child := range shownNames(svc) {
		lb := asDict(asDict(services.GetOr(svcKey(child), nil)).GetOr("loadBalancer", nil))
		if lb.Len() > 0 {
			return lb
		}
	}
	return NewDict()
}

func (b *builder) serviceOwned(name string, svc any, agentID string) bool {
	return !b.broken && ownsService(b.ledger, beforeAt(name), svc, agentID)
}

func ownsService(ledger *Dict, name string, svc any, agentID string) bool {
	return ownsShown(ledger, name, compositeType(svc), shownNames(svc), agentID, showStr, showEq)
}

func ownsChildren(ledger *Dict, name, current string, names []string, agentID string) bool {
	return ownsShown(ledger, name, current, names, agentID, pyStr, pyEq)
}

func ownsShown(ledger *Dict, name, current string, names []string, agentID string, str func(any) string, eq func(a, b any) bool) bool {
	entry, ok := ledger.GetOr(svcLedgerKey(name, agentID), nil).(*Dict)
	if !ok || !eq(entry.GetOr("kind", nil), "composite-service") {
		return false
	}
	if current == "" || !eq(current, entry.GetOr("type", nil)) {
		return false
	}
	recorded, ok := entry.GetOr("children", nil).([]any)
	if !ok {
		return false
	}
	if len(recorded) != len(names) {
		return false
	}
	for i, c := range recorded {
		if str(c) != names[i] {
			return false
		}
	}
	return true
}

type serviceView struct {
	own, extra *Dict
}

func mergedServices(own any, extra *Dict) serviceView {
	return serviceView{own: asDict(orDict(own)), extra: extra}
}

func (v serviceView) Get(k string) (any, bool) {
	if x, ok := v.own.Get(k); ok {
		return x, true
	}
	return v.extra.Get(k)
}

func (v serviceView) Has(k string) bool {
	_, ok := v.Get(k)
	return ok
}

func (v serviceView) GetOr(k string, def any) any {
	if x, ok := v.Get(k); ok {
		return x
	}
	return def
}

func appID(cf any, rname string, multi bool) string {
	if multi && showTrue(cf) {
		return showStr(cf) + "::" + rname
	}
	return rname
}

func strOrMissing(d *Dict, key string) any {
	v, ok := d.Get(key)
	if !ok {
		return ""
	}
	return v
}

func (b *builder) buildApps(config *Dict, cf any, extra map[string]*Dict, apiSvcURLs *Dict, agentID string) []map[string]any {
	var apps []map[string]any
	httpCfg := asDict(orDict(config.GetOr("http", nil)))
	httpSvcs := mergedServices(httpCfg.GetOr("services", nil), extra["http"])
	for _, rname := range asDict(orDict(httpCfg.GetOr("routers", nil))).Keys {
		rdata, ok := asDict(orDict(httpCfg.GetOr("routers", nil))).M[rname].(*Dict)
		if !ok {
			continue
		}
		svcName := rdata.GetOr("service", "")
		key := svcKey(svcName)
		var target any = "N/A"
		lb := NewDict()
		if httpSvcs.Has(key) {
			lb = asDict(asDict(httpSvcs.GetOr(key, nil)).GetOr("loadBalancer", nil))
			if lb.Len() == 0 {
				lb = compositeChildLB(httpSvcs, httpSvcs.GetOr(key, nil))
			}
			servers := lb.GetOr("servers", []any{})
			if showTrue(servers) {
				target = serverField(servers, "url", "Unknown")
			}
		}
		if showEq(target, "N/A") && apiSvcURLs.Len() > 0 {
			target = apiSvcURLs.GetOr("http:"+key, "N/A")
		}
		if showEq(target, "N/A") && strings.HasSuffix(showStr(svcName), "@internal") {
			target = showStr(svcName)
		}
		tlsHTTP := rdata.GetOr("tls", NewDict())
		tlsOn := rdata.Has("tls") && !isFalse(rdata.M["tls"])
		transportName := lb.GetOr("serversTransport", "")
		transportsCfg := asDict(orDict(httpCfg.GetOr("serversTransports", nil)))
		transportCfg := NewDict()
		if showTrue(transportName) {
			transportCfg = asDict(showGet(transportsCfg, transportName, nil))
		}
		tlsDict, tlsIsDict := tlsHTTP.(*Dict)
		row := map[string]any{
			"id": appID(cf, rname, b.multi), "name": rname, "rule": rdata.GetOr("rule", ""),
			"service_name": svcName, "target": target,
			"middlewares": toList(rdata.GetOr("middlewares", nil)),
			"entryPoints": toList(rdata.GetOr("entryPoints", nil)), "protocol": "http",
			"tls": tlsOn, "enabled": true,
			"passHostHeader":     lb.GetOr("passHostHeader", true),
			"certResolver":       "",
			"tlsDomains":         []any{},
			"tlsOptionsProfile":  "",
			"insecureSkipVerify": showTrue(transportCfg.GetOr("insecureSkipVerify", false)),
			"serverName":         showStr(orStr(transportCfg.GetOr("serverName", nil))),
			"streaming":          streaming(transportCfg.GetOr("forwardingTimeouts", nil), showStr),
			"priority":           rdata.GetOr("priority", nil),
			"configFile":         cf, "provider": "file",
		}
		if tlsIsDict {
			row["certResolver"] = tlsDict.GetOr("certResolver", "")
			row["tlsDomains"] = tlsDict.GetOr("domains", []any{})
			row["tlsOptionsProfile"] = tlsDict.GetOr("options", "")
		}
		for k, v := range route38(rdata, transportCfg) {
			row[k] = v
		}
		servers := []any{}
		for _, s := range showItems(orList(lb.GetOr("servers", nil))) {
			if d, ok := s.(*Dict); ok && showTrue(d.GetOr("url", nil)) {
				servers = append(servers, showStr(d.GetOr("url", "")))
			}
		}
		row["servers"] = servers
		sticky := lb.GetOr("sticky", nil)
		if sd, ok := sticky.(*Dict); ok {
			row["sticky"] = asDict(orDict(sd)).GetOr("cookie", NewDict())
			row["stickyEnabled"] = true
		} else {
			row["sticky"] = NewDict()
			row["stickyEnabled"] = false
		}
		if hc, ok := lb.GetOr("healthCheck", nil).(*Dict); ok {
			row["healthCheck"] = hc
		} else {
			row["healthCheck"] = NewDict()
		}
		svcDef := httpSvcs.GetOr(key, nil)
		row["serviceType"] = serviceType(svcDef)
		row["compositeChildren"] = compositeRows(httpSvcs, svcDef)
		row["serviceOwned"] = b.serviceOwned(key, svcDef, agentID)
		apps = append(apps, row)
	}
	tcpCfg := asDict(orDict(config.GetOr("tcp", nil)))
	tcpSvcs := mergedServices(tcpCfg.GetOr("services", nil), extra["tcp"])
	for _, rname := range asDict(orDict(tcpCfg.GetOr("routers", nil))).Keys {
		rdata, ok := asDict(orDict(tcpCfg.GetOr("routers", nil))).M[rname].(*Dict)
		if !ok {
			continue
		}
		svcName := rdata.GetOr("service", "")
		key := svcKey(svcName)
		var target any = "N/A"
		if tcpSvcs.Has(key) {
			servers := asDict(asDict(tcpSvcs.GetOr(key, nil)).GetOr("loadBalancer", nil)).GetOr("servers", []any{})
			if showTrue(servers) {
				target = serverField(servers, "address", "N/A")
			}
		}
		if showEq(target, "N/A") && apiSvcURLs.Len() > 0 {
			target = apiSvcURLs.GetOr("tcp:"+key, "N/A")
		}
		var tlsTCP any
		if rdata.Has("tls") && !isFalse(rdata.M["tls"]) {
			tlsTCP = asDict(rdata.M["tls"])
		}
		tcpLB := asDict(asDict(tcpSvcs.GetOr(key, nil)).GetOr("loadBalancer", nil))
		tpName := showStr(orStr(tcpLB.GetOr("serversTransport", nil)))
		tpCfg := NewDict()
		if tpName != "" {
			tpCfg = asDict(asDict(tcpCfg.GetOr("serversTransports", nil)).GetOr(tpName, nil))
		}
		servers := []any{}
		for _, s := range showItems(orList(tcpLB.GetOr("servers", nil))) {
			if d, ok := s.(*Dict); ok && showTrue(d.GetOr("address", nil)) {
				servers = append(servers, showStr(d.GetOr("address", "")))
			}
		}
		row := map[string]any{
			"id": appID(cf, rname, b.multi), "name": rname, "rule": rdata.GetOr("rule", ""),
			"service_name": svcName, "target": target,
			"middlewares": toList(rdata.GetOr("middlewares", nil)), "entryPoints": toList(rdata.GetOr("entryPoints", nil)),
			"protocol": "tcp", "tls": tlsTCP, "enabled": true,
			"certResolver": "", "tlsDomains": []any{},
			"serviceType":  serviceType(tcpSvcs.GetOr(key, nil)),
			"servers":      servers,
			"priority":     rdata.GetOr("priority", nil),
			"tcpTransport": tpName,
			"configFile":   cf, "provider": "file",
		}
		if d, ok := tlsTCP.(*Dict); ok {
			row["certResolver"] = d.GetOr("certResolver", "")
			row["tlsDomains"] = d.GetOr("domains", []any{})
		}
		for k, v := range tcpTransportRow(tpCfg) {
			row[k] = v
		}
		row["configFile"], row["provider"] = cf, "file"
		apps = append(apps, row)
	}
	udpCfg := asDict(orDict(config.GetOr("udp", nil)))
	udpSvcs := mergedServices(udpCfg.GetOr("services", nil), extra["udp"])
	for _, rname := range asDict(orDict(udpCfg.GetOr("routers", nil))).Keys {
		rdata, ok := asDict(orDict(udpCfg.GetOr("routers", nil))).M[rname].(*Dict)
		if !ok {
			continue
		}
		svcName := rdata.GetOr("service", "")
		key := svcKey(svcName)
		var target any = "N/A"
		lb := asDict(asDict(udpSvcs.GetOr(key, nil)).GetOr("loadBalancer", nil))
		if udpSvcs.Has(key) {
			servers := lb.GetOr("servers", []any{})
			if showTrue(servers) {
				target = serverField(servers, "address", "N/A")
			}
		}
		if showEq(target, "N/A") && apiSvcURLs.Len() > 0 {
			target = apiSvcURLs.GetOr("udp:"+key, "N/A")
		}
		servers := []any{}
		for _, s := range showItems(orList(lb.GetOr("servers", nil))) {
			if d, ok := s.(*Dict); ok && showTrue(d.GetOr("address", nil)) {
				servers = append(servers, showStr(d.GetOr("address", "")))
			}
		}
		apps = append(apps, map[string]any{
			"id": appID(cf, rname, b.multi), "name": rname, "rule": "",
			"service_name": svcName, "target": target,
			"middlewares": []any{}, "entryPoints": toList(rdata.GetOr("entryPoints", nil)),
			"protocol": "udp", "tls": false, "enabled": true,
			"serviceType": serviceType(udpSvcs.GetOr(key, nil)),
			"servers":     servers,
			"configFile":  cf, "provider": "file",
		})
	}
	return apps
}

func (b *builder) disabledApp(routeID string, snapshot any, configs *Dict, extra map[string]*Dict) map[string]any {
	snap := asDict(snapshot)
	proto := snap.GetOr("protocol", "http")
	p := "udp"
	if showEq(proto, "http") {
		p = "http"
	} else if showEq(proto, "tcp") {
		p = "tcp"
	}
	router := asDict(snap.GetOr("router", nil))
	rname := routeID
	if i := strings.Index(routeID, "::"); i >= 0 {
		rname = routeID[i+2:]
	}
	cf := orStr(snap.GetOr("configFile", nil))
	svcCF := snap.GetOr("serviceConfigFile", nil)
	if !showTrue(svcCF) {
		svcCF = cf
	}
	if configs.Len() == 1 {
		only := configs.Keys[0]
		if !showIn(configs, cf) {
			cf = only
		}
		if !showIn(configs, svcCF) {
			svcCF = only
		}
	}
	section := func(name any) *Dict {
		return asDict(asDict(showGet(configs, name, nil)).GetOr(p, nil))
	}
	key := svcKey(router.GetOr("service", ""))
	stored := asDict(section(svcCF).GetOr("services", nil)).GetOr(key, nil)
	service := stored
	if stored == nil {
		service = snap.GetOr("service", nil)
	}
	block := NewDict()
	routers := NewDict()
	routers.Set(rname, router)
	block.Set("routers", routers)
	services := NewDict()
	if key != "" && showTrue(service) {
		services.Set(key, service)
	}
	block.Set("services", services)
	if p == "http" || p == "tcp" {
		block.Set("serversTransports", asDict(section(cf).GetOr("serversTransports", nil)))
	}
	cfg := NewDict()
	cfg.Set(p, block)
	rows := b.buildApps(cfg, cf, extra, NewDict(), b.in.AgentID)
	if len(rows) == 0 {
		return nil
	}
	row := rows[0]
	row["id"] = routeID
	row["enabled"] = false
	if p == "http" {
		row["entrypointMiddlewares"] = []any{}
	}
	return row
}

func buildMiddlewares(in *Input, l loaded) []any {
	out := []any{}
	for _, proto := range []string{"http", "tcp"} {
		block := mustDict(l.cfg.GetOr(proto, NewDict()))
		mws := mustDict(block.GetOr("middlewares", NewDict()))
		for _, name := range mws.Keys {
			out = append(out, map[string]any{"name": name, "yaml": dumpMiddleware(l, proto, name, mws.M[name]), "type": proto, "configFile": l.cf})
		}
	}
	return out
}

func routerEPMap(all map[string]any) *Dict {
	out := NewDict()
	for _, p := range []string{"http", "tcp", "udp"} {
		list, ok := all[p].([]any)
		if !ok {
			continue
		}
		for _, r := range list {
			d, ok := r.(*Dict)
			if !ok {
				continue
			}
			name, _ := d.GetOr("name", "").(string)
			key := beforeAt(name)
			eps := d.GetOr("entryPoints", []any{})
			if key != "" && showTrue(eps) {
				out.Set(key, eps)
			}
		}
	}
	return out
}

func liveRuleMap(all map[string]any) *Dict {
	out := NewDict()
	for _, p := range []string{"http", "tcp", "udp"} {
		list, ok := all[p].([]any)
		if !ok {
			continue
		}
		for _, r := range list {
			d, ok := r.(*Dict)
			if !ok {
				continue
			}
			name, _ := d.GetOr("name", "").(string)
			key := beforeAt(name)
			if rule, _ := d.GetOr("rule", "").(string); key != "" && rule != "" {
				out.Set(key, rule)
			}
		}
	}
	return out
}

func applyLiveRules(apps []map[string]any, all map[string]any) {
	var rules *Dict
	for _, a := range apps {
		rule := showStr(orStr(a["rule"]))
		if !strings.Contains(rule, "{{") {
			continue
		}
		if rules == nil {
			rules = liveRuleMap(all)
		}
		name, _ := a["name"].(string)
		live, _ := rules.GetOr(name, "").(string)
		if live != "" && !strings.Contains(live, "{{") {
			a["liveRule"] = live
		}
	}
	if rules == nil {
		liveRuleMap(all)
	}
}

type tlsKey struct{ proto, name string }

func liveTLSMap(all map[string]any) map[tlsKey]string {
	out := map[tlsKey]string{}
	for _, p := range []string{"http", "tcp"} {
		list, ok := all[p].([]any)
		if !ok {
			continue
		}
		for _, r := range list {
			d, ok := r.(*Dict)
			if !ok || d.GetOr("tls", nil) == nil {
				continue
			}
			key := beforeAt(showStr(d.GetOr("name", "")))
			opts := showStr(orStr(asDict(d.GetOr("tls", nil)).GetOr("options", "")))
			keys := []string{key}
			if using, ok := d.GetOr("using", nil).([]any); ok && len(using) == 1 {
				prefix := showStr(using[0]) + "-"
				if strings.HasPrefix(key, prefix) {
					keys = append(keys, key[len(prefix):])
				}
			}
			for _, k := range keys {
				if k == "" {
					continue
				}
				if _, seen := out[tlsKey{p, k}]; !seen {
					out[tlsKey{p, k}] = opts
				}
			}
		}
	}
	return out
}

func applyLiveTLS(apps []map[string]any, all map[string]any) {
	m := liveTLSMap(all)
	for _, a := range apps {
		if showTrue(a["tls"]) || (a["protocol"] != "http" && a["protocol"] != "tcp") {
			continue
		}
		if prov := a["provider"]; prov != nil && prov != "" && prov != "file" {
			continue
		}
		name, _ := a["name"].(string)
		if opts, ok := m[tlsKey{a["protocol"].(string), name}]; ok {
			a["tlsInherited"] = true
			a["tlsLiveOptions"] = beforeAt(opts)
		}
	}
}

func serviceURLMap(all map[string]any) *Dict {
	out := NewDict()
	for _, pk := range [][2]string{{"http", "url"}, {"tcp", "address"}, {"udp", "address"}} {
		for _, s := range showItems(all[pk[0]]) {
			svc, _ := s.(*Dict)
			balancer, _ := svc.GetOr("loadBalancer", nil).(*Dict)
			key, servers := svcKey(svc.GetOr("name", "")), balancer.GetOr("servers", nil)
			if !showTrue(servers) {
				continue
			}
			first, ok := showFirst(servers).(*Dict)
			if ok && first.Has(pk[1]) {
				out.Set(pk[0]+":"+key, first.M[pk[1]])
			}
		}
	}
	return out
}

func externalRoutes(all map[string]any, svcURLs *Dict, includeInternal bool) []map[string]any {
	var routes []map[string]any
	for _, p := range []string{"http", "tcp", "udp"} {
		for _, item := range showItems(all[p]) {
			r, isDict := item.(*Dict)
			if !isDict {
				continue
			}
			provider := r.GetOr("provider", "")
			if !showTrue(provider) || showEq(provider, "file") {
				continue
			}
			if !includeInternal && showEq(provider, "internal") {
				continue
			}
			name := showText(r.GetOr("name", ""))
			svcName := r.GetOr("service", "")
			fallback := svcName
			if !showTrue(fallback) {
				fallback = "N/A"
			}
			tls := r.GetOr("tls", NewDict())
			row := map[string]any{
				"id": name, "name": beforeAt(name), "rule": r.GetOr("rule", ""),
				"service_name": svcName, "target": svcURLs.GetOr(p+":"+svcKey(svcName), fallback),
				"middlewares": orList(r.GetOr("middlewares", nil)), "entryPoints": orList(r.GetOr("entryPoints", nil)),
				"protocol": p, "tls": showTrue(tls), "certResolver": "", "tlsDomains": []any{}, "tlsOptionsProfile": "",
				"enabled":  showEq(r.GetOr("status", "enabled"), "enabled"),
				"provider": provider, "configFile": "",
			}
			if showTrue(tls) {
				td := asDict(tls)
				row["certResolver"] = td.GetOr("certResolver", "")
				row["tlsDomains"] = orList(td.GetOr("domains", []any{}))
				row["tlsOptionsProfile"] = beforeAt(showStr(orStr(td.GetOr("options", ""))))
			}
			routes = append(routes, row)
		}
	}
	return routes
}

func stripPy(s string) string { return settings.PyStrip(s) }

func SelfRouteName(selfRoute any) string {
	d, _ := selfRoute.(*Dict)
	if v := d.GetOr("router_name", nil); showTrue(v) {
		return showStr(v)
	}
	return "traefik-manager"
}

func CollectServices(files []*Parsed, skip string) *Dict {
	out := NewDict()
	for _, sec := range []string{"http", "tcp", "udp"} {
		seen := map[string]bool{}
		names := []string{}
		for _, p := range files {
			block, _ := p.Display.GetOr(sec, nil).(*Dict)
			svcs, _ := block.GetOr("services", nil).(*Dict)
			if svcs == nil {
				continue
			}
			for _, k := range svcs.Keys {
				if k != "" && k != skip && !seen[k] {
					seen[k] = true
					names = append(names, k)
				}
			}
		}
		sort.Strings(names)
		list := make([]any, len(names))
		for i, n := range names {
			list[i] = n
		}
		out.Set(sec, list)
	}
	return out
}
