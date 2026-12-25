package agentcorpus

func certsCases() []Case {
	list, state := get("/api/traefik/certs"), get("/api/traefik/certs/status")
	drop := func(pairs ...string) Step {
		var out []map[string]string
		for i := 0; i < len(pairs); i += 2 {
			out = append(out, map[string]string{"resolver": pairs[i], "main": pairs[i+1]})
		}
		return post("/api/traefik/certs/delete", object("certs", out))
	}
	one := Env{"ACME_JSON_PATH": "{D}/acme/acme.json"}
	pill := one.with("RESTART_METHOD", "poison-pill", "SIGNAL_FILE_PATH", "{D}/tmp/signal")
	proxy := one.with("RESTART_METHOD", "proxy", "DOCKER_HOST", "tcp://{docker address}", "TRAEFIK_CONTAINER", container)
	two := Tree{"acme/acme.json": mode(0o600, store("app.example.test", "other.example.test"))}
	held := func(name, content string) Case {
		return Case{Name: name, Also: []string{"restart"}, Env: pill, Files: Tree{"acme/acme.json": mode(0o600, content)}, Steps: []Step{list, state, drop("letsencrypt", "app.example.test")}}
	}
	first := drop("letsencrypt", "app.example.test")
	return []Case{
		{Name: "not set", Also: []string{"restart"}, Steps: []Step{list, state, first}},
		{Name: "only commas", Also: []string{"restart"}, Env: Env{"ACME_JSON_PATH": " , ,"}, Steps: []Step{list, state, first}},
		{Name: "read", Env: one, Files: two, Steps: []Step{list, state}},
		{Name: "missing", Also: []string{"restart"}, Env: pill, Steps: []Step{list, state, first}},
		{Name: "unreadable", Also: []string{"restart"}, Perms: true, Env: pill, Files: Tree{"acme/acme.json": mode(0o200, store("app.example.test"))}, Steps: []Step{list, state, first}},
		{Name: "read-only", Also: []string{"restart"}, Perms: true, Env: pill, Files: Tree{"acme/acme.json": mode(0o400, store("app.example.test"))}, Steps: []Step{list, state, first}},
		{Name: "a folder of stores", Env: one.with("ACME_JSON_PATH", "{D}/acme"), Files: Tree{"acme/b.json": mode(0o600, store("b.example.test")), "acme/a.json": mode(0o600, store("a.example.test")), "acme/notes.txt": text("x"), "acme/sub/c.json": text("{}")}, Steps: []Step{list, state}},
		{Name: "an empty folder", Env: one.with("ACME_JSON_PATH", "{D}/acme"), Files: Tree{"acme": folder(0o755)}, Steps: []Step{list, state}},
		{Name: "one good and one missing", Env: one.with("ACME_JSON_PATH", "{D}/acme/acme.json, {D}/none.json"), Files: two, Steps: []Step{list, state}},
		{Name: "a store named twice", Env: one.with("ACME_JSON_PATH", "{D}/acme/acme.json,{D}/acme/acme.json"), Files: two, Steps: []Step{list}},
		held("empty", ""),
		held("only spaces", " \n"),
		held("broken JSON", `{"letsencrypt":`),
		held("a list", `[]`),
		held("null", `null`),
		held("small letters", `{"le":{"certificates":[{"domain":{"main":"app.example.test"}}]},"letsencrypt":{"certificates":[{"domain":{"main":"app.example.test"},"certificate":"bm90IGEgY2VydA=="}]}}`),
		held("odd entries", `{"letsencrypt":{"Certificates":[5,null,{},{"domain":"x"},{"domain":{"main":7,"sans":"y"}},{"domain":{"main":"app.example.test","sans":[1,"z",null]},"certificate":"%%%"}]},"none":null,"text":"x","empty":{"Certificates":null},"list":[]}`),
		held("several resolvers", `{"b":{"Certificates":[{"domain":{"main":"b.example.test"}}]},"a":{"Certificates":[{"domain":{"main":"a.example.test"}}]},"letsencrypt":{"Account":{"Registration":{"body":{"n":12345678901234567890}}},"Certificates":[{"domain":{"main":"app.example.test"}},{"domain":{"main":"app.example.test"}}]}}`),
		{Name: "delete", Also: []string{"restart"}, Env: proxy, Files: two, Docker: docker(204), Steps: []Step{state, first, list, first}},
		{Name: "delete with a signal file", Also: []string{"restart"}, Env: pill, Files: two, Steps: []Step{first}},
		{Name: "delete with a signal file that is not set", Also: []string{"restart"}, Env: one.with("RESTART_METHOD", "poison-pill"), Files: two, Steps: []Step{state, first}},
		{Name: "delete without a restart method", Also: []string{"restart"}, Env: one, Files: two, Steps: []Step{first}},
		{Name: "delete with nothing chosen", Also: []string{"restart"}, Env: pill, Files: two, Steps: []Step{post("/api/traefik/certs/delete", ""), post("/api/traefik/certs/delete", "{}"), post("/api/traefik/certs/delete", `{"certs":[]}`), post("/api/traefik/certs/delete", `{"certs":"x"}`)}},
		{Name: "delete what is not there", Also: []string{"restart"}, Env: pill, Files: two, Steps: []Step{drop("letsencrypt", "none.example.test"), drop("other", "app.example.test"), drop("letsencrypt", "")}},
		{Name: "delete from two stores", Also: []string{"restart"}, Env: pill.with("ACME_JSON_PATH", "{D}/one/acme.json,{D}/two/acme.json"),
			Files: Tree{"one/acme.json": mode(0o600, store("app.example.test")), "two/acme.json": mode(0o644, store("app.example.test", "b.example.test"))}, Steps: []Step{drop("letsencrypt", "app.example.test", "letsencrypt", "b.example.test")}},
		{Name: "delete with one broken store", Also: []string{"restart"}, Env: pill.with("ACME_JSON_PATH", "{D}/acme"), Files: Tree{"acme/a.json": mode(0o600, store("app.example.test")), "acme/b.json": mode(0o600, "{")}, Steps: []Step{first}},
		{Name: "delete without a backup", Also: []string{"restart"}, Env: pill, Files: two.with("backups/backups", text("x")), Steps: []Step{first}},
		{Name: "delete through a link", Also: []string{"restart"}, Env: pill, Files: Tree{"acme/acme.json": link("real.json"), "acme/real.json": mode(0o600, store("app.example.test"))}, Steps: []Step{first}},
		{Name: "delete when Docker is down", Also: []string{"restart"}, Env: proxy.with("DOCKER_HOST", "tcp://127.0.0.1:1"), Files: two, Steps: []Step{first}},
		{Name: "delete when the restart fails", Also: []string{"restart"}, Env: proxy, Files: two, Docker: docker(500), Steps: []Step{first, get("/api/static/status")}},
		{Name: "delete over the restart limit", Also: []string{"restart"}, Env: pill.with("TMA_RESTART_LIMIT", "1"), Files: two, Steps: []Step{drop("letsencrypt", "none"), first, drop("letsencrypt", "other.example.test")}},
	}
}
