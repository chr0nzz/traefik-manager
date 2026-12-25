package agentcorpus

import "time"

func backupsCases() []Case {
	static := Env{"STATIC_CONFIG_PATH": "{D}/static/traefik.yml"}
	single := Env{"CONFIG_PATH": "{D}/config/routes.yml"}
	bak := func(name string) string { return "backups/backups/" + name + ".20250101_000000.bak" }
	restore := func(name string) Step { return post("/api/restore/"+name+".20250101_000000.bak", "") }
	web := Tree{"config/dynamic.yml": text(webConfig), bak("dynamic.yml"): text("old: true\n")}
	acme := Env{"ACME_JSON_PATH": "{D}/acme/acme.json", "RESTART_METHOD": "proxy", "DOCKER_HOST": "tcp://{docker address}", "TRAEFIK_CONTAINER": container}
	stores := Tree{"acme/acme.json": mode(0o600, store("app.example.test")), bak("acme.json"): mode(0o600, store("old.example.test"))}
	names := []string{"x", "x.yml", "%2E%2E", ".bak", "a..b.bak", "..%2F..%2Fx.bak", "a%2Fb.bak", "a%5Cb.bak", "", "x%00.bak"}
	bad := func(path string) []Step {
		var out []Step
		for _, n := range names {
			out = append(out, post(path+n, ""))
		}
		return out
	}
	return []Case{
		{Name: "none yet", Steps: []Step{get("/api/backups")}},
		{Name: "an empty folder", Files: Tree{"backups/backups": folder(0o755)}, Steps: []Step{get("/api/backups")}},
		{Name: "an unreadable folder", Perms: true, Files: Tree{bak("a.yml"): text("1"), "backups/backups": folder(0o300)}, Steps: []Step{get("/api/backups")}},
		{Name: "every kind", Env: static.with("ACME_JSON_PATH", "{D}/one/acme.json,{D}/two/acme.json,{D}/three/le.json"), Files: Tree{bak("dynamic.yml"): text("a: 1\n"), bak("traefik.yml"): text("b: 1\n"), bak("acme.json"): text("{}"),
			bak("one-acme.json"): text("{}"), bak("two-acme.json"): text("{ }"), bak("le.json"): text("{}"), "backups/backups/notes.txt": text("x"), "backups/backups/short.bak": text("x"),
			"backups/backups/x.yml.2025.bak": text("x"), "backups/backups/folder.bak": link("notes.txt")}, Steps: []Step{get("/api/backups")}},
		{Name: "create from a folder", Files: web.with("config/b.yaml", mode(0o600, otherConfig)).with("config/x.txt", text("x")).with("config/sub/c.yml", text("c")), Steps: []Step{post("/api/backup/create", ""), get("/api/backups")}},
		{Name: "create with a static config", Env: static, Files: web.with("static/traefik.yml", text(staticConfig)), Steps: []Step{post("/api/backup/create", "")}},
		{Name: "create from one file", Env: single, Files: Tree{"config/routes.yml": text(webConfig), "config/b.yml": text("b: 1\n")}, Steps: []Step{post("/api/backup/create", "{}")}},
		{Name: "create with nothing to back up", Steps: []Step{post("/api/backup/create", "")}},
		{Name: "create without the config folder", Env: Env{"CONFIG_PATH": "{D}/none"}, Steps: []Step{post("/api/backup/create", "")}},
		{Name: "create in a read-only folder", Perms: true, Files: Tree{"config/dynamic.yml": text(webConfig), "backups/backups": folder(0o555)}, Steps: []Step{post("/api/backup/create", "")}},
		{Name: "create where no folder can be made", Files: Tree{"config/dynamic.yml": text(webConfig), "backups/backups": text("x")}, Steps: []Step{post("/api/backup/create", "")}},
		{Name: "create with an unreadable file", Perms: true, Files: web.with("config/secret.yml", mode(0o000, "x")), Steps: []Step{post("/api/backup/create", "")}},
		{Name: "create twice in one second", Files: Tree{"config/dynamic.yml": text(webConfig)}, Steps: []Step{post("/api/backup/create", "").fresh(),
			post("/api/backup/create", "").change(Tree{"config/dynamic.yml": text("a: 2\n")}).within(700 * time.Millisecond)}},
		{Name: "create keeps some", Env: Env{"BACKUP_KEEP_COUNT": "1"}, Files: web, Steps: []Step{post("/api/backup/create", "")}},
		{Name: "restore", Files: web, Steps: []Step{restore("dynamic.yml"), get("/api/configs"), get("/api/backups")}},
		{Name: "restore and delete a backup made here", Files: Tree{"config/dynamic.yml": text(webConfig)}, Steps: []Step{post("/api/backup/create", ""), post("/api/restore/{dynamic.yml.time 1.bak}", "").change(Tree{"config/dynamic.yml": text("a: 2\n")}).fresh(),
			post("/api/backup/delete/{dynamic.yml.time 1.bak}", ""), get("/api/backups")}},
		{Name: "restore a private file", Files: web.with("config/dynamic.yml", mode(0o600, webConfig)), Steps: []Step{restore("dynamic.yml")}},
		{Name: "restore over a link", Files: web.with("config/dynamic.yml", link("../tmp/real.yml")).with("tmp/real.yml", text(webConfig)), Steps: []Step{restore("dynamic.yml")}},
		{Name: "restore a deleted file", Files: Tree{bak("gone.yml"): text("old: true\n")}, Steps: []Step{restore("gone.yml")}},
		{Name: "restore toml and odd names", Files: Tree{bak("a.toml"): text("a = 1\n"), bak("b.YML"): text("b: 1\n"), bak("c.txt"): text("c"), bak("d.sh"): text("d"), bak("acme.json"): text("{}")},
			Steps: []Step{restore("a.toml"), restore("b.YML"), restore("c.txt"), restore("d.sh"), restore("acme.json")}},
		{Name: "restore the static config", Env: static, Files: Tree{"static/traefik.yml": text(staticConfig), bak("traefik.yml"): text("old: true\n")}, Steps: []Step{restore("traefik.yml")}},
		{Name: "restore one file", Env: single, Files: Tree{"config/routes.yml": text(webConfig), bak("routes.yml"): text("old: true\n"), bak("dynamic.yml"): text("other: true\n")}, Steps: []Step{restore("dynamic.yml"), restore("routes.yml")}},
		{Name: "restore an empty backup", Files: web.with(bak("dynamic.yml"), text("")), Steps: []Step{restore("dynamic.yml")}},
		{Name: "restore what is not there", Files: web, Steps: []Step{restore("other.yml")}},
		{Name: "restore an unreadable backup", Perms: true, Files: web.with(bak("dynamic.yml"), mode(0o000, "x")), Steps: []Step{restore("dynamic.yml")}},
		{Name: "restore without a time in the name", Files: Tree{"config/dynamic.yml": text(webConfig), "backups/backups/dynamic.yml.bak": text("old: true\n")}, Steps: []Step{post("/api/restore/dynamic.yml.bak", "")}},
		{Name: "restore bad names", Files: web, Steps: bad("/api/restore/")},
		{Name: "restore without a backup first", Perms: true, Files: web.with("backups/backups", folder(0o555)), Steps: []Step{restore("dynamic.yml")}},
		{Name: "restore into a read-only folder", Perms: true, Files: web.with("config", folder(0o555)), Steps: []Step{restore("dynamic.yml")}},
		{Name: "restore a store", Also: []string{"restart"}, Env: acme, Files: stores, Docker: docker(204), Steps: []Step{restore("acme.json"), get("/api/backups")}},
		{Name: "restore a store with a signal file", Also: []string{"restart"}, Env: Env{"ACME_JSON_PATH": "{D}/acme", "RESTART_METHOD": "poison-pill", "SIGNAL_FILE_PATH": "{D}/tmp/signal"}, Files: stores, Steps: []Step{restore("acme.json")}},
		{Name: "restore a store without a restart method", Also: []string{"restart"}, Env: Env{"ACME_JSON_PATH": "{D}/acme/acme.json"}, Files: stores, Steps: []Step{restore("acme.json")}},
		{Name: "restore a store from broken JSON", Also: []string{"restart"}, Env: acme, Docker: docker(204), Files: stores.with(bak("acme.json"), text("{broken")), Steps: []Step{restore("acme.json")}},
		{Name: "restore a store from an empty backup", Also: []string{"restart"}, Env: acme, Docker: docker(204), Files: stores.with(bak("acme.json"), text("")), Steps: []Step{restore("acme.json")}},
		{Name: "restore a read-only store", Also: []string{"restart"}, Perms: true, Env: acme, Docker: docker(204), Files: stores.with("acme/acme.json", mode(0o400, store("app.example.test"))), Steps: []Step{restore("acme.json")}},
		{Name: "restore a missing store", Also: []string{"restart"}, Env: acme, Docker: docker(204), Files: Tree{bak("acme.json"): text(store("old.example.test"))}, Steps: []Step{restore("acme.json")}},
		{Name: "restore stores with one name", Also: []string{"restart"}, Env: acme.with("ACME_JSON_PATH", "{D}/one/acme.json,{D}/two/acme.json"), Docker: docker(204),
			Files: Tree{"one/acme.json": mode(0o600, store("one.example.test")), "two/acme.json": mode(0o600, store("two.example.test")), bak("acme.json"): text("{}"), bak("two-acme.json"): text(store("old.example.test"))},
			Steps: []Step{restore("acme.json"), restore("two-acme.json")}},
		{Name: "restore a store when Docker refuses", Also: []string{"restart"}, Env: acme, Files: stores, Docker: docker(500), Steps: []Step{restore("acme.json")}},
		{Name: "restore a store when Docker is down", Also: []string{"restart"}, Env: acme.with("DOCKER_HOST", "tcp://127.0.0.1:1"), Files: stores, Steps: []Step{restore("acme.json")}},
		{Name: "restore a store over the restart limit", Also: []string{"restart"}, Env: acme.with("TMA_RESTART_LIMIT", "1"), Files: stores, Docker: docker(204), Steps: []Step{restore("acme.json"), restore("acme.json").fresh()}},
		{Name: "delete", Files: web, Steps: []Step{post("/api/backup/delete/dynamic.yml.20250101_000000.bak", ""), get("/api/backups"), post("/api/backup/delete/dynamic.yml.20250101_000000.bak", "")}},
		{Name: "delete bad names", Files: web, Steps: bad("/api/backup/delete/")},
		{Name: "delete in a read-only folder", Perms: true, Files: web.with("backups/backups", folder(0o555)), Steps: []Step{post("/api/backup/delete/dynamic.yml.20250101_000000.bak", "")}},
	}
}
