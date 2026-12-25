package agentrole

import (
	"fmt"
	"slices"
)

const (
	lostAnswers = "an answer of LAPI that was lost is asked for again in full"
	lapiNoJSON  = "agent area brief: an answer of LAPI that is not JSON is a 502, never an empty list or ok"

	agentAndKey = " | User-Agent: traefik-manager-agent/<version> | X-Api-Key: made-up-bouncer-key"
	streamed    = "lapi GET /v1/decisions/stream" + agentAndKey
	streamedAll = "lapi GET /v1/decisions/stream?startup=true" + agentAndKey
	alertsAsked = "lapi GET /v1/alerts?limit=500&with_decisions=false" + agentAndKey
	keptRows    = `[{"duration":"3h59m","extra":{"n":12345678901234567890,"t":"<b>&"},"id":7,"origin":"crowdsec","scenario":"crowdsecurity/ssh-bf","scope":"Ip","type":"ban","until":"2099-01-01T00:00:00Z","value":"198.51.100.7"},{"duration":"3h59m","id":1,"origin":"CAPI","scenario":"crowdsecurity/ssh-bf","scope":"Ip","type":"ban","value":"192.0.2.1"},{"duration":"3h59m","id":2,"origin":"lists","scenario":"crowdsecurity/ssh-bf","scope":"Range","type":"ban","value":"192.0.2.0/24"},{"duration":"3h59m","id":3,"origin":"crowdsec","scenario":"crowdsecurity/ssh-bf","scope":"Ip","type":"ban","value":"198.51.100.3"},{"duration":"3h59m","id":4,"origin":"cscli","scenario":"crowdsecurity/ssh-bf","scope":"Ip","type":"captcha","value":"198.51.100.4"},{"duration":"3h59m","id":5,"origin":"manual","scenario":"crowdsecurity/ssh-bf","scope":"Country","type":"Ban","value":"XX"}]`
)

func lapiFailure(text string) string {
	return proxyFailure("crowdsec_unavailable", "crowdsec unavailable", text)
}

const refusedByLAPI = `{"code":"crowdsec_refused","error":"CrowdSec refused the credentials of this agent (HTTP 403). To add and remove bans, set CROWDSEC_MACHINE_ID and CROWDSEC_MACHINE_PASSWORD on the agent, or a client certificate CrowdSec accepts for machines","ok":false,"params":{"status":403}}`

func writeFailure(what, text string) string {
	return proxyFailure("decision_"+what+"_failed", "failed to "+what+" decision", text)
}

func summaryFailure(text string) string {
	return fmt.Sprintf(`{"alerts":{"capped":false,"error":"%[1]s","limit":500,"ok":false,"rows":[],"status":0},"decisions":{"error":"%[1]s","ok":false,"origins":{},"own":0,"rows":[],"rows_more":0,"stale":"","subscribed":0,"total":0,"types":{},"wide":0},"version":"59996f50124a635b"}`, quoted(text))
}

func lapiFailures(text string, summary int, steps ...int) map[string]string {
	now := map[string]string{}
	for _, i := range steps {
		now[fmt.Sprint(i, ".body")] = lapiFailure(text)
		if i == summary {
			now[fmt.Sprint(i, ".body")] = summaryFailure(text)
		}
	}
	return now
}

func lapiNotJSON(text string, steps []int, failed ...int) map[string]string {
	now := lapiFailures("the answer is not the expected JSON ("+text+")", 4, steps...)
	for _, i := range failed {
		now[fmt.Sprint(i, ".status")] = "502"
	}
	now["1.sent"], now["2.sent"], now["4.sent"] = streamedAll, streamedAll, streamedAll+"\n"+alertsAsked
	return now
}

