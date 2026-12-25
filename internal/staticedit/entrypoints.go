package staticedit

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

func entryPointsKey(root *yaml.Node) string {
	if !has(root, "entryPoints") && has(root, "entrypoints") {
		return "entrypoints"
	}
	return "entryPoints"
}

func (e *editor) entryPoints(ed Edit, p payload) {
	eps := e.block(entryPointsKey(e.root))
	if ed.Action == actionRemove {
		e.pop(eps, ed.Name)
		return
	}
	e.taken(ed, "An entry point named %(name)s already exists", eps)
	if ed.renames() {
		e.doc.MoveEntry(eps, ed.OldName, eps, ed.Name)
	}
	ep := dictOrNew(eps, ed.Name)
	if addr := p.text("address"); addr != "" {
		norm, ok := normalAddress(addr)
		if !ok {
			refuse(400, "Entrypoint address must be a port such as :443, optionally with a host and /tcp or /udp, got %(value)s",
				param("value", settings.PyRepr(addr)))
		}
		e.set(ep, "address", doubleQuoted(norm))
	} else if !has(ep, "address") {
		e.set(ep, "address", "")
	}
	e.entryPointHTTP(ep, p)
	e.http3(ep, p)
	e.setOrPop(ep, "asDefault", p.on("as_default", false), true)
	e.responding(ep, p)
	e.trusted(ep, p)
	e.set(eps, ed.Name, ep)
	if c := udpClashes(eps, &ed.Name); len(c) > 0 {
		panic(bail{&Refusal{Status: 400, Spec: c[0]}})
	}
}

func (e *editor) entryPointHTTP(ep *yaml.Node, p payload) {
	http := dictOrNew(ep, "http")
	if to := p.text("redirect_to"); to != "" {
		e.redirect(http, to)
	} else {
		e.pop(http, "redirections")
	}
	e.headerStrategy(http, p)
	mws := p.words("middlewares")
	e.setOrPop(http, "middlewares", len(mws) > 0, strs(mws))
	if p.on("tls_enabled", false) {
		tls := dictOrNew(http, "tls")
		resolver, options := p.text("tls_cert_resolver"), p.text("tls_options")
		e.setOrPop(tls, "certResolver", resolver != "", resolver)
		e.setOrPop(tls, "options", options != "", options)
		e.set(http, "tls", tls)
	} else {
		e.pop(http, "tls")
	}
	e.attach(ep, "http", http)
}

func (e *editor) redirect(http *yaml.Node, to string) {
	if old := dict(http, "redirections"); old != nil {
		if target := dict(old, "entryPoint"); target != nil && customRedirect(target) {
			e.set(target, "to", to)
			return
		}
	}
	e.set(http, "redirections", yamlrt.Map{{Key: "entryPoint", Value: yamlrt.Map{
		{Key: "to", Value: to}, {Key: "scheme", Value: "https"}, {Key: "permanent", Value: true}}}})
}

func customRedirect(target *yaml.Node) bool {
	for i := 0; i+1 < len(target.Content); i += 2 {
		v := value(follow(target.Content[i+1]))
		switch target.Content[i].Value {
		case "to":
		case "scheme":
			if v != "https" {
				return true
			}
		case "permanent":
			if v != true {
				return true
			}
		default:
			return true
		}
	}
	return false
}

func (e *editor) headerStrategy(http *yaml.Node, p payload) {
	const alias, underscore = "aliasHeadersStrategy", "underscoreHeadersStrategy"
	mode := strings.ToLower(p.text("underscore_headers"))
	key := p.text("headers_strategy_key")
	if key != alias && key != underscore {
		key = underscore
		if v, ok := scalarOf(http, alias); ok {
			key = alias
			if mode == "" {
				mode = strings.ToLower(settings.PyStrip(pyText(v)))
			}
		}
	}
	e.pop(http, alias)
	e.pop(http, underscore)
	if mode == "keep" || mode == "delete" || mode == "reject" {
		e.set(http, key, mode)
	}
}

func (e *editor) http3(ep *yaml.Node, p payload) {
	if !p.on("http3", false) {
		e.pop(ep, "http3")
		return
	}
	h3 := dictOrNew(ep, "http3")
	if p.has("http3_advertised_port") {
		if port := p.orText("http3_advertised_port"); port != "" {
			n, err := strconv.Atoi(port)
			if strings.Trim(port, "0123456789") != "" || err != nil || n < 1 || n > 65535 {
				refuse(400, "HTTP/3 advertised port must be a whole number from 1 to 65535, got %(value)s", param("value", settings.PyRepr(port)))
			}
			e.set(h3, "advertisedPort", int64(n))
		} else {
			e.pop(h3, "advertisedPort")
		}
	}
	e.set(ep, "http3", h3)
}

