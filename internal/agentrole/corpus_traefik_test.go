package agentrole

import (
	"fmt"
	"strings"
)

const (
	shortTexts = "detail holds the short texts of reach, without addresses"
	noJSON     = "an answer of Traefik that is not JSON is an error, never an empty 200"
	allLists   = "services and middlewares say if the lists are complete"

	webService  = `{"name":"web@file","serverStatus":{"http://10.0.0.5:80":"UP"}}`
	authHTTP    = `{"name":"auth@file","type":"basicauth"}`
	someRouters = `[{"name":"web@file","priority":12345678901234567890,"rule":"Host(` + "`<a>&b`" + `)","status":"enabled"},{"name":"b@docker"}]`
)

func quoted(text string) string { return strings.ReplaceAll(text, `"`, `\"`) }

func proxyFailure(code, before, text string) string {
	text = quoted(text)
	return fmt.Sprintf(`{"code":"%s","error":"%s: %s","ok":false,"params":{"detail":"%s"}}`, code, before, text, text)
}

func listFailure(address, text string) string {
	text = quoted(text)
	return fmt.Sprintf(`{"code":"traefik_unavailable_at","error":"traefik unavailable at %s: %s","ok":false,"params":{"detail":"%s","url":"%s"}}`, address, text, text, address)
}

func failures(steps int, address, code, before, text string) map[string]string {
	now := map[string]string{}
	for i := 1; i <= steps; i++ {
		now[fmt.Sprint(i, ".body")] = proxyFailure(code, before, text)
		if i >= 4 && i <= 6 {
			now[fmt.Sprint(i, ".body")] = listFailure(address, text)
		}
	}
	return now
}

func unreachable(steps int, address, text string) map[string]string {
	return failures(steps, address, "traefik_unavailable", "traefik unavailable", text)
}

func notJSON(text string) map[string]string {
	now := unreachable(7, "http://<traefik>", "the answer is not JSON ("+text+")")
	for i := 1; i <= 7; i++ {
		now[fmt.Sprint(i, ".status")] = "502"
	}
	now["6.sent"] = "traefik GET /api/http/middlewares?per_page=1000 | User-Agent: traefik-manager-agent/<version>"
	return now
}

func lists(first int, complete [2]bool, http, tcp, udp, httpMiddlewares, tcpMiddlewares string) map[string]string {
	return map[string]string{
		fmt.Sprint(first, ".body"):   fmt.Sprintf(`{"complete":%v,"http":%s,"tcp":%s,"udp":%s}`, complete[0], http, tcp, udp),
		fmt.Sprint(first+1, ".body"): fmt.Sprintf(`{"complete":%v,"http":%s,"tcp":%s}`, complete[1], httpMiddlewares, tcpMiddlewares),
	}
}

func routerList(numbers ...int) string {
	var out []string
	for _, n := range numbers {
		out = append(out, fmt.Sprintf(`{"name":"r%d@file"}`, n))
	}
	return "[" + strings.Join(out, ",") + "]"
}

