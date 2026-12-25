package agentcorpus

import (
	"fmt"
	"strings"
)

func logsCases() []Case {
	env := Env{"ACCESS_LOG_PATH": "{D}/logs/access.log"}
	many := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "10.0.0.1 - - [03/Feb/2025:04:05:06 +0000] \"GET /%d HTTP/2.0\" 200 12 \"-\" \"-\" %d \"web@file\" 1ms\n", i, i)
		}
		return b.String()
	}
	logs := func(name, content string, paths ...string) Case {
		c := Case{Name: name, Env: env, Files: Tree{"logs/access.log": text(content)}}
		if len(paths) == 0 {
			paths = []string{""}
		}
		for _, p := range paths {
			c.Steps = append(c.Steps, get("/api/traefik/logs"+p))
		}
		return c
	}
	return []Case{
		{Name: "not set", Steps: []Step{get("/api/traefik/logs"), get("/api/traefik/logs?lines=x")}},
		{Name: "missing", Env: env, Steps: []Step{get("/api/traefik/logs")}},
		{Name: "unreadable", Perms: true, Env: env, Files: Tree{"logs/access.log": mode(0o000, "x\n")}, Steps: []Step{get("/api/traefik/logs")}},
		{Name: "a folder", Env: env, Files: Tree{"logs/access.log": folder(0o755)}, Steps: []Step{get("/api/traefik/logs")}},
		{Name: "a link", Env: env, Files: Tree{"logs/access.log": link("real.log"), "logs/real.log": text("a\nb\n")}, Steps: []Step{get("/api/traefik/logs")}},
		logs("empty", ""),
		logs("number of lines", many(250), "", "?lines=1", "?lines=3", "?lines=250", "?lines=999", "?lines=+5", "?lines=%205%20", "?lines=2&lines=4"),
		logs("bad numbers", many(5), "?lines=0", "?lines=-1", "?lines=x", "?lines=", "?lines=1.5", "?lines=99999999999999999999"),
		logs("odd lines", "  spaces around  \n\n\t\nlast is not ended\r\n\xff\xfe broken \xc3\x28\n{\"json\":\"<b>&\u2028\"}\n\x00nul\u00a0\n end"),
		logs("one long line", strings.Repeat("x", 200000)+"\nshort\n", "", "?lines=1"),
		logs("more than one block", many(4000), "?lines=3000", "?lines=5"),
		logs("over the highest number", strings.Repeat("a\n", 50010), "?lines=60000", "?lines=50000"),
	}
}