func (e *editor) durations(m *yaml.Node, p payload, id string, keys [][2]string) {
	for _, k := range keys {
		v := p.text(k[1])
		if v != "" && !duration(v) {
			refuse(400, id, param("yaml_key", k[0]), param("value", settings.PyRepr(v)))
		}
		e.setOrPop(m, k[0], v != "", durationValue(v))
	}
}

func (e *editor) responding(ep *yaml.Node, p payload) {
	transport := dictOrNew(ep, "transport")
	timeouts := dictOrNew(transport, "respondingTimeouts")
	e.durations(timeouts, p, "Invalid duration for %(yaml_key)s: %(value)s - use forms like 30, 30s, 1m30s",
		[][2]string{{"readTimeout", "read_timeout"}, {"writeTimeout", "write_timeout"}, {"idleTimeout", "idle_timeout"}})
	e.attach(transport, "respondingTimeouts", timeouts)
	e.attach(ep, "transport", transport)
}

func (e *editor) trusted(ep *yaml.Node, p payload) {
	forwarded, proxy := cidrList(p.get("trusted_ips", nil)), cidrList(p.get("proxy_trusted_ips", nil))
	if bad := badCIDRs(slices.Concat(forwarded, proxy)); len(bad) > 0 {
		refuse(400, "Invalid IP/CIDR: %(bad)s", param("bad", strings.Join(bad, ", ")))
	}
	for _, b := range []struct {
		key, insecure string
		ips           []string
	}{{"forwardedHeaders", "forwarded_insecure", forwarded}, {"proxyProtocol", "proxy_insecure", proxy}} {
		block := dictOrNew(ep, b.key)
		e.setOrPop(block, "trustedIPs", len(b.ips) > 0, strs(b.ips))
		e.setOrPop(block, "insecure", p.on(b.insecure, false), true)
		e.attach(ep, b.key, block)
	}
}

type listening struct {
	name string
	on   *listener
}

func wildcard(host string) bool { return host == "" || host == "0.0.0.0" || host == "::" }

func listens(ep *yaml.Node) *listener {
	if ep == nil || ep.Kind != yaml.MappingNode {
		return nil
	}
	v, _ := scalarOf(ep, "address")
	if !Truthy(v) {
		return nil
	}
	l, ok := parseAddress(settings.PyStrip(pyText(v)))
	if !ok {
		return nil
	}
	l.host = strings.ToLower(strings.Trim(l.host, "[]"))
	if a, err := netip.ParseAddr(l.host); err == nil {
		l.host = a.String()
	}
	if l.proto == "" {
		l.proto = "tcp"
	}
	return l
}

func udpClashes(eps *yaml.Node, name *string) []*i18n.Spec {
	if eps == nil || eps.Kind != yaml.MappingNode {
		return nil
	}
	var h3, udp []listening
	for i := 0; i+1 < len(eps.Content); i += 2 {
		ep := follow(eps.Content[i+1])
		l := listens(ep)
		switch {
		case l == nil:
		case l.proto == "udp":
			udp = append(udp, listening{eps.Content[i].Value, l})
		case dict(ep, "http3") != nil:
			h3 = append(h3, listening{eps.Content[i].Value, l})
		}
	}
	byPort := map[int][]listening{}
	for _, u := range udp {
		byPort[u.on.port] = append(byPort[u.on.port], u)
	}
	var out []*i18n.Spec
	for _, h := range h3 {
		for _, u := range byPort[h.on.port] {
			if !wildcard(h.on.host) && !wildcard(u.on.host) && h.on.host != u.on.host {
				continue
			}
			if name != nil && *name != h.name && *name != u.name {
				continue
			}
			if out = append(out, &i18n.Spec{ID: "%(h3)s serves HTTP/3 on UDP port %(port)s, which the UDP entrypoint %(udp)s also listens on, " +
				"so Traefik would not start. Change one of the ports or turn off HTTP/3 on %(h3)s.",
				Params: []i18n.Param{param("h3", h.name), param("udp", u.name), param("port", int64(h.on.port))}}); len(out) > maxWarnings {
				stop()
			}
		}
	}
	return out
}

const maxWarnings = 1000
