package agentcorpus

import (
	"strings"
	"time"
)

func save(name, content string) Step {
	return post("/api/configs", object("name", name, "content", content))
}

const newConfig = "http:\n  routers: {}\n"

func overLimit(limit int) string {
	b := save("dynamic.yml", "").Body
	return strings.Replace(b, `"content":"`, `"content":"`+strings.Repeat("x", limit+1-len(b)), 1)
}

func configsCases() []Case {
	single := Env{"CONFIG_PATH": "{D}/config/routes.yml"}
	web := Tree{"config/dynamic.yml": text(webConfig)}
	var badNames []Step
	for _, name := range []string{"", ".", "..", "../x.yml", "a/b.yml", "/etc/x.yml", `a\b.yml`, "a..b.yml", "x.txt", "x", "x.yml.bak", "x.YML", "x.toml", "acme.json", "x.yml\x00", " x.yml ", "\u00fc.yml/"} {
		badNames = append(badNames, save(name, newConfig))
	}
	return []Case{
		{Name: "read a folder", Files: Tree{"config/b.yml": text(webConfig), "config/a.yaml": text(otherConfig), "config/notes.txt": text("x"), "config/x.toml": text("a = 1"), "config/.hidden.yml": text("a: 1\n"),
			"config/sub/c.yml": text("a: 1\n"), "config/folder.yml": folder(0o755), "config/empty.yml": text(""), "config/broken.yml": text("a: [\n"), "config/UPPER.YML": text("a: 1\n"),
			"config/link.yml": link("b.yml"), "config/away.yml": link("../tmp/away"), "tmp/away": text("away: true\n"), "config/dangling.yml": link("nowhere"), "config/latin.yml": text("a: \xfc\n"),
			"config/templates.yml": text("a: {{ env \"X\" }}\n# <b> & \u2028\n"), "config/crlf.yml": text("a: 1\r\nb: 2\r\n")}, Steps: []Step{get("/api/configs")}},
		{Name: "read an empty folder", Steps: []Step{get("/api/configs")}},
		{Name: "read a missing folder", Env: Env{"CONFIG_PATH": "{D}/none"}, Steps: []Step{get("/api/configs")}},
		{Name: "read a folder with an unreadable file", Perms: true, Files: web.with("config/secret.yml", mode(0o000, webConfig)), Steps: []Step{get("/api/configs")}},
		{Name: "read an unreadable folder", Perms: true, Files: web.with("config", folder(0o300)), Steps: []Step{get("/api/configs")}},
		{Name: "read one file", Env: single, Files: Tree{"config/routes.yml": text(webConfig), "config/b.yml": text("b: 1\n")}, Steps: []Step{get("/api/configs")}},
		{Name: "read one missing file", Env: single, Steps: []Step{get("/api/configs")}},
		{Name: "read one unreadable file", Perms: true, Env: single, Files: Tree{"config/routes.yml": mode(0o000, webConfig)}, Steps: []Step{get("/api/configs")}},
		{Name: "write a new file", Files: web, Steps: []Step{save("new.yml", newConfig), get("/api/configs")}},
		{Name: "write a new yaml file", Steps: []Step{save("new.yaml", "a: \u00fc <&> \u2028\n")}},
		{Name: "replace a file", Files: web, Steps: []Step{save("dynamic.yml", newConfig), get("/api/configs")}},
		{Name: "replace a private file", Files: Tree{"config/dynamic.yml": mode(0o600, webConfig)}, Steps: []Step{save("dynamic.yml", newConfig)}},
		{Name: "replace a link", Files: Tree{"config/dynamic.yml": link("../tmp/real.yml"), "tmp/real.yml": text(webConfig)}, Steps: []Step{save("dynamic.yml", newConfig)}},
		{Name: "write an empty file", Files: web, Steps: []Step{save("dynamic.yml", "")}},
		{Name: "write broken YAML", Files: web, Steps: []Step{save("dynamic.yml", "a: [\n")}},
		{Name: "write without content", Files: web, Steps: []Step{post("/api/configs", `{"name":"dynamic.yml"}`)}},
		{Name: "bad names", Files: web, Steps: badNames},
		{Name: "bad bodies", Files: web, Steps: []Step{post("/api/configs", ""), post("/api/configs", "{"), post("/api/configs", "[]"), post("/api/configs", `{"name":5}`), post("/api/configs", `null`),
			post("/api/configs", `{"NAME":"upper.yml","Content":"a: 1\n"}`), post("/api/configs", `{"name":"trailing.yml","content":"a: 1\n"} x`)}},
		{Name: "a chunked body over the limit", Env: Env{"TMA_MAX_BODY_MB": "1"}, Files: web, Steps: []Step{{Do: "POST /api/configs", Body: overLimit(1 << 20), Chunked: true}}},
		{Name: "write where a folder is", Files: web.with("config/sub.yml", folder(0o755)), Steps: []Step{save("sub.yml", newConfig)}},
		{Name: "write into a read-only folder", Perms: true, Files: web.with("config", folder(0o555)), Steps: []Step{save("dynamic.yml", newConfig), save("new.yml", newConfig)}},
		{Name: "write over an unreadable file", Perms: true, Files: Tree{"config/dynamic.yml": mode(0o200, webConfig)}, Steps: []Step{save("dynamic.yml", newConfig)}},
		{Name: "no backup possible", Files: web.with("backups/backups", text("not a folder\n")), Steps: []Step{save("dynamic.yml", newConfig), save("new.yml", newConfig)}},
		{Name: "no backup possible in a read-only folder", Perms: true, Files: web.with("backups/backups", folder(0o555)), Steps: []Step{save("dynamic.yml", newConfig)}},
		{Name: "two writes in one second", Files: web, Steps: []Step{save("dynamic.yml", "a: 1\n").fresh(), save("dynamic.yml", "a: 2\n").within(700 * time.Millisecond)}},
		{Name: "two writes in two seconds", Files: web, Steps: []Step{save("dynamic.yml", "a: 1\n"), save("dynamic.yml", "a: 2\n").fresh()}},
		{Name: "only some backups are kept", Env: Env{"BACKUP_KEEP_COUNT": "2"}, Files: Tree{"config/dynamic.yml": text(webConfig), "backups/backups/dynamic.yml.20250101_000000.bak": text("1"),
			"backups/backups/dynamic.yml.20250102_000000.bak": text("2"), "backups/backups/dynamic.yml.20250103_000000.bak": text("3"), "backups/backups/other.yml.20250101_000000.bak": text("4"),
			"backups/backups/dynamic.yml.notes": text("5")}, Steps: []Step{save("dynamic.yml", newConfig)}},
		{Name: "one file: write it", Env: single, Files: Tree{"config/routes.yml": text(webConfig)}, Steps: []Step{save("routes.yml", newConfig)}},
		{Name: "one file: other names", Env: single, Files: Tree{"config/routes.yml": text(webConfig)}, Steps: []Step{save("dynamic.yml", newConfig), save("", newConfig), save("../routes.yml", newConfig), save("ROUTES.yml", newConfig)}},
		{Name: "one file: it is missing", Env: single, Steps: []Step{save("routes.yml", newConfig), save("dynamic.yml", newConfig)}},
		{Name: "one file: a link", Env: single, Files: Tree{"config/routes.yml": link("../tmp/real.yml"), "tmp/real.yml": text(webConfig)}, Steps: []Step{get("/api/configs"), save("routes.yml", newConfig)}},
		{Name: "a missing folder", Env: Env{"CONFIG_PATH": "{D}/none"}, Steps: []Step{save("dynamic.yml", newConfig), save("none", newConfig)}},
	}
}
