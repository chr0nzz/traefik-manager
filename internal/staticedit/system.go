package staticedit

import (
	"github.com/chr0nzz/traefik-manager/internal/pyurl"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/tlsnames"
	"go.yaml.in/yaml/v3"
)

func tlsKeys(prefix string) map[string]string {
	return map[string]string{tlsnames.CipherSuites: prefix + "_cipher_suites", tlsnames.MinVersion: prefix + "_min_version",
		tlsnames.MaxVersion: prefix + "_max_version", tlsnames.CurvePreferences: prefix + "_curve_preferences"}
}

func parseTLS(p payload, prefix string) *tlsnames.Fields {
	f, bad := tlsnames.Parse(p.m.Get, tlsKeys(prefix))
	if bad != nil {
		panic(bail{&Refusal{Status: 400, Spec: bad.Message()}})
	}
	return f
}

func checkTLS(m *yaml.Node, f *tlsnames.Fields) {
	bad := f.CheckAgainst(func(field string) any {
		v, _ := scalarOf(m, field)
		return v
	})
	if bad != nil {
		panic(bail{&Refusal{Status: 400, Spec: bad.Message()}})
	}
}

func (e *editor) applyTLS(m *yaml.Node, f *tlsnames.Fields) {
	f.Each(func(field string, v any) {
		if list, ok := v.([]string); ok {
			v = strs(list)
		}
		e.set(m, field, v)
	}, func(field string) { e.pop(m, field) })
}

func (e *editor) system(p payload) {
	global := dictOrNew(e.root, "global")
	e.setOrPop(global, "checkNewVersion", !p.on("check_new_version", true), false)
	e.setOrPop(global, "sendAnonymousUsage", p.on("send_usage", false), true)
	if p.has("global_alias_headers") {
		mode := lower(p.orText("global_alias_headers"))
		if mode != "" && mode != "keep" && mode != "delete" && mode != "reject" {
			refuse(400, "Alias Headers must be keep, delete or reject, got %(value)s", param("value", mode))
		}
		e.setOrPop(global, "aliasHeadersStrategy", mode != "", mode)
	}
	e.attach(e.root, "global", global)
	if p.has("plugin_runtime") {
		runtime := lower(p.orText("plugin_runtime"))
		if runtime != "" && runtime != "v1" && runtime != "v2" {
			refuse(400, "Plugin engine must be v1 or v2, got %(value)s", param("value", runtime))
		}
		exp := dictOrNew(e.root, "experimental")
		e.setOrPop(exp, "defaultRuntimeVersion", runtime == "v2", "v2")
		e.attach(e.root, "experimental", exp)
	}
	st, tcp := parseTLS(p, "st"), parseTLS(p, "tcp_st")
	core := dictOrNew(e.root, "core")
	e.setOrPop(core, "defaultRuleSyntax", p.text("rule_syntax") == "v2", "v2")
	if p.has("strict_http_st") {
		e.setOrPop(core, "strictHTTPServersTransport", p.get("strict_http_st", nil) == true, true)
	}
	e.attach(e.root, "core", core)
	e.serversTransport(p, st)
	if tcp.Len() > 0 {
		e.tcpServersTransport(tcp)
	}
}

func lower(s string) string { return pyurl.PyLower(s) }

func (e *editor) serversTransport(p payload, tls *tlsnames.Fields) {
	st := dictOrNew(e.root, "serversTransport")
	e.setOrPop(st, "insecureSkipVerify", p.on("st_insecure", false), true)
	cas := p.words("st_root_cas")
	e.setOrPop(st, "rootCAs", len(cas) > 0, strs(cas))
	if idle := p.text("st_max_idle"); idle != "" {
		if !digits(idle) {
			refuse(400, "Max idle conns must be a whole number, got %(max_idle)s", param("max_idle", settings.PyRepr(idle)))
		}
		e.set(st, "maxIdleConnsPerHost", whole(idle))
	} else {
		e.pop(st, "maxIdleConnsPerHost")
	}
	timeouts := dictOrNew(st, "forwardingTimeouts")
	e.durations(timeouts, p, "Invalid duration for %(yaml_key)s: %(value)s",
		[][2]string{{"dialTimeout", "st_dial"}, {"responseHeaderTimeout", "st_resp_header"}, {"idleConnTimeout", "st_idle_conn"}})
	e.attach(st, "forwardingTimeouts", timeouts)
	checkTLS(st, tls)
	e.applyTLS(st, tls)
	e.attach(e.root, "serversTransport", st)
}

func (e *editor) tcpServersTransport(fields *tlsnames.Fields) {
	st := dictOrNew(e.root, "tcpServersTransport")
	tls := dictOrNew(st, "tls")
	checkTLS(tls, fields)
	before := len(tls.Content)
	e.applyTLS(tls, fields)
	if before == 0 && len(tls.Content) == 0 {
		return
	}
	e.attach(st, "tls", tls)
	e.attach(e.root, "tcpServersTransport", st)
}
