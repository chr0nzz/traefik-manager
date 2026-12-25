package agentcorpus

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

func summaryVersion(ids string) string {
	sum := sha1.Sum([]byte(ids))
	return hex.EncodeToString(sum[:])[:16]
}

func crowdsecCases() []Case {
	const (
		stream  = "GET /v1/decisions/stream"
		startup = "GET /v1/decisions/stream?startup=true"
		alerts  = "GET /v1/alerts"
		login   = "POST /v1/watchers/login"
	)
	decision := func(id int, origin, kind, scope, value string, more ...string) string {
		return fmt.Sprintf(`{"id":%d,"origin":%q,"type":%q,"scope":%q,"value":%q,"scenario":"crowdsecurity/ssh-bf","duration":"3h59m"%s}`, id, origin, kind, scope, value, strings.Join(more, ""))
	}
	first := `{"new":[` + strings.Join([]string{
		decision(1, "CAPI", "ban", "Ip", "192.0.2.1"), decision(2, "lists", "ban", "Range", "192.0.2.0/24"), decision(3, "crowdsec", "ban", "Ip", "198.51.100.3"),
		decision(4, "cscli", "captcha", "Ip", "198.51.100.4"), decision(5, "manual", "Ban", "Country", "XX"), decision(6, "crowdsec", "ban", "Ip", "198.51.100.6", `,"until":"2020-01-01T00:00:00Z"`),
		decision(7, "crowdsec", "ban", "Ip", "198.51.100.7", `,"until":"2099-01-01T00:00:00Z","extra":{"n":12345678901234567890,"t":"<b>&"}`),
	}, ",") + `],"deleted":null}`
	alert := func(id int, ip, more string) string {
		return fmt.Sprintf(`{"id":%d,"uuid":"u%d","scenario":"crowdsecurity/ssh-bf","message":"made up","events_count":5,"created_at":"2025-02-03T04:05:06Z","source":{"ip":%q,"scope":"Ip","value":%q},"events":[{"x":1}],"labels":null%s}`, id, id, ip, ip, more)
	}
	three := "[" + alert(1, "198.51.100.3", `,"decisions":[{"origin":"crowdsec"}]`) + "," + alert(3, "203.0.113.9", `,"meta":[{"key":"a","value":"b"}]`) + "," + alert(2, "192.0.2.1", `,"decisions":[{"origin":"lists"}]`) + "]"
	token := body(`{"code":200,"expire":"2099-01-01T00:00:00Z","token":"made-up-token"}`)
	good := Script{startup: body(first), stream: body(`{"new":[],"deleted":[]}`), alerts: body(three), login: token, "POST /v1/alerts": status(201, `["1"]`), "DELETE /v1/decisions/5": body(`{"nbDeleted":"1"}`)}
	bouncer := Env{"CROWDSEC_LAPI_URL": "{lapi}", "CROWDSEC_API_KEY": "made-up-bouncer-key"}
	machine := bouncer.with("CROWDSEC_MACHINE_ID", "tm", "CROWDSEC_MACHINE_PASSWORD", "made-up-password")
	dec, search, al, sum := get("/api/crowdsec/decisions"), get("/api/crowdsec/decisions/search"), get("/api/crowdsec/alerts"), get("/api/crowdsec/summary")
	add := func(b string) Step { return post("/api/crowdsec/decisions", b) }
	ban := add(`{"value":"203.0.113.5"}`)
	every := []Step{dec, search, al, sum, ban, remove("/api/crowdsec/decisions/5")}
	broken := func(name string, r Reply) Case {
		return Case{Name: name, Env: bouncer, LAPI: &Service{Script: Script{"*": {r}}}, Steps: every}
	}
	ids := []Step{}
	for _, id := range []string{"5", "05", "0", "-5", "+5", "5.0", "", "x", "5x", "5%20", "..%2F..%2Falerts", "%3Fscenario=ssh", "9999999999999999999", "99999999999999999999", "5/6", "%D9%A5"} {
		ids = append(ids, remove("/api/crowdsec/decisions/"+id))
	}
	var searches []Step
	for _, q := range []string{"", "page=2&per=2", "per=200", "per=201", "per=0", "per=x", "page=99&per=3", "page=0", "origin=own", "origin=subscribed", "origin=byhand", "origin=CAPI", "origin=none", "type=captcha", "type=BAN",
		"ip=198.51.100.3", "ip=198.51.100", "scenario=crowdsecurity/ssh-bf", "scenario=ssh", "q=192.0", "q=COUNTRY", "q=zzz", "origin=own&type=ban&q=198", "sort=id"} {
		searches = append(searches, get("/api/crowdsec/decisions/search?"+q))
	}
	page := func(from, n int) string {
		rows := make([]string, n)
		for i := range n {
			rows[i] = fmt.Sprintf(`{"id":%d,"origin":"CAPI","type":"ban","scope":"Ip","value":"192.0.2.%d"}`, from+i, i%250)
		}
		return "[" + strings.Join(rows, ",") + "]"
	}
	old := good.with(Script{startup: status(404, "404 page not found"), stream: status(404, "404 page not found"), "GET /v1/decisions?limit=1000&id_gt=0": body(page(1, 1000)), "GET /v1/decisions?limit=1000&id_gt=1000": body(page(1001, 3))})
	var own []string
	for i := range 503 {
		own = append(own, fmt.Sprintf(`{"id":%d,"origin":"cscli","type":"ban","scope":"Ip","value":"10.0.%d.%d"}`, i+1, i/250, i%250))
	}
	mtls := Env{"CROWDSEC_LAPI_URL": "{lapi}", "CROWDSEC_CLIENT_CERT": "{D}/tls/client.crt", "CROWDSEC_CLIENT_KEY": "{D}/tls/client.key", "CROWDSEC_CA_CERT": "{D}/tls/ca.crt"}
	secure := &Service{Script: good, TLS: true, ClientCert: true}
	return []Case{
		{Name: "not set", Env: Env{"CROWDSEC_API_KEY": "x"}, Steps: every},
		{Name: "all is well", Env: machine, LAPI: &Service{Script: good}, Steps: every},
		{Name: "without a machine login", Env: bouncer, LAPI: &Service{Script: good}, Steps: every},
		{Name: "without any credentials", Env: Env{"CROWDSEC_LAPI_URL": "{lapi}/"}, LAPI: &Service{Script: good}, Steps: every},
		{Name: "a machine without a password", Env: bouncer.with("CROWDSEC_MACHINE_ID", "tm"), LAPI: &Service{Script: good}, Steps: []Step{al}},
		{Name: "an address with a path", Env: bouncer.with("CROWDSEC_LAPI_URL", "{lapi}/crowdsec/"), LAPI: &Service{Script: Script{"GET /crowdsec/v1/decisions/stream": body(first)}}, Steps: []Step{dec, al}},
		broken("not allowed", Reply{Status: 403, Body: `{"message":"access forbidden"}`}),
		broken("a server error", Reply{Status: 500, Body: "x"}),
		broken("a redirect", Reply{Status: 302, Header: map[string]string{"Location": "http://127.0.0.1:1/"}}),
		broken("an empty answer", Reply{}),
		broken("HTML", Reply{Body: "<html>"}),
		broken("half an answer", Reply{Body: `{"new":[{"id":1`, Cut: true}),
		broken("a lost connection", Reply{Drop: true}),
		broken("null", Reply{Body: "null"}),
		{Name: "down", Env: bouncer.with("CROWDSEC_LAPI_URL", "http://127.0.0.1:1"), Steps: every},
		{Name: "a bad address", Env: bouncer.with("CROWDSEC_LAPI_URL", "http://[bad"), Steps: every},
		{Name: "no answer in time", Env: bouncer.with("CROWDSEC_READ_TIMEOUT", "1"), LAPI: &Service{Script: Script{"*": {{Hang: true}}}}, Steps: []Step{dec, al, sum, ban}},
		{Name: "slow but in time", Env: bouncer, LAPI: &Service{Script: Script{startup: {{Body: first, Wait: 1200 * time.Millisecond}}}}, Steps: []Step{dec}},
		{Name: "changes after the first read", Env: bouncer, LAPI: &Service{Script: Script{startup: body(first), stream: body(`{"new":[` + decision(20, "cscli", "ban", "Ip", "203.0.113.20") + `,{"id":0},{"x":1}],"deleted":[{"id":1},{"value":"198.51.100.4","type":"captcha"},{"value":"198.51.100.3","type":"other"},{"id":999}]}`)}}, Steps: []Step{dec, dec, sum, get("/api/crowdsec/decisions?full=1"), get("/api/crowdsec/decisions?full=true")}},
		{Name: "decisions that end", Env: bouncer, LAPI: &Service{Script: Script{startup: body(`{"new":[{"id":1,"value":"a","duration":"900ms"},{"id":2,"value":"b","duration":"-5s"},{"id":3,"value":"c","duration":"odd"},{"id":4,"value":"d"}]}`), stream: body("{}")}}, Steps: []Step{dec.within(800 * time.Millisecond), dec.after(1100 * time.Millisecond)}},
		{Name: "the last read is kept when LAPI fails", Env: bouncer, LAPI: &Service{Script: Script{startup: body(first), stream: {{Status: 500, Body: "x"}, {Drop: true}, {Status: 403, Body: "no"}, {Body: "{"}}}}, Steps: []Step{dec, dec, search, dec, dec, dec}},
		{Name: "an old LAPI without a stream", Env: bouncer, LAPI: &Service{Script: old}, Steps: []Step{dec, get("/api/crowdsec/decisions/search?per=2"), sum}},
		{Name: "an old LAPI whose second page fails", Env: bouncer, LAPI: &Service{Script: old.with(Script{startup: status(405, ""), "GET /v1/decisions?limit=1000&id_gt=1000": status(500, "x")})}, Steps: []Step{get("/api/crowdsec/decisions/search?per=1")}},
		{Name: "an old LAPI that refuses", Env: bouncer, LAPI: &Service{Script: Script{startup: status(404, ""), "GET /v1/decisions": status(403, "no")}}, Steps: []Step{dec, dec}},
		{Name: "an old LAPI with ended decisions", Env: bouncer, LAPI: &Service{Script: Script{startup: status(404, ""), "GET /v1/decisions": body(`[{"id":1,"until":"2020-01-01T00:00:00Z"},{"id":2,"until":"2099-01-01T00:00:00Z"},{"id":3}]`)}}, Steps: []Step{dec}},
		{Name: "search", Env: bouncer, LAPI: &Service{Script: good}, Steps: searches},
		{Name: "search with nothing found", Env: bouncer, LAPI: &Service{Script: Script{startup: body(`{"new":null,"deleted":null}`)}}, Steps: []Step{search, dec, sum}},
		{Name: "alerts and their limit", Env: bouncer.with("CROWDSEC_ALERT_LIMIT", "3"), LAPI: &Service{Script: good}, Steps: []Step{al, get("/api/crowdsec/alerts?limit=2"), get("/api/crowdsec/alerts?limit=0"), get("/api/crowdsec/alerts?limit=x"), get("/api/crowdsec/alerts?limit=-1"), get("/api/crowdsec/alerts?limit=100001")}},
		{Name: "alerts are kept for a moment", Env: bouncer, LAPI: &Service{Script: good}, Steps: []Step{al, al.within(4 * time.Second), get("/api/crowdsec/alerts?full=1"), get("/api/crowdsec/alerts?full=true").within(4 * time.Second)}},
		{Name: "alerts since the last read", Env: bouncer, LAPI: &Service{Script: Script{alerts: {{Body: three}, {Body: "[" + alert(9, "203.0.113.1", "") + "]"}, {Status: 500, Body: "x"}, {Body: "{"}}}}, Steps: []Step{al, al.after(5300 * time.Millisecond), al.after(5300 * time.Millisecond), al}},
		{Name: "alerts with odd entries", Env: bouncer, LAPI: &Service{Script: Script{startup: body(first), alerts: body(`[5,{"id":"x"},{"id":4},{"id":5,"source":null},{"id":6,"source":{"value":"198.51.100.3"}}]`)}}, Steps: []Step{al, sum}},
		{Name: "a refused token", Env: machine, LAPI: &Service{Script: Script{login: {{Body: `{"token":"first","expire":"2099-01-01T00:00:00Z"}`}, {Body: `{"token":"second","expire":"2099-01-01T00:00:00Z"}`}}, alerts: {{Status: 401, Body: "expired"}, {Body: three}}, "POST /v1/alerts": {{Status: 401}, {Status: 201}}}}, Steps: []Step{al, ban}},
		{Name: "a token refused twice", Env: machine, LAPI: &Service{Script: Script{login: token, alerts: status(401, `{"message":"no"}`)}}, Steps: []Step{al}},
		{Name: "an old token", Env: machine, LAPI: &Service{Script: Script{login: {{Body: `{"token":"first","expire":"2020-01-01T00:00:00Z"}`}, {Body: `{"token":"second","expire":"odd"}`}}, alerts: body("[]")}}, Steps: []Step{al, get("/api/crowdsec/alerts?full=1"), get("/api/crowdsec/alerts?full=1")}},
		{Name: "a refused login", Env: machine, LAPI: &Service{Script: good.with(Script{login: status(403, `{"message":"wrong"}`)})}, Steps: every},
		{Name: "a login without an answer", Env: machine, LAPI: &Service{Script: good.with(Script{login: {{Drop: true}}})}, Steps: []Step{al, ban}},
		{Name: "add", Env: machine, LAPI: &Service{Script: good}, Steps: []Step{ban, add(`{"value":" 203.0.113.0/24 ","type":"captcha","duration":"1h","reason":"<made up> & more"}`), add(`{"value":"2001:db8::1","type":"bypass"}`), add(`{"value":"not an address"}`)}},
		{Name: "add bad bodies", Env: machine, LAPI: &Service{Script: good}, Steps: []Step{add(""), add("{"), add("{}"), add(`{"value":"  "}`), add(`{"value":5}`), add(`{"value":"203.0.113.5","type":"allow"}`), add(`{"value":"203.0.113.5","type":"BAN"}`)}},
		{Name: "add is refused", Env: machine, LAPI: &Service{Script: good.with(Script{"POST /v1/alerts": status(422, ` {"message":"invalid duration"} `)})}, Steps: []Step{ban}},
		{Name: "add empties the kept lists", Env: machine, LAPI: &Service{Script: good}, Steps: []Step{dec, al, ban, dec, al, remove("/api/crowdsec/decisions/5"), dec, al.within(4 * time.Second)}},
		{Name: "remove", Env: machine, LAPI: &Service{Script: good.with(Script{"DELETE /v1/decisions/9999999999999999999": status(404, `{"message":"no such decision"}`)})}, Steps: ids},
		{Name: "remove with a body", Env: machine, LAPI: &Service{Script: good}, Steps: []Step{{Do: "DELETE /api/crowdsec/decisions/5", Body: `{"a":1}`}}},
		{Name: "summary", Env: bouncer, LAPI: &Service{Script: good}, Steps: []Step{sum, get("/api/crowdsec/summary?version=x"), get("/api/crowdsec/summary?limit=1"), get("/api/crowdsec/summary?limit=x&full=yes"), get("/api/crowdsec/summary?full=1"), get("/api/crowdsec/summary?full=0")}},
		{Name: "summary that is unchanged", Env: bouncer, LAPI: &Service{Script: Script{startup: body(`{"new":[{"id":2},{"id":1}]}`), stream: body("{}"), alerts: body(`[{"id":7},{"id":8}]`)}}, Steps: []Step{sum, get("/api/crowdsec/summary?version=" + summaryVersion("1,2|7,8|11"))}},
		{Name: "summary without alerts", Env: bouncer, LAPI: &Service{Script: good.with(Script{alerts: status(403, `{"message":"no"}`)})}, Steps: []Step{sum}},
		{Name: "summary without decisions", Env: bouncer, LAPI: &Service{Script: good.with(Script{startup: status(403, `{"message":"no"}`)})}, Steps: []Step{sum}},
		{Name: "summary with many own decisions", Env: bouncer, LAPI: &Service{Script: good.with(Script{startup: body(`{"new":[` + strings.Join(own, ",") + `]}`)})}, Steps: []Step{sum}},
		{Name: "a client certificate", Env: mtls, LAPI: secure, Steps: every},
		{Name: "a client certificate without the CA", Env: mtls.with("CROWDSEC_CA_CERT", ""), LAPI: secure, Steps: []Step{dec, al}},
		{Name: "a client certificate that is missing", Env: mtls.with("CROWDSEC_CLIENT_CERT", "{D}/none.crt"), LAPI: secure, Steps: []Step{dec, al}},
		{Name: "a CA that is missing", Env: mtls.with("CROWDSEC_CA_CERT", "{D}/none.crt"), LAPI: secure, Steps: []Step{dec}},
		{Name: "a CA that is no certificate", Env: mtls.with("CROWDSEC_CA_CERT", "{D}/tls/client.key"), LAPI: secure, Steps: []Step{dec}},
		{Name: "TLS that is not trusted", Env: bouncer, LAPI: &Service{Script: good, TLS: true}, Steps: []Step{dec}},
		{Name: "TLS and the Traefik switch", Env: bouncer.with("TRAEFIK_INSECURE_SKIP_VERIFY", "true"), LAPI: &Service{Script: good, TLS: true}, Steps: []Step{dec}},
		{Name: "an HTTP proxy", Env: bouncer.with("CROWDSEC_LAPI_URL", "http://lapi.test:8080", "HTTP_PROXY", "{proxy}"), Proxy: &Service{Script: Script{"GET http://lapi.test:8080/v1/decisions/stream": body(first), "GET http://lapi.test:8080/v1/alerts": body(three)}}, Steps: []Step{dec, al}},
		{Name: "an HTTP proxy and an address of this machine", Env: bouncer.with("HTTP_PROXY", "{proxy}"), LAPI: &Service{Script: good}, Proxy: &Service{}, Steps: []Step{dec}},
	}
}
