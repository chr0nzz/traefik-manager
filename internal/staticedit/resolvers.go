package staticedit

import (
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

func (e *editor) resolvers(ed Edit, p payload) {
	list := e.block("certificatesResolvers")
	if ed.Action == actionRemove {
		e.pop(list, ed.Name)
		return
	}
	e.taken(ed, "A certificate resolver named %(name)s already exists", list)
	if ed.renames() {
		e.doc.MoveEntry(list, ed.OldName, list, ed.Name)
	}
	res := dictOrNew(list, ed.Name)
	acme := dictOrNew(res, "acme")
	e.set(acme, "email", p.get("email", ""))
	e.set(acme, "storage", p.get("storage", "/acme.json"))
	e.challenge(acme, p)
	ca, keyType := p.text("ca_server"), p.text("key_type")
	e.setOrPop(acme, "caServer", ca != "", ca)
	e.setOrPop(acme, "keyType", keyType != "", keyType)
	kid, hmac := p.text("eab_kid"), p.text("eab_hmac")
	if (kid == "") != (hmac == "") {
		refuse(400, "EAB needs both the key ID and the HMAC")
	}
	e.setOrPop(acme, "eab", kid != "", yamlrt.Map{{Key: "kid", Value: kid}, {Key: "hmacEncoded", Value: hmac}})
	if p.has("reuse_private_key") {
		e.setOrPop(acme, "reusePrivateKey", !p.on("reuse_private_key", false), false)
	}
	e.set(res, "acme", acme)
	e.set(list, ed.Name, res)
}

func (e *editor) challenge(acme *yaml.Node, p payload) {
	const dnsKey, httpKey, tlsKey = "dnsChallenge", "httpChallenge", "tlsChallenge"
	kind := p.get("challenge_type", dnsKey)
	switch kind {
	case dnsKey:
		dns := dictOrNew(acme, dnsKey)
		e.set(dns, "provider", p.get("provider", ""))
		servers := p.words("dns_resolvers")
		e.setOrPop(dns, "resolvers", len(servers) > 0, strs(servers))
		prop := dictOrNew(dns, "propagation")
		delay := p.text("dns_delay")
		if delay != "" && !duration(delay) {
			refuse(400, "Invalid propagation delay: %(delay)s - use forms like 30, 30s, 2m", param("delay", settings.PyRepr(delay)))
		}
		e.setOrPop(prop, "delayBeforeChecks", delay != "", durationValue(delay))
		e.setOrPop(prop, "disableChecks", p.on("dns_disable_checks", false), true)
		e.attach(dns, "propagation", prop)
		e.set(acme, dnsKey, dns)
		e.pop(acme, httpKey)
		e.pop(acme, tlsKey)
	case httpKey:
		http := dictOrNew(acme, httpKey)
		e.set(http, "entryPoint", p.get("http_entrypoint", "web"))
		e.set(acme, httpKey, http)
		e.pop(acme, dnsKey)
		e.pop(acme, tlsKey)
	default:
		if !has(acme, tlsKey) {
			e.set(acme, tlsKey, yamlrt.NewMapping())
		}
		e.pop(acme, dnsKey)
		e.pop(acme, httpKey)
	}
}

func (e *editor) plugins(ed Edit, p payload) {
	exp := e.block("experimental")
	plugins, local := dictOrNew(exp, "plugins"), dictOrNew(exp, "localPlugins")
	if ed.Action == actionRemove {
		e.pop(plugins, ed.Name)
		e.pop(local, ed.Name)
	} else {
		e.taken(ed, "A plugin named %(name)s already exists", plugins, local)
		to, other := plugins, local
		if p.on("local", false) {
			to, other = local, plugins
		}
		var entry *yaml.Node
		if ed.Action == actionEdit {
			home := plugins
			if entry = dict(plugins, ed.OldName); entry == nil {
				home, entry = local, dict(local, ed.OldName)
			}
			if entry != nil && (home != to || ed.renames()) {
				e.doc.MoveEntry(home, ed.OldName, to, ed.Name)
			}
			if ed.renames() {
				e.pop(plugins, ed.OldName)
				e.pop(local, ed.OldName)
			}
		}
		if entry == nil {
			entry = yamlrt.NewMapping()
		}
		e.pop(other, ed.Name)
		e.pluginEntry(entry, p, to == local)
		e.set(to, ed.Name, entry)
	}
	e.attach(exp, "plugins", plugins)
	e.attach(exp, "localPlugins", local)
	if len(exp.Content) == 0 {
		e.pop(e.root, "experimental")
	}
}

func (e *editor) pluginEntry(entry *yaml.Node, p payload, local bool) {
	module, version := p.get("moduleName", ""), any("")
	if !local {
		version = p.get("version", "")
	}
	oldModule, hasModule := scalarOf(entry, "moduleName")
	oldVersion, hasVersion := scalarOf(entry, "version")
	if !hasVersion {
		oldVersion = ""
	}
	if (!hasModule && module != nil) || (hasModule && !sameValue(oldModule, module)) || !sameValue(oldVersion, version) {
		e.pop(entry, "hash")
	}
	e.set(entry, "moduleName", module)
	e.setOrPop(entry, "version", !local, version)
}
