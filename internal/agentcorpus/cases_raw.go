package agentcorpus

import "strings"

const richConfig = `# the example with everything a route can use
http:
  routers:
    web:
      rule: Host(` + "`web.example.test`" + `) # the rule
      service: web
      middlewares: [auth, local, remote@docker, chain@file]
      tls:
        options: strict
    second:
      rule: Host(` + "`second.example.test`" + `)
      service: web
  services:
    web:
      loadBalancer:
        serversTransport: relaxed
        servers:
          - url: "http://10.0.0.5:80"
  middlewares:
    local:
      headers:
        customRequestHeaders:
          X-Test: "yes"
tcp:
  routers:
    db:
      rule: HostSNI(` + "`*`" + `)
      service: db
  services:
    db:
      loadBalancer:
        servers:
          - address: 10.0.0.7:5432
udp:
  routers:
    dns:
      service: dns
  services:
    dns:
      loadBalancer:
        servers:
          - address: 10.0.0.8:53
`

const sharedConfig = `# shared parts
http:
  routers:
    third:
      rule: Host(` + "`third.example.test`" + `)
      service: third
      middlewares: [auth]
  services:
    third:
      loadBalancer:
        servers:
          - url: http://10.0.0.9:80
  middlewares:
    auth:
      basicAuth:
        users: ["someone:$apr1$made$up"]
    chain:
      chain:
        middlewares: [auth, nowhere]
  serversTransports:
    relaxed:
      insecureSkipVerify: true
tls:
  options:
    strict:
      minVersion: VersionTLS13
`

