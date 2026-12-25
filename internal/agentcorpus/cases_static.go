package agentcorpus

import "fmt"

func staticCases() []Case {
	env := Env{"STATIC_CONFIG_PATH": "{D}/static/traefik.yml"}
	file := Tree{"static/traefik.yml": text(staticConfig)}
	write := func(content string) Step { return post("/api/static", object("content", content)) }
	const without = "entryPoints:\n  web:\n    address: \":81\"\nexperimental:\n  plugins:\n    second:\n      moduleName: github.com/example/second\n      version: v0.1.0\n"
	users := func(n int) string {
		out := "http:\n  middlewares:\n"
		for i := range n {
			out += fmt.Sprintf("    mw%d:\n      plugin:\n        demo:\n          a: 1\n", i)
		}
		return out
	}
	plugins := func(name, content string) Case {
		return Case{Name: name, Env: env, Files: Tree{"static/traefik.yml": text(content)}, Steps: []Step{get("/api/traefik/plugins")}}
	}
	return []Case{
		{Name: "not set", Steps: []Step{get("/api/static"), write("a: 1\n"), post("/api/static", "{"), get("/api/traefik/plugins")}},
		{Name: "read", Env: env.with("PLUGINS_DIR", "{D}/plugins"), Files: file, Steps: []Step{get("/api/static"), get("/api/traefik/plugins")}},
		{Name: "missing file", Env: env, Files: Tree{"static": folder(0o755)}, Steps: []Step{get("/api/static"), get("/api/traefik/plugins"), write("a: 1\n"), get("/api/static")}},
		{Name: "missing folder", Env: env.with("STATIC_CONFIG_PATH", "{D}/none/there/traefik.yml"), Steps: []Step{get("/api/static"), write("a: 1\n")}},
		{Name: "unreadable", Perms: true, Env: env, Files: Tree{"static/traefik.yml": mode(0o000, staticConfig)}, Steps: []Step{get("/api/static"), get("/api/traefik/plugins"), write("a: 1\n")}},
		{Name: "a folder", Env: env, Files: Tree{"static/traefik.yml": folder(0o755)}, Steps: []Step{get("/api/static"), write("a: 1\n")}},
		{Name: "write", Env: env, Files: file, Steps: []Step{write("# kept as sent\nentryPoints: {}\nexperimental:\n  plugins:\n    demo: {moduleName: x}\n    second: {moduleName: y}\n"), get("/api/static")}},
		{Name: "write a private file", Env: env, Files: Tree{"static/traefik.yml": mode(0o600, "a: 1\n")}, Steps: []Step{write("a: 2\n")}},
		{Name: "write a link", Env: env, Files: Tree{"static/traefik.yml": link("../tmp/real.yml"), "tmp/real.yml": text("a: 1\n")}, Steps: []Step{write("a: 2\n")}},
		{Name: "bad bodies", Env: env, Files: file, Steps: []Step{post("/api/static", ""), post("/api/static", "{"), post("/api/static", `{"content":5}`), post("/api/static", "{}"), write(""), write(" \n\t")}},
		{Name: "invalid YAML", Env: env, Files: file, Steps: []Step{write("a: [\n"), write("a: 1\na: 2\n"), write("\tx: 1\n"), write("a: *none\n")}},
		{Name: "write a list", Env: env, Files: Tree{"static/traefik.yml": text("a: 1\n")}, Steps: []Step{write("- a\n- b\n")}},
		{Name: "write plain text", Env: env, Files: Tree{"static/traefik.yml": text("a: 1\n")}, Steps: []Step{write("just text\n")}},
		{Name: "write only a comment", Env: env, Files: Tree{"static/traefik.yml": text("a: 1\n")}, Steps: []Step{write("# nothing\n")}},
		{Name: "remove an unused plugin", Env: env, Files: file.with("config/dynamic.yml", text(webConfig)), Steps: []Step{write(without)}},
		{Name: "remove a used plugin", Env: env, Files: file.with("config/dynamic.yml", text(users(2))).with("config/tcp.yml", text("tcp:\n  middlewares:\n    extra:\n      plugin: {demo: {}}\n")).with("config/broken.yml", text("a: [\n")), Steps: []Step{write(without), get("/api/static")}},
		{Name: "remove a plugin seven middlewares use", Env: env, Files: file.with("config/dynamic.yml", text(users(7))), Steps: []Step{write(without)}},
		{Name: "remove a used plugin with one config file", Env: env.with("CONFIG_PATH", "{D}/config/dynamic.yml"), Files: file.with("config/dynamic.yml", text(users(1))), Steps: []Step{write(without)}},
		{Name: "the file on disk is broken", Env: env, Files: Tree{"static/traefik.yml": text("a: [\n"), "config/dynamic.yml": text(users(1))}, Steps: []Step{get("/api/static"), write(without)}},
		{Name: "no backup possible", Env: env, Files: file.with("backups/backups", text("not a folder\n")), Steps: []Step{write(staticConfig + "# more\n")}},
		{Name: "a read-only folder", Perms: true, Env: env, Files: file.with("static", folder(0o555)), Steps: []Step{write(staticConfig + "# more\n")}},
		{Name: "a read-only file in a read-only folder", Perms: true, Env: env, Files: Tree{"static/traefik.yml": mode(0o444, staticConfig), "static": folder(0o555)}, Steps: []Step{write(staticConfig + "# more\n")}},
		plugins("no plugins", "entryPoints: {}\n"),
		plugins("an empty file", ""),
		plugins("plugins in broken YAML", "a: [\n"),
		plugins("plugins with odd values", "experimental:\n  plugins:\n    b: {moduleName: x, version: 1.5, settings: {envs: [A]}}\n    a: {}\n    c:\n  localPlugins:\n    d: {moduleName: y}\n"),
		plugins("plugins that are no map", "experimental:\n  plugins:\n    a: text\n"),
		plugins("plugins as a list", "experimental:\n  plugins: [a, b]\n"),
		plugins("a static config that is a list", "- a\n"),
	}
}
