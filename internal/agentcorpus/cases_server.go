package agentcorpus

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

func everyRoute(body string, change func(*Step)) []Step {
	var out []Step
	for _, r := range Routes[1:] {
		s := Step{Do: r.Method + " " + strings.ReplaceAll(r.Path, "{}", "x.yml")}
		if r.Method == "POST" {
			s.Body = body
		}
		change(&s)
		out = append(out, s)
	}
	return out
}

const (
	extraKey = "an-extra-key-for-the-corpus"
	used     = `file:backups/api_keys.json:"phone",[^}]*"last_used_at"`
)

func keyFile() string {
	sum := sha256.Sum256([]byte(extraKey))
	return `[{"id":"phone","name":"phone","key_hash":"` + hex.EncodeToString(sum[:]) + `","created_at":"2025-02-03T04:05:06Z"},` +
		`{"id":"other","name":"other","key_hash":"00","created_at":"2025-02-03T04:05:06Z","last_used_at":"2025-02-04T04:05:06Z"}]`
}

func serverCases() []Case {
	keys := Tree{"backups/api_keys.json": mode(0o600, keyFile())}
	noLimit := Env{"TMA_RATE_LIMIT": "0"}
	big := func(path, key string) Step { return Step{Do: "POST " + path, Key: key, Declare: 1<<20 + 1} }
	return []Case{
		{Name: "every route without a key", Env: noLimit, Steps: everyRoute("{}", func(s *Step) { s.Key = "none" })},
		{Name: "every route with a wrong key", Env: noLimit, Steps: everyRoute("{}", func(s *Step) { s.Key = "wrong" })},
		{Name: "every route with a wrong bearer", Env: noLimit, Steps: everyRoute("{}", func(s *Step) {
			s.Key, s.Header = "none", map[string]string{"Authorization": "Bearer wrong", "Cookie": "session=x", "X-CSRF-Token": "x"}
		})},
		{Name: "a method no route has", Env: noLimit, Steps: everyRoute("", func(s *Step) {
			_, path, _ := strings.Cut(s.Do, " ")
			s.Do = "PATCH " + path
		})},
		{Name: "a body over the limit", Env: noLimit.with("TMA_MAX_BODY_MB", "1"), Steps: everyRoute("", func(s *Step) { s.Declare = 1<<20 + 1 })},
		{Name: "a body over the limit without a key", Env: Env{"TMA_MAX_BODY_MB": "1"}, Steps: []Step{big("/api/configs", "wrong"), big("/api/configs", "none")}},
		{Name: "health", Steps: []Step{get("/health").as("none"), get("/health").as("wrong"), get("/health")}},
		{Name: "bearer", Steps: []Step{
			{Do: "GET /api/keys", Key: "none", Header: map[string]string{"Authorization": "Bearer " + MainKey}},
			{Do: "GET /api/keys", Key: "none", Header: map[string]string{"Authorization": MainKey}},
			{Do: "GET /api/keys", Key: "wrong", Header: map[string]string{"Authorization": "Bearer " + MainKey}},
		}},
		{Name: "unknown paths", Steps: []Step{get("/api/"), get("/api/nothing"), get("/api/configs/"), get("/api/keys/x"), post("/api/events", ""), remove("/api/keys"), get("/api/restore/x.bak")}},
		{Name: "the rate limit", Env: Env{"TMA_RATE_LIMIT": "3"}, Steps: []Step{get("/api/keys"), get("/api/keys").as("wrong"), get("/api/keys"), get("/api/keys"), get("/api/keys").as("none"), get("/health")}},
		{Name: "event cursors", Env: Env{"STATIC_CONFIG_PATH": "{D}/notes/there/traefik.yml"}, Files: Tree{"notes": text("not a folder\n")}, Steps: []Step{
			get("/api/events"), get("/api/events?since=0"), get("/api/events?since=1"), get("/api/events?since=9"), get("/api/events?since=-1"), get("/api/events?since=x"), get("/api/events?since=9&boot=other"),
		}},
		{Name: "read-only folders at the start", Perms: true, Env: Env{"STATIC_CONFIG_PATH": "{D}/static/traefik.yml"},
			Files: Tree{"config": folder(0o555), "backups": folder(0o555), "static/traefik.yml": text(staticConfig), "static": folder(0o555)}, Steps: []Step{get("/api/events")}},
		{Name: "missing folders at the start", Env: Env{"CONFIG_PATH": "{D}/none/config", "BACKUP_DIR": "{D}/far/away", "STATIC_CONFIG_PATH": "{D}/static/traefik.yml"}, Steps: []Step{get("/api/events")}},
		{Name: "keys", Steps: []Step{get("/api/keys"), post("/api/keys", `{"name":" phone "}`), get("/api/keys"), post("/api/keys", `{"name":""}`), post("/api/keys", `{`), remove("/api/keys/none")}},
		{Name: "a key file from before", Files: keys, Steps: []Step{get("/api/keys"), remove("/api/keys/other"), get("/api/keys"), remove("/api/keys/other")}},
		{Name: "an extra key", Files: keys, Steps: []Step{get("/api/events").as(extraKey).wait(used), get("/api/keys").as(extraKey), remove("/api/keys/phone"), get("/api/events").as(extraKey)}},
		{Name: "an extra key makes a key", Files: keys, Steps: []Step{post("/api/keys", `{"name":"new"}`).as(extraKey).wait(used)}},
		{Name: "an extra key deletes a key", Files: keys, Steps: []Step{remove("/api/keys/other").as(extraKey).wait(used), get("/api/keys")}},
		{Name: "a broken key file", Files: Tree{"backups/api_keys.json": mode(0o600, "{broken")}, Steps: []Step{get("/api/keys"), get("/api/events").as(extraKey)}},
		{Name: "an unreadable key file", Perms: true, Files: Tree{"backups/api_keys.json": mode(0o000, keyFile())}, Steps: []Step{get("/api/keys"), post("/api/keys", `{"name":"new"}`)}},
		{Name: "a key file that cannot be written", Perms: true, Files: Tree{"backups/api_keys.json": mode(0o400, keyFile()), "backups": folder(0o555)},
			Steps: []Step{remove("/api/keys/other"), get("/api/keys"), post("/api/keys", `{"name":"new"}`)}},
	}
}