func rawCases() []Case {
	plain := Tree{"config/dynamic.yml": text(webConfig)}
	rich := Tree{"config/dynamic.yml": text(richConfig), "config/shared.yml": text(sharedConfig)}
	single := Env{"CONFIG_PATH": "{D}/config/routes.yml"}
	open := func(id string) Step { return get("/api/routes/" + id + "/raw") }
	keep := func(id, content string, more ...any) Step {
		return post("/api/routes/"+id+"/raw", object(append([]any{"content", content}, more...)...))
	}
	route := func(name, rule, service, more string) string {
		return "http:\n  routers:\n    " + name + ":\n      rule: Host(`" + rule + "`)\n      service: " + service + "\n" + more
	}
	withService := func(name string) string {
		return "  services:\n    " + name + ":\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.99:80\n"
	}
	edited := route("web", "changed.example.test", "web", withService("web"))
	const auth = "  middlewares:\n    auth:\n      basicAuth:\n        users: [\"someone:$apr1$made$up\"]\n"
	const authChanged = "  middlewares:\n    auth:\n      basicAuth:\n        users: [\"other:$apr1$made$up\"]\n"
	uses := func(more string) string {
		return route("web", "web.example.test", "web", "      middlewares: [auth]\n"+withService("web")+more)
	}
	usesAuth := Tree{"config/dynamic.yml": text(uses("")), "config/shared.yml": text(sharedConfig)}
	return []Case{
		{Name: "read", Files: plain, Steps: []Step{open("web"), open("dynamic.yml::web"), open("dynamic.yml%3A%3Aweb")}},
		{Name: "read with everything it uses", Files: rich, Steps: []Step{open("web"), open("second"), open("db"), open("dns"), open("third"), open("shared.yml::third")}},
		{Name: "read what is not there", Files: plain, Steps: []Step{open("none"), open("other.yml::web"), open("dynamic.yml::"), open("::web"), open("a/b")}},
		{Name: "read bad file names", Files: plain, Steps: []Step{open("..%2Fconfig%2Fdynamic.yml::web"), open("..::web"), open("sub%2Fx.yml::web"), open("x%00::web")}},
		{Name: "read beside broken and unreadable files", Perms: true, Files: plain.with("config/a.yml", text("a: [\n")).with("config/b.yml", mode(0o000, webConfig)).with("config/c.yml", text("- list\n")).with("config/d.yml", text("")),
			Steps: []Step{open("web"), open("a.yml::web"), open("b.yml::web"), open("c.yml::web")}},
		{Name: "read one file", Env: single, Files: Tree{"config/routes.yml": text(webConfig), "config/dynamic.yml": text(otherConfig)}, Steps: []Step{open("web"), open("routes.yml::web"), open("dynamic.yml::other"), open("other")}},
		{Name: "read without a config folder", Env: Env{"CONFIG_PATH": "{D}/none"}, Steps: []Step{open("web"), open("dynamic.yml::web"), open("none::web")}},
		{Name: "read templates", Files: Tree{"config/dynamic.yml": text(strings.ReplaceAll(webConfig, "web.example.test", `{{ env "NAME" }}.example.test`) + "# {{ note }}\n")}, Steps: []Step{open("web")}},
		{Name: "read a router that is no map", Files: Tree{"config/dynamic.yml": text("http:\n  routers:\n    web: text\n    empty:\n")}, Steps: []Step{open("web"), open("empty")}},
		{Name: "read a store as a config file", Files: plain.with("config/acme.json", mode(0o600, store("app.example.test"))), Steps: []Step{open("acme.json::web")}},
		{Name: "save", Files: plain, Steps: []Step{keep("web", edited), open("web")}},
		{Name: "save by file", Files: plain.with("config/b.yml", text(otherConfig)), Steps: []Step{keep("b.yml::other", route("other", "changed.example.test", "other", withService("other")))}},
		{Name: "save a private file", Files: Tree{"config/dynamic.yml": mode(0o600, webConfig)}, Steps: []Step{keep("web", edited)}},
		{Name: "save through a link", Files: Tree{"config/dynamic.yml": link("../tmp/real.yml"), "tmp/real.yml": text(webConfig)}, Steps: []Step{keep("web", edited)}},
		{Name: "save drops comments and sorts", Files: rich, Steps: []Step{keep("db", "tcp:\n  routers:\n    db:\n      rule: HostSNI(`*`)\n      service: db\n  services:\n    db:\n      loadBalancer:\n        servers:\n          - address: 10.0.0.70:5432\n")}},
		{Name: "save a new name", Files: plain, Steps: []Step{keep("web", route("fresh", "web.example.test", "fresh", withService("fresh"))), open("web"), open("fresh")}},
		{Name: "save onto a taken name", Files: plain.with("config/dynamic.yml", text(richConfig)).with("config/shared.yml", text(sharedConfig)), Steps: []Step{keep("second", route("web", "taken.example.test", "web", withService("web")))}},
		{Name: "save without the service another route uses", Files: rich, Steps: []Step{keep("second", route("second", "changed.example.test", "third", ""))}},
		{Name: "save templates", Files: Tree{"config/dynamic.yml": text(strings.ReplaceAll(webConfig, "10.0.0.5", `{{ env "IP" }}`))}, Steps: []Step{keep("web", route("web", `{{ env "NAME" }}.example.test`, "web", "  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: 'http://{{ env \"IP\" }}:80'\n"))}},
		{Name: "save an unknown route", Files: plain, Steps: []Step{keep("none", edited), keep("dynamic.yml::none", route("none", "none.example.test", "none", withService("none")))}},
		{Name: "save into a new file", Files: plain, Steps: []Step{keep("new.yml::web", edited)}},
		{Name: "save into a script", Files: plain, Steps: []Step{keep("evil.sh::web", edited)}},
		{Name: "save into a store", Files: plain.with("config/acme.json", mode(0o600, store("app.example.test"))), Steps: []Step{keep("acme.json::web", edited)}},
		{Name: "save bad file names", Files: plain, Steps: []Step{keep("..%2Fx.yml::web", edited), keep("..::web", edited)}},
		{Name: "save bad bodies", Files: plain, Steps: []Step{post("/api/routes/web/raw", ""), post("/api/routes/web/raw", "{"), keep("web", ""), keep("web", "  \n"), post("/api/routes/web/raw", `{"content":5}`)}},
		{Name: "save invalid YAML", Files: plain, Steps: []Step{keep("web", "http: [\n"), keep("web", "- a\n"), keep("web", "text"), keep("web", "a: 1\na: 2\n")}},
		{Name: "save only a comment", Files: plain, Steps: []Step{keep("web", "# nothing\n")}},
		{Name: "save into a broken file", Files: Tree{"config/dynamic.yml": text("http: [\n")}, Steps: []Step{keep("dynamic.yml::web", edited), keep("web", edited)}},
		{Name: "save into an unreadable file", Perms: true, Files: Tree{"config/dynamic.yml": mode(0o200, webConfig)}, Steps: []Step{keep("dynamic.yml::web", edited), keep("web", edited)}},
		{Name: "save into an empty file", Files: Tree{"config/dynamic.yml": text("")}, Steps: []Step{keep("dynamic.yml::web", edited)}},
		{Name: "save into a read-only folder", Perms: true, Files: plain.with("config", folder(0o555)), Steps: []Step{keep("web", edited)}},
		{Name: "save without a backup", Files: plain.with("backups/backups", text("x")), Steps: []Step{keep("web", edited)}},
		{Name: "save one file", Env: single, Files: Tree{"config/routes.yml": text(webConfig)}, Steps: []Step{keep("dynamic.yml::web", edited), keep("routes.yml::web", edited)}},
		{Name: "save an unknown service", Files: plain, Steps: []Step{keep("web", route("web", "web.example.test", "nowhere", ""))}},
		{Name: "save an unknown middleware", Files: plain, Steps: []Step{keep("web", route("web", "web.example.test", "web", "      middlewares: [nowhere]\n"+withService("web")))}},
		{Name: "save an unknown transport", Files: plain, Steps: []Step{keep("web", route("web", "web.example.test", "web", "  services:\n    web:\n      loadBalancer:\n        serversTransport: nowhere\n"))}},
		{Name: "save unknown TLS options", Files: plain, Steps: []Step{keep("web", route("web", "web.example.test", "web", "      tls:\n        options: nowhere\n"+withService("web"))),
			keep("web", route("web", "web.example.test", "web", "      tls:\n        options: default\n"+withService("web")))}},
		{Name: "save names of other providers", Files: plain, Steps: []Step{keep("web", route("web", "web.example.test", "api@internal", "      middlewares: [some@docker]\n"))}},
		{Name: "save with an unchanged shared part", Files: usesAuth, Steps: []Step{keep("web", uses(auth))}},
		{Name: "save with a changed shared part", Files: usesAuth, Steps: []Step{keep("web", uses(authChanged)), keep("web", uses(authChanged), "applyShared", true)}},
		{Name: "save with several changed shared parts", Files: rich, Steps: []Step{keep("web", route("web", "web.example.test", "web", "      middlewares: [auth]\n      tls:\n        options: strict\n"+
			"  services:\n    web:\n      loadBalancer:\n        serversTransport: relaxed\n        servers:\n          - url: http://10.0.0.5:80\n"+authChanged+"  serversTransports:\n    relaxed:\n      insecureSkipVerify: false\ntls:\n  options:\n    strict:\n      minVersion: VersionTLS12\n"))}},
		{Name: "save when the shared file changed", Files: usesAuth, Steps: []Step{keep("web", uses(authChanged), "applyShared", true, "fingerprints", map[string]string{"shared.yml": "0000000000000000"})}},
		{Name: "save when the shared file is read-only", Perms: true, Files: usesAuth.with("config/shared.yml", mode(0o444, sharedConfig)), Steps: []Step{keep("web", uses(authChanged), "applyShared", true)}},
		{Name: "save a renamed shared part", Files: usesAuth, Steps: []Step{keep("web", uses(strings.ReplaceAll(auth, "    auth:", "    renamed:")))}},
		{Name: "save a renamed copy", Files: usesAuth, Steps: []Step{keep("web", strings.ReplaceAll(uses(strings.ReplaceAll(auth, "    auth:", "    copy:")), "[auth]", "[copy]")),
			keep("web", strings.ReplaceAll(uses(strings.ReplaceAll(auth, "    auth:", "    copy:")), "[auth]", "[copy]"), "applyRename", true)}},
	}
}
