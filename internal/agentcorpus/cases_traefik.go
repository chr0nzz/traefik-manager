package agentcorpus

import (
	"fmt"
	"strings"
	"time"
)

func traefikCases() []Case {
	ok := Script{
		"GET /api/overview":     body(`{"http":{"routers":{"total":3,"warnings":0,"errors":1}},"features":{"tracing":""},"providers":["File"]}`),
		"GET /api/version":      body(`{"Version":"3.8.3","Codename":"made-up","startDate":"2025-02-03T04:05:06Z"}`),
		"GET /api/entrypoints":  body(`[{"address":":80","name":"web"},{"address":":443","name":"websecure","http":{"tls":{}}}]`),
		"GET /api/http/routers": body(`[{"name":"web@file","rule":"Host(` + "`<a>&b`" + `)","priority":12345678901234567890,"status":"enabled"},{"name":"b@docker"}]`),
		"GET /api/tcp/routers":  body(`[{"name":"db@file"}]`), "GET /api/udp/routers": body(`[{"name":"dns@file"}]`),
		"GET /api/http/services": body(`[{"name":"web@file","serverStatus":{"http://10.0.0.5:80":"UP"}}]`), "GET /api/tcp/services": body(`[{"name":"db@file"}]`), "GET /api/udp/services": body(`[]`),
		"GET /api/http/middlewares": body(`[{"name":"auth@file","type":"basicauth"}]`), "GET /api/tcp/middlewares": body(`[{"name":"allow@file"}]`),
	}
	all := []Step{get("/api/traefik/overview"), get("/api/traefik/version"), get("/api/traefik/entrypoints"), get("/api/traefik/routers"), get("/api/traefik/services"), get("/api/traefik/middlewares"), get("/api/traefik/router/http/web@file")}
	every := func(name string, r Reply) Case {
		return Case{Name: name, Traefik: &Service{Script: Script{"*": {r}}}, Steps: all}
	}
	lists := []Step{get("/api/traefik/routers"), get("/api/traefik/services"), get("/api/traefik/middlewares")}
	oneBad := func(name, proto string, r []Reply) Case {
		return Case{Name: name, Traefik: &Service{Script: ok.with(Script{"GET /api/" + proto + "/routers": r, "GET /api/" + proto + "/services": r, "GET /api/" + proto + "/middlewares": r})}, Steps: lists}
	}
	page := func(from, n int, next string) []Reply {
		var items []string
		for i := range n {
			items = append(items, fmt.Sprintf(`{"name":"r%d@file"}`, from+i))
		}
		return []Reply{{Header: map[string]string{"X-Next-Page": next}, Body: "[" + strings.Join(items, ",") + "]"}}
	}
	paged := func(second []Reply) Script {
		return ok.with(Script{
			"GET /api/http/routers?per_page=1000": page(0, 3, "2"), "GET /api/http/routers?per_page=1000&page=2": second, "GET /api/http/routers?per_page=1000&page=3": page(6, 1, "1"),
			"GET /api/tcp/services?per_page=1000": page(0, 2, "2"), "GET /api/tcp/services?per_page=1000&page=2": second, "GET /api/tcp/services?per_page=1000&page=3": page(6, 1, "1"),
			"GET /api/tcp/middlewares?per_page=1000": page(0, 2, "2"), "GET /api/tcp/middlewares?per_page=1000&page=2": second, "GET /api/tcp/middlewares?per_page=1000&page=3": page(6, 1, "1"),
			"GET /api/entrypoints?per_page=1000": page(0, 2, "2"),
		})
	}
	var names []Step
	for _, n := range []string{"http/web@file", "tcp/db@file", "udp/dns@file", "HTTP/web@file", "other/web@file", "http/a%20b@file", "http/a%2Fb@file", "http/a/b@file", "http/a%3Fb@file", "http/a%23b", "http/a%25b", "http/caf%C3%A9@file",
		"http/a:b@c&d=e+f$g", "http/a;b,c", "http/%22x%22", "http/", "http", "", "http/%2E", "http/%2E%2E", "http/..%2Fversion", "http/x?y=1"} {
		names = append(names, get("/api/traefik/router/"+n))
	}
	return []Case{
		{Name: "all is well", Traefik: &Service{Script: ok}, Steps: all},
		{Name: "a query is not passed on", Traefik: &Service{Script: ok}, Steps: []Step{get("/api/traefik/overview?x=1"), get("/api/traefik/routers?page=2&per_page=1"), get("/api/traefik/entrypoints?per_page=1")}},
		{Name: "router names", Traefik: &Service{Script: Script{"*": body(`{"name":"found"}`)}}, Steps: names},
		{Name: "user and password", Env: Env{"TRAEFIK_API_USER": "admin", "TRAEFIK_API_PASSWORD": "made-up:pass"}, Traefik: &Service{Script: ok}, Steps: all},
		{Name: "debug log", Env: Env{"TMA_DEBUG": "true", "TRAEFIK_API_URL": "http://127.0.0.1:1"}, Steps: all},
		{Name: "a user without a password", Env: Env{"TRAEFIK_API_USER": "admin"}, Traefik: &Service{Script: ok}, Steps: all[:1]},
		{Name: "a password without a user", Env: Env{"TRAEFIK_API_PASSWORD": "made-up"}, Traefik: &Service{Script: ok}, Steps: all[:1]},
		{Name: "a slash at the end of the address", Env: Env{"TRAEFIK_API_URL": "{traefik}//"}, Traefik: &Service{Script: ok}, Steps: all},
		{Name: "an address with a path", Env: Env{"TRAEFIK_API_URL": "{traefik}/base/"}, Traefik: &Service{Script: Script{"GET /base/api/overview": body(`{"ok":1}`), "GET /base/api/http/routers": body("[]")}}, Steps: all},
		{Name: "a bad address", Env: Env{"TRAEFIK_API_URL": "http://[bad"}, Steps: all},
		{Name: "an address without a scheme", Env: Env{"TRAEFIK_API_URL": "127.0.0.1:1"}, Steps: all},
		{Name: "down", Env: Env{"TRAEFIK_API_URL": "http://127.0.0.1:1"}, Steps: all},
		every("not found", Reply{Status: 404, Body: "404 page not found\n"}),
		every("sign-in needed", Reply{Status: 401, Header: map[string]string{"WWW-Authenticate": "Basic realm=traefik", "Set-Cookie": "a=b"}, Body: "401 Unauthorized\n"}),
		every("a server error", Reply{Status: 503, Body: `{"error":"starting"}`}),
		every("no content", Reply{Status: 204}),
		every("a redirect", Reply{Status: 302, Header: map[string]string{"Location": "http://127.0.0.1:1/login"}}),
		every("an empty answer", Reply{}),
		every("HTML", Reply{Header: map[string]string{"Content-Type": "text/html"}, Body: "<html>hello</html>"}),
		every("half an answer", Reply{Body: `[{"name":"a"`, Cut: true}),
		every("a lost connection", Reply{Drop: true}),
		every("an object", Reply{Body: `{"name":"a"}`}),
		every("null", Reply{Body: "null"}),
		every("slow", Reply{Body: "[]", Wait: 1200 * time.Millisecond}),
		{Name: "no answer", Traefik: &Service{Script: Script{"*": {{Hang: true}}}}, Steps: []Step{get("/api/traefik/overview"), get("/api/traefik/routers")}},
		oneBad("http lists fail", "http", status(500, "x")),
		oneBad("tcp lists fail", "tcp", status(500, "x")),
		oneBad("udp lists fail", "udp", status(404, "x")),
		oneBad("tcp lists are cut", "tcp", []Reply{{Body: "[{", Cut: true}}),
		oneBad("udp lists are no list", "udp", body(`{"a":1}`)),
		oneBad("tcp lists are broken", "tcp", body(`[{"a":`)),
		{Name: "several pages", Traefik: &Service{Script: paged(page(3, 3, "3"))}, Steps: append(lists, get("/api/traefik/entrypoints"))},
		{Name: "the second page fails", Traefik: &Service{Script: paged(status(500, "x"))}, Steps: lists},
		{Name: "the second page is broken", Traefik: &Service{Script: paged(body("{"))}, Steps: lists},
		{Name: "the second page is empty", Traefik: &Service{Script: paged(page(0, 0, "3"))}, Steps: lists},
		{Name: "the next page is the same", Traefik: &Service{Script: paged(page(3, 1, "2"))}, Steps: lists},
		{Name: "TLS that is not trusted", Traefik: &Service{Script: ok, TLS: true}, Steps: all[:4]},
		{Name: "TLS that is not checked", Env: Env{"TRAEFIK_INSECURE_SKIP_VERIFY": "true"}, Traefik: &Service{Script: ok, TLS: true}, Steps: all},
		{Name: "a proxy in the environment", Env: Env{"HTTP_PROXY": "{proxy}", "http_proxy": "{proxy}"}, Traefik: &Service{Script: ok}, Proxy: &Service{Script: Script{}}, Steps: all[:1]},
	}
}
