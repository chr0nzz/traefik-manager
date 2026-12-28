package routes

import (
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

type tcpPrev struct {
	mws     any
	mwsNode *yaml.Node
	tls     *Dict
}

func setNode(d *Dict, k string, n *yaml.Node) {
	if n == nil {
		return
	}
	if d.src == nil {
		d.src = map[string]*yaml.Node{}
	}
	d.src[k] = n
}

func (d *Dict) srcOf(k string) *yaml.Node {
	if d == nil || d.src == nil {
		return nil
	}
	return d.src[k]
}

func (s *saveRun) tcpRoute(a saveArgs, config *Dict, routerName, serviceName, serviceRef string, prev tcpPrev) *EditResult {
	er, f := s.er, s.f
	fields := &tcpTPFields{}
	if serviceRef == "" {
		parsed, bad := parseTCPTransport(f)
		if bad != nil {
			return s.fail(400, s.tcpMessage(bad))
		}
		fields = parsed
	}
	if a.passthrough && fields.tlsSet && fields.tlsOn {
		return s.fail(400, s.tcpMessage(&tcpInvalid{code: "passthrough"}))
	}
	tpName := a.svcName + "-transport"
	tpKey := s.ledgerKey("tcptp::" + tpName)
	old := asDict(asDict(config.GetOr("tcp", nil)).GetOr("serversTransports", nil)).GetOr(tpName, nil)
	if od, ok := old.(*Dict); ok && s.ledger.has(tpKey) {
		if bad := checkTCPAgainst(od, fields); bad != nil {
			return s.fail(400, s.tcpMessage(bad))
		}
	}
	rule := a.tcpRule
	switch {
	case rule != "":
	case a.subdomain != "":
		sni := a.subdomain
		if !strings.Contains(sni, ".") {
			if a.domain == "" {
				return s.fail(400, er.msg(noDomain))
			}
			sni = a.subdomain + "." + a.domain
		}
		rule = "HostSNI(`" + sni + "`)"
	default:
		rule = "HostSNI(`*`)"
	}
	tcpBlock := s.setdefault(config, "tcp")
	routers := s.setdefault(tcpBlock, "routers")
	services := s.setdefault(tcpBlock, "services")
	r := NewDict()
	r.Set("rule", rule)
	r.Set("service", serviceName)
	if len(a.tcpEPs) > 0 {
		r.Set("entryPoints", a.tcpEPs)
	}
	var mwsNode *yaml.Node
	if a.mwsTCP != nil {
		var l []any
		for _, m := range strings.Split(*a.mwsTCP, ",") {
			if t := settings.PyStrip(m); t != "" {
				l = append(l, t)
			}
		}
		if len(l) > 0 {
			r.Set("middlewares", l)
		}
	} else if truthy(prev.mws) {
		cv, cn := deepCopyValue(prev.mws, prev.mwsNode)
		r.Set("middlewares", cv)
		mwsNode = cn
	}
	if a.passthrough {
		t := NewDict()
		t.Set("passthrough", true)
		r.Set("tls", t)
	} else if a.useTLS {
		t := NewDict()
		if a.tcpCertResolver != "" {
			t.Set("certResolver", a.tcpCertResolver)
		}
		for _, k := range []string{"domains", "options"} {
			if v, ok := prev.tls.Get(k); ok {
				cv, cn := deepCopyValue(v, prev.tls.srcOf(k))
				t.Set(k, cv)
				setNode(t, k, cn)
			}
		}
		r.Set("tls", t)
	}
	keys := []string{"rule", "entryPoints", "service", "middlewares", "tls"}
	merge := func() {
		mergeRouter(routers, routerName, r, keys)
		if tr, ok := routers.M[routerName].(*Dict); ok && mwsNode != nil {
			setNode(tr, "middlewares", mwsNode)
		}
	}
	if serviceRef != "" {
		merge()
		return nil
	}
	be := s.er.parseBackends(f.get("backendsJsonTcp", ""))
	managed := false
	srv := NewDict()
	srv.Set("address", a.targetIP+":"+a.targetPort)
	lb := NewDict()
	lb.Set("servers", []any{srv})
	if be != nil {
		if servers := backendServers(mapGetAny(be, "servers"), "address", "http"); len(servers) > 0 {
			managed = true
			lb = NewDict()
			lb.Set("servers", servers)
			if prio, ok := cleanPriority(mapGetAny(be, "priority")); ok {
				r.Set("priority", prio)
			}
		}
	}
	if managed {
		keys = append(keys, "priority")
	}
	merge()
	link := ""
	prevLink := ""
	if sv, ok := services.Get(serviceName); ok {
		prevLink = transportLink(sv)
	}
	if fields.any {
		link = tpName
		transports := orDictGet(tcpBlock, "serversTransports")
		if transports == nil {
			transports = NewDict()
		}
		cur, _ := transports.GetOr(tpName, nil).(*Dict)
		if cur != nil && !s.ledger.has(tpKey) {
			lb.Set("serversTransport", tpName)
		} else {
			tp := NewDict()
			if cur != nil && cur.Len() > 0 {
				tp = shallowCopy(cur)
			}
			applyTCPTransport(tp, fields)
			if tp.Len() > 0 {
				put(s.setdefault(tcpBlock, "serversTransports"), tpName, tp)
				lb.Set("serversTransport", tpName)
				if !s.ledger.has(tpKey) {
					s.ledger.set(tpKey, yamlrt.Map{{Key: "kind", Value: "route-transport"}, {Key: "route", Value: routerName}})
					s.ledgerChg = true
				}
			} else if !transports.Has(tpName) || !s.keepsTransport(a, "tcp", tpName) {
				if transports.Has(tpName) {
					del(transports, tpName)
					if transports.Len() == 0 {
						popKey(tcpBlock, "serversTransports")
					}
				}
				if s.ledger.has(tpKey) {
					s.ledger.pop(tpKey)
					s.ledgerChg = true
				}
			}
		}
	}
	mergeService(services, serviceName, lb, "address", link, managed)
	if fields.any && prevLink != "" && prevLink != tpName && er.dropOwnedTCPTransport(trackEdit{config}, prevLink, s.ledger, s.agentID) {
		s.ledgerChg = true
	}
	return nil
}

func (s *saveRun) udpRoute(a saveArgs, config *Dict, routerName, serviceName, serviceRef string) {
	f := s.f
	ep := settings.PyStrip(f.get("udpEntryPoint", ""))
	udpBlock := s.setdefault(config, "udp")
	routers := s.setdefault(udpBlock, "routers")
	services := s.setdefault(udpBlock, "services")
	eps := []any{}
	if ep != "" {
		eps = []any{ep}
	}
	r := NewDict()
	r.Set("entryPoints", eps)
	r.Set("service", serviceName)
	mergeRouter(routers, routerName, r, []string{"entryPoints", "service"})
	if serviceRef != "" {
		return
	}
	be := s.er.parseBackends(f.get("backendsJsonUdp", ""))
	managed := false
	srv := NewDict()
	srv.Set("address", a.targetIP+":"+a.targetPort)
	lb := NewDict()
	lb.Set("servers", []any{srv})
	if be != nil {
		if servers := backendServers(mapGetAny(be, "servers"), "address", "http"); len(servers) > 0 {
			managed = true
			lb = NewDict()
			lb.Set("servers", servers)
		}
	}
	mergeService(services, serviceName, lb, "address", "", managed)
}
