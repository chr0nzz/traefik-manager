package agentcorpus

func gitCases() []Case {
	on := Env{"GIT_BACKUP_ENABLED": "true", "GIT_BACKUP_REPO": "{git}", "GIT_BACKUP_COMMIT_MESSAGE": "saved: {action}"}
	hand := on.with("GIT_BACKUP_AUTO_PUSH", "false")
	static := hand.with("STATIC_CONFIG_PATH", "{D}/static/traefik.yml")
	single := hand.with("CONFIG_PATH", "{D}/config/routes.yml")
	state, push, log := get("/api/backup/git/status"), post("/api/backup/git/push", ""), get("/api/backup/git/commits")
	diff := func(sha string) Step { return get("/api/backup/git/commit/" + sha + "/diff") }
	restore := func(sha string) Step { return post("/api/backup/git/restore/"+sha, "") }
	test := func(kv ...any) Step { return post("/api/backup/git/test", object(kv...)) }
	web := Tree{"config/dynamic.yml": text(webConfig)}
	past := []Commit{
		{Message: "first", Files: map[string]string{"dynamic/dynamic.yml": "a: 1\n", "static/traefik.yml": "s: 1\n", "README.md": "hello\n"}},
		{Message: "second | with a bar", Files: map[string]string{"dynamic/dynamic.yml": "a: 2\n", "dynamic/more.yaml": "m: 1\n", "dynamic/old.toml": "t = 1\n", "static/traefik.yml": "s: 2\n", "README.md": "hello\n"}},
		{Message: "third", Files: map[string]string{"dynamic/dynamic.yml": "a: 3 # \u00fc\n", "dynamic/more.yaml": "m: 1\n", "static/traefik.yml": "s: 2\n", "README.md": "hello\n"}},
	}
	cloned := &Remote{Commits: past, Clone: true}
	locked := &Remote{User: "someone", Token: "made-up-token"}
	with := func(files map[string]string, links map[string]string) *Remote {
		return &Remote{Clone: true, Commits: []Commit{{Message: "only", Files: files, Links: links}}}
	}
	bad := []Step{}
	for _, sha := range []string{"x", "HEAD", "abc", "ABCDEF1", "{commit 1}0", "..%2Fx", "--all", "main", "{commit 1}%5E"} {
		bad = append(bad, diff(sha), restore(sha))
	}
	return []Case{
		{Name: "not set", Files: web, Steps: []Step{state, push, log, diff("abcdef1"), restore("abcdef1"), test(), remove("/api/backup/git/repo")}},
		{Name: "set but never used", Files: web, Env: hand, Git: &Remote{}, Steps: []Step{state, log, diff("abcdef1"), restore("abcdef1")}},
		{Name: "bad kinds of address", Env: hand.with("GIT_BACKUP_REPO", "/srv/repo.git"), Steps: []Step{push, test(), test("repo_url", "file:///srv/repo.git"), test("repo_url", "ext::sh -c id"), test("repo_url", "git@host.test:repo.git"), test("repo_url", "-oProxyCommand=id")}},
		{Name: "addresses that are not allowed", Env: hand.with("GIT_BACKUP_REPO", "http://169.254.169.254/repo.git"), Files: web, Steps: []Step{push, test(), test("repo_url", "https://0.0.0.0/x"), test("repo_url", "ssh://[fe80::1]/x"), test("repo_url", "git://224.0.0.1/x"),
			test("repo_url", "https://[fe80::1%25eth0]/x"), test("repo_url", "http:///x"), test("repo_url", "http://a@b@127.0.0.1/x")}},
		{Name: "down", Env: hand.with("GIT_BACKUP_REPO", "http://127.0.0.1:1/repo.git"), Files: web, Steps: []Step{push, test(), state, log}},
		{Name: "first push to an empty repository", Files: web.with("config/b.yaml", text(otherConfig)).with("config/notes.txt", text("x")).with("config/.hidden.yml", text("h: 1\n")).with("config/t.toml", text("t = 1\n")).with("config/U.YML", text("u: 1\n")).with("config/sub/c.yml", text("c: 1\n")), Env: hand, Git: &Remote{},
			Steps: []Step{push, state, log, diff("{commit 1}")}},
		{Name: "push onto a history", Files: web, Env: static, Git: &Remote{Commits: past}, Steps: []Step{push, push, log}},
		{Name: "push with a static config", Files: web.with("static/traefik.yml", text(staticConfig)), Env: static, Git: &Remote{}, Steps: []Step{push}},
		{Name: "push with one config file", Files: Tree{"config/routes.yml": text(webConfig), "config/b.yml": text("b: 1\n")}, Env: single, Git: &Remote{}, Steps: []Step{push}},
		{Name: "push with nothing to save", Env: hand, Git: &Remote{}, Steps: []Step{push, state}},
		{Name: "push twice", Files: web, Env: hand, Git: &Remote{}, Steps: []Step{push, push, push.change(Tree{"config/dynamic.yml": text("a: 2\n")}), push.delete("config/dynamic.yml")}},
		{Name: "push with a message", Files: web, Env: hand, Git: &Remote{}, Steps: []Step{post("/api/backup/git/push", `{"message":" my <own> words "}`)}},
		{Name: "push with the usual message", Files: web, Env: hand.with("GIT_BACKUP_COMMIT_MESSAGE", ""), Git: &Remote{}, Steps: []Step{push}},
		{Name: "push with a bad body", Files: web, Env: hand, Git: &Remote{}, Steps: []Step{post("/api/backup/git/push", `{"message":`)}},
		{Name: "push to another branch", Files: web, Env: hand.with("GIT_BACKUP_BRANCH", "agents/one"), Git: &Remote{Commits: past}, Steps: []Step{push, state}},
		{Name: "push when the backup is off", Files: web, Env: hand.with("GIT_BACKUP_ENABLED", "false"), Git: &Remote{}, Steps: []Step{push, state}},
		{Name: "push after someone else", Files: web, Env: hand, Git: cloned, Steps: []Step{push, log}},
		{Name: "push without the stores and links", Files: web.with("config/acme.yml", text("secret: 1\n")).with("config/link.yml", link("dynamic.yml")).with("config/away.yml", link("../tmp/away")).with("tmp/away", text("away: 1\n")), Env: hand.with("ACME_JSON_PATH", "{D}/config/acme.yml"), Git: &Remote{}, Steps: []Step{push}},
		{Name: "push over links in the repository", Files: web, Env: hand, Git: &Remote{Clone: true, Commits: []Commit{{Message: "links", Links: map[string]string{"dynamic": "../../../tmp", "static": "/tmp"}}}}, Steps: []Step{push}},
		{Name: "push over a linked file in the repository", Files: web, Env: hand, Git: with(nil, map[string]string{"dynamic/dynamic.yml": "../../../../tmp/victim"}), Steps: []Step{push}},
		{Name: "push into a folder without a clone", Files: web.with("backups/git-repo/left.txt", text("x")), Env: hand, Git: &Remote{}, Steps: []Step{push}},
		{Name: "push with a sign-in", Files: web, Env: hand.with("GIT_BACKUP_USERNAME", "someone", "GIT_BACKUP_TOKEN", "made-up-token"), Git: locked, Steps: []Step{push, test()}},
		{Name: "push with a wrong token", Files: web, Env: hand.with("GIT_BACKUP_USERNAME", "someone", "GIT_BACKUP_TOKEN", "wrong-made-up"), Git: locked, Steps: []Step{push, test()}},
		{Name: "push without a sign-in", Files: web, Env: hand, Git: locked, Steps: []Step{push, test()}},
		{Name: "push that is not allowed", Files: web, Env: hand, Git: &Remote{Commits: past, Clone: true, ReadOnly: true}, Steps: []Step{push, state, test()}},
		{Name: "a broken server", Files: web, Env: hand, Git: &Remote{Status: 500}, Steps: []Step{push, test()}},
		{Name: "a repository that moved", Files: web, Env: hand, Git: &Remote{Moved: true}, Steps: []Step{push, test()}},
		{Name: "an address that holds the token", Files: web, Env: hand.with("GIT_BACKUP_REPO", "http://{git address}/made-up-token.git", "GIT_BACKUP_TOKEN", "made-up-token"), Git: &Remote{}, Steps: []Step{push, test()}},
		{Name: "a server that redirects", Files: web, Env: hand, Git: &Remote{Status: 302}, Steps: []Step{test()}},
		{Name: "test", Env: hand, Git: &Remote{Commits: past}, Steps: []Step{test(), post("/api/backup/git/test", ""), test("repo_url", "http://127.0.0.1:1/x.git"), test("repo_url", "http://{git address}/none.git")}},
		{Name: "test with other credentials", Env: hand.with("GIT_BACKUP_USERNAME", "someone", "GIT_BACKUP_TOKEN", "wrong-made-up"), Git: locked, Steps: []Step{test("token", "made-up-token"), test("username", "other", "token", "made-up-token"), test("repo_url", "http://{git address}/other.git"), test("repo_url", "{git}/")}},
		{Name: "history", Env: hand, Git: cloned, Steps: []Step{state, log, diff("{commit 1}"), diff("{commit 2}"), diff("{commit 3 short}"), diff("0123456789")}},
		{Name: "bad commits", Files: web, Env: hand, Git: cloned, Steps: bad},
		{Name: "restore a folder", Files: web, Env: static, Git: cloned, Steps: []Step{restore("{commit 2}")}},
		{Name: "restore the static config too", Files: web.with("static/traefik.yml", mode(0o600, staticConfig)), Env: static, Git: cloned, Steps: []Step{restore("{commit 1 short}")}},
		{Name: "restore one file", Files: Tree{"config/routes.yml": text(webConfig)}, Env: single, Git: with(map[string]string{"dynamic/routes.yml": "r: 1\n", "dynamic/dynamic.yml": "d: 1\n"}, nil), Steps: []Step{restore("{commit 1}")}},
		{Name: "restore one file the commit does not hold", Files: Tree{"config/routes.yml": text(webConfig)}, Env: single, Git: cloned, Steps: []Step{restore("{commit 1}")}},
		{Name: "restore a file at the top", Files: Tree{"config/routes.yml": text(webConfig)}, Env: single, Git: with(map[string]string{"routes.yml": "top: 1\n"}, nil), Steps: []Step{restore("{commit 1}")}},
		{Name: "restore odd names", Files: web, Env: hand, Git: with(map[string]string{"dynamic/a.yml": "a: 1\n", "dynamic/sub/b.yml": "b: 1\n", "dynamic/c.txt": "c\n", "dynamic/d..e.yml": "d: 1\n", "dynamic/f.TOML": "f = 1\n"}, nil), Steps: []Step{restore("{commit 1}")}},
		{Name: "restore an empty file", Files: web, Env: hand, Git: with(map[string]string{"dynamic/dynamic.yml": ""}, nil), Steps: []Step{restore("{commit 1}")}},
		{Name: "restore a link", Files: web, Env: hand, Git: with(nil, map[string]string{"dynamic/dynamic.yml": "/etc/hostname"}), Steps: []Step{restore("{commit 1}")}},
		{Name: "restore over a link", Files: Tree{"config/dynamic.yml": link("../tmp/real.yml"), "tmp/real.yml": text(webConfig)}, Env: hand, Git: cloned, Steps: []Step{restore("{commit 1}")}},
		{Name: "restore the same content", Files: Tree{"config/dynamic.yml": text("a: 1")}, Env: hand, Git: cloned, Steps: []Step{restore("{commit 1}")}},
		{Name: "restore an unknown commit", Files: web, Env: hand, Git: cloned, Steps: []Step{restore("0123456789")}},
		{Name: "restore without a backup", Files: web.with("backups/backups", text("x")), Env: hand, Git: cloned, Steps: []Step{restore("{commit 1}")}},
		{Name: "restore into a read-only folder", Perms: true, Files: web.with("config", folder(0o555)), Env: hand, Git: cloned, Steps: []Step{restore("{commit 1}")}},
		{Name: "forget the clone", Files: web, Env: hand, Git: cloned, Steps: []Step{remove("/api/backup/git/repo"), state, log, remove("/api/backup/git/repo")}},
		{Name: "forget a clone that cannot be removed", Perms: true, Files: Tree{"backups": folder(0o555)}, Env: hand, Git: cloned, Steps: []Step{remove("/api/backup/git/repo")}},
		{Name: "a config save pushes", Files: web, Env: on, Git: &Remote{}, Steps: []Step{save("dynamic.yml", "a: 1\n").wait("push"), state}},
		{Name: "a raw save pushes", Files: web, Env: on, Git: &Remote{}, Steps: []Step{post("/api/routes/web/raw", object("content", webConfig)).wait("push"), log}},
		{Name: "a static save does not push", Files: web.with("static/traefik.yml", text("a: 1\n")), Env: on.with("STATIC_CONFIG_PATH", "{D}/static/traefik.yml"), Git: &Remote{}, Steps: []Step{post("/api/static", `{"content":"a: 2\n"}`).wait("idle"), state}},
		{Name: "a config save with nothing new", Env: on, Git: with(map[string]string{"dynamic/dynamic.yml": "a: 1\n"}, nil), Steps: []Step{save("dynamic.yml", "a: 1\n").wait("idle"), log}},
		{Name: "a config save whose push fails", Files: web, Env: on, Git: &Remote{Status: 500}, Steps: []Step{save("dynamic.yml", "a: 1\n").wait("event:auto-push failed")}},
		{Name: "a config save without auto-push", Files: web, Env: hand, Git: &Remote{}, Steps: []Step{save("dynamic.yml", "a: 1\n").wait("idle")}},
		{Name: "a config save when the backup is off", Files: web, Env: on.with("GIT_BACKUP_ENABLED", "no"), Git: &Remote{}, Steps: []Step{save("dynamic.yml", "a: 1\n").wait("idle")}},
	}
}