func init() {
	yes, no := [2]bool{true, true}, [2]bool{false, false}
	web, auth := "["+webService+"]", "["+authHTTP+"]"
	db, allow := `[{"name":"db@file"}]`, `[{"name":"allow@file"}]`
	add := func(why string, now map[string]string, cases ...string) {
		for i := range cases {
			cases[i] = "traefik/" + cases[i]
		}
		differences = append(differences, difference{cases: cases, why: why, now: now})
	}
	add(allLists, lists(5, yes, web, db, "[]", auth, allow), "all is well", "user and password", "a slash at the end of the address", "TLS that is not checked")
	add(allLists, lists(5, yes, "[]", "[]", "[]", "[]", "[]"), "null", "slow")
	add(allLists, lists(5, yes, `{"name":"a"}`, `{"name":"a"}`, `{"name":"a"}`, `{"name":"a"}`, `{"name":"a"}`), "an object")
	add(allLists, lists(2, yes, web, db, `{"a":1}`, auth, allow), "udp lists are no list")
	add(allLists, lists(2, no, web, "[]", "[]", auth, "[]"), "tcp lists fail", "tcp lists are cut", "tcp lists are broken", "the second page fails", "the second page is broken")
	add(allLists, lists(2, [2]bool{false, true}, web, db, "[]", auth, allow), "udp lists fail")
	add(allLists, lists(2, yes, web, routerList(0, 1, 3, 4, 5, 6), "[]", auth, routerList(0, 1, 3, 4, 5, 6)), "several pages")
	add(allLists, lists(2, yes, web, routerList(0, 1, 3), "[]", auth, routerList(0, 1, 3)), "the next page is the same")
	add(allLists, lists(2, yes, web, routerList(0, 1), "[]", auth, routerList(0, 1)), "the second page is empty")

	add(shortTexts, unreachable(7, "http://127.0.0.1:1", "connection refused"), "down", "debug log")
	add(shortTexts, unreachable(7, "http://<traefik>", "connection closed without a response"), "a lost connection", "half an answer")
	add(shortTexts, unreachable(7, "http://<traefik>", "redirect not followed"), "a redirect")
	add(shortTexts, unreachable(4, "https://<traefik>", "TLS handshake failed (x509: certificate signed by unknown authority)"), "TLS that is not trusted")
	add(shortTexts, map[string]string{"1.body": proxyFailure("traefik_unavailable", "traefik unavailable", "connection timed out"), "2.body": listFailure("http://<traefik>", "connection timed out")}, "no answer")
	add(shortTexts, failures(7, "http://[bad", "proxy_error", "proxy error", "missing ']' in host"), "a bad address")
	add(shortTexts, failures(7, "127.0.0.1:1", "proxy_error", "proxy error", "first path segment in URL cannot contain colon"), "an address without a scheme")
	add(shortTexts, map[string]string{"1.body": `{"complete":false,"http":` + someRouters + `,"tcp":[],"tcp_error":"connection closed without a response","udp":[{"name":"dns@file"}]}`}, "tcp lists are cut")

	signIn := map[string]string{}
	for _, i := range []int{1, 2, 3, 7} {
		signIn[fmt.Sprint(i, ".status")] = "502"
		signIn[fmt.Sprint(i, ".body")] = proxyFailure("traefik_unavailable", "traefik unavailable", "traefik returned status 401")
	}
	add("a 401 of Traefik passed on as 401 reads as a refused agent key or a lost session", signIn, "sign-in needed")

	add(noJSON, notJSON("unexpected end of JSON input"), "an empty answer")
	add(noJSON, notJSON("invalid character '<' looking for beginning of value"), "HTML")
	add(noJSON, map[string]string{"1.body": `{"complete":false,"http":` + someRouters + `,"tcp":[],"tcp_error":"the answer is not JSON (unexpected end of JSON input)","udp":[{"name":"dns@file"}]}`}, "tcp lists are broken")
	add(noJSON, map[string]string{"1.body": listFailure("http://<traefik>", "page 2 of /api/http/routers: the answer is not JSON (unexpected end of JSON input)")}, "the second page is broken")

	add("a router name is escaped like on the host", map[string]string{
		"13.sent": "traefik GET /api/http/routers/a%3Ab@c%26d%3De%2Bf%24g | User-Agent: traefik-manager-agent/<version>"}, "router names")
	add("all pages of the entry points", map[string]string{
		"4.body": `[{"name":"r0@file"},{"name":"r1@file"},{"address":":80","name":"web"},{"address":":443","http":{"tls":{}},"name":"websecure"}]`,
		"4.sent": "traefik GET /api/entrypoints?per_page=1000 | User-Agent: traefik-manager-agent/<version>\ntraefik GET /api/entrypoints?per_page=1000&page=2 | User-Agent: traefik-manager-agent/<version>"}, "several pages")
	differences = append(differences, difference{cases: []string{"logs/a folder"}, why: "only regular files are read as the access log",
		now: map[string]string{"1.body": `{"code":"access_log_not_found","error":"Access log not found at <D>/logs/access.log","lines":[],"params":{"path":"<D>/logs/access.log"}}`}})
}