func init() {
	add := func(why string, now map[string]string, cases ...string) {
		for i := range cases {
			cases[i] = "crowdsec/" + cases[i]
		}
		differences = append(differences, difference{cases: slices.Clone(cases), why: why, now: now})
	}
	all := []int{1, 2, 3, 4, 5, 6}
	const untrusted = "TLS handshake failed (x509: certificate signed by unknown authority)"
	add(shortTexts, lapiFailures("connection refused", 4, all...), "down")
	add(shortTexts, lapiFailures("connection closed without a response", 4, all...), "a lost connection", "half an answer")
	add(shortTexts, lapiFailures("redirect not followed", 4, all...), "a redirect")
	add(shortTexts, lapiFailures("missing ']' in host", 4, all...), "a bad address")
	add(shortTexts, lapiFailures("timed out waiting for a response", 3, 1, 2, 3, 4), "no answer in time")
	add(shortTexts, lapiFailures("connection closed without a response", 0, 1, 2), "a login without an answer")
	add(shortTexts, lapiFailures(untrusted, 0, 1), "TLS that is not trusted", "TLS and the Traefik switch")
	add(shortTexts, lapiFailures(untrusted, 0, 1, 2), "a client certificate without the CA")
	add(shortTexts, lapiFailures("TLS handshake failed (tls: certificate required)", 0, 1, 2), "a client certificate that is missing")
	add(shortTexts, lapiFailures("CA certificate: open <D>/none.crt: no such file or directory", 0, 1), "a CA that is missing")
	add(shortTexts, lapiFailures("no CA certificate in <D>/tls/client.key", 0, 1), "a CA that is no certificate")

	add("a range has the scope Range", map[string]string{"2.sent": `lapi POST /v1/alerts | Authorization: Bearer made-up-token | Content-Type: application/json | User-Agent: traefik-manager-agent/<version> | [{"capacity":0,"decisions":[{"duration":"1h","origin":"manual","scenario":"\u003cmade up\u003e \u0026 more","scope":"Range","simulated":false,"type":"captcha","value":"203.0.113.0/24"}],"events":[],"events_count":1,"labels":null,"leakspeed":"0","message":"\u003cmade up\u003e \u0026 more","scenario":"\u003cmade up\u003e \u0026 more","scenario_hash":"","scenario_version":"","simulated":false,"source":{"ip":"203.0.113.0/24","scope":"Range","value":"203.0.113.0/24"},"start_at":"<now>","stop_at":"<now>"}]`}, "add")
	add("LAPI answers 201 to a value that is no address and stores nothing", map[string]string{"4.status": "400", "4.sent": absent,
		"4.body": `{"code":"ban_value_invalid","error":"Not an IP address or a range such as 203.0.113.0/24. Nothing was sent to CrowdSec","ok":false}`}, "add")
	const notTheKey = "a refusal of LAPI is a 502: passed on as 401 the page reads it as a lost session"
	add(notTheKey, map[string]string{"5.status": "502", "5.body": writeFailure("add", "LAPI 500: x"), "6.status": "502", "6.body": writeFailure("delete", "LAPI 500: x")}, "a server error")
	add(notTheKey, map[string]string{"1.status": "502", "1.body": writeFailure("add", `LAPI 422: {"message":"invalid duration"}`)}, "add is refused")
	const unbanned = `{"nbDeleted":"1","ok":true}`
	const saysOK = "an unban answers with ok"
	add(saysOK, map[string]string{"6.body": unbanned}, "all is well", "without a machine login", "without any credentials", "a client certificate", "add empties the kept lists")
	add(saysOK, map[string]string{"1.body": unbanned}, "remove", "remove with a body")
	add(saysOK, map[string]string{"6.body": `{"ok":true}`}, "an empty answer", "null")
	add(notTheKey, map[string]string{"13.status": "502", "13.body": writeFailure("delete", `LAPI 404: {"message":"no such decision"}`)}, "remove")
	add(notTheKey, map[string]string{"5.status": "502", "5.body": refusedByLAPI, "6.status": "502", "6.body": refusedByLAPI}, "not allowed")
	add(lapiNoJSON, lapiNotJSON("unexpected end of JSON input", []int{1, 2, 3, 4}, 1, 2), "an empty answer")
	add(lapiNoJSON, lapiNotJSON("invalid character '<' looking for beginning of value", all, 1, 2, 5, 6), "HTML")

	add(lostAnswers, map[string]string{
		"3.sent": streamedAll, "4.status": "200", "4.body": keptRows, "5.status": "200", "5.body": keptRows, "5.sent": streamedAll,
		"6.body": lapiFailure("LAPI 403: no"), "6.sent": streamed,
	}, "the last read is kept when LAPI fails")
}
