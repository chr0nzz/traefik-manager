package launcher

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

const dayPassword = "A-long-day-1234"

type outsideWorld struct {
	traefikDown, agentDown, lapiDown atomic.Bool
	static                           atomic.Value
	configs                          atomic.Value
	hooks                            atomic.Int64
}

func (o *outsideWorld) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	say := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	part, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	switch {
	case part == "traefik" && o.traefikDown.Load(), part == "agent" && o.agentDown.Load(), part == "lapi" && o.lapiDown.Load():
		panic(http.ErrAbortHandler)
	case part == "hook":
		o.hooks.Add(1)
	case part == "traefik" && strings.HasSuffix(path, "/routers"):
		say([]any{})
	case part == "traefik" && path == "api/version":
		say(map[string]any{"Version": "3.8.3"})
	case part == "traefik", part == "lapi":
		if row := (map[string]any{"id": 7, "value": "203.0.113.9", "type": "ban", "scope": "Ip", "origin": "cscli", "scenario": "manual", "duration": "3h"}); path == "v1/decisions/stream" {
			say(map[string]any{"new": []any{row}, "deleted": nil})
			return
		} else if part == "lapi" && strings.HasPrefix(path, "v1/decisions") {
			say([]any{row})
			return
		}
		say(map[string]any{})
	case part == "agent" && path == "api/configs" && r.Method == "POST":
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		o.configs.Store([]any{in})
		say(map[string]any{"ok": true})
	case part == "agent" && path == "api/configs":
		say(map[string]any{"files": o.configs.Load(), "single": false})
	case part == "agent" && path == "api/traefik/certs":
		say(map[string]any{"certs": []any{map[string]any{"resolver": "le", "main": "far.test", "sans": []any{}, "not_after": time.Now().Add(100 * time.Hour).UTC().Format(time.RFC3339)}}})
	case part == "agent" && path == "api/static":
		say(map[string]any{"content": "entryPoints: {web: {address: ':80'}}\n"})
	case part == "agent":
		say(map[string]any{"ok": true, "status": "ok", "version": "1.17.1", "http": []any{}, "tcp": []any{}, "udp": []any{}, "complete": true})
	default:
		w.WriteHeader(404)
	}
}

func TestADay(t *testing.T) {
	world := &outsideWorld{}
	world.configs.Store([]any{map[string]any{"name": "dynamic.yml", "content": "http:\n  routers:\n    far: {rule: Host(`far.test`), service: far}\n  services:\n    far: {loadBalancer: {servers: [{url: 'http://10.0.0.9'}]}}\n"}})
	quiet := httptest.NewUnstartedServer(world)
	quiet.Config.ErrorLog = ErrorLogger(NewLevelLogger(io.Discard, ""))
	quiet.Start()
	defer quiet.Close()
	hash, err := auth.HashPassword(dayPassword)
	if err != nil {
		t.Fatal(err)
	}
	a := newWholeApp(t, quiet.URL+"/traefik", map[string]string{"agents.yml": `{"agents": []}`,
		"dynamic.yml": "# my routes\nhttp:\n  routers:\n    web: {rule: Host(`w.test`), service: web, middlewares: [gzip]} # main\n    old:\n      rule: Host(`old.test`)\n      service: web\n" +
			"  services:\n    web: {loadBalancer: {servers: [{url: 'http://10.0.0.1'}]}}\n  middlewares:\n    gzip: {compress: {}}\n"})
	manager := strings.ReplaceAll(a.files["manager.yml"], "password_hash: x\n", "password_hash: '"+hash+"'\n")
	manager = strings.ReplaceAll(manager, "crowdsec_lapi_url: '"+quiet.URL+"/traefik'", "crowdsec_lapi_url: '"+quiet.URL+"/lapi'")
	manager = strings.ReplaceAll(manager, "static_config_path: '"+filepath.Join(a.dir, "traefik.yml")+"'\n", "")
	os.WriteFile(filepath.Join(a.dir, "manager.yml"), []byte(manager), 0o600)
	setenv(t, "STATIC_CONFIG_PATH", filepath.Join(a.dir, "traefik.yml"))
	start := time.Now().Add(-24 * time.Hour)
	var minute atomic.Int64
	clock := func() time.Time { return start.Add(time.Duration(minute.Load()) * time.Minute) }
	checks := a.parts.checks
	checks.list.Now, checks.owner.Monitor.Now, checks.list.Notify.Now = clock, clock, clock
	key := a.callers()[refusedCallers+1]
	steps := 0
	do := func(method, path, ctype, body string) map[string]any {
		t.Helper()
		w := a.send(key, method, path, ctype, strings.NewReader(body), int64(len(body)))
		steps++
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		if w.Code != 200 || out["ok"] == false || out["success"] == false {
			t.Fatalf("%s %s: %d %.400s", method, path, w.Code, w.Body)
		}
		return out
	}
	save := func(path string, fields ...string) { do("POST", path, formType, form(fields...)) }
	send := func(method, path string, body any) map[string]any {
		b, _ := json.Marshal(body)
		return do(method, path, jsonType, string(b))
	}
	type m = map[string]any
	var agent, channel, template string
	plan := map[int]func(){
		1: func() {
			send("POST", "/api/auth/apikey/generate", m{"device_name": "phone", "confirm_password": dayPassword})
		},
		2: func() {
			send("POST", "/api/settings/theme", m{"default_theme": "dark"})
			send("POST", "/api/settings/language", m{"default_language": "de"})
		},
		3: func() { send("POST", "/api/settings/language", m{"default_language": ""}) },
		5: func() {
			save("/save", "serviceName", "shop", "protocol", "http", "isEdit", "false", "configFile", "dynamic.yml", "targetIp", "10.0.0.5", "targetPort", "80", "httpRule", "Host(`shop.test`)", "entryPoints", "websecure", "certResolver", "le", "scheme", "http", "passHostHeader", "true")
		},
		6: func() {
			save("/save", "serviceName", "db", "protocol", "tcp", "isEdit", "false", "configFile", "dynamic.yml", "backendsJsonTcp", `{"servers":[{"host":"10.0.0.6","port":"5432"}]}`, "tcpRule", "HostSNI(`*`)", "useTls", "false")
		},
		8: func() {
			save("/save-middleware", "middlewareName", "limit", "middlewareContent", "rateLimit:\n  average: 5\n", "mwProtocol", "http", "isMwEdit", "false", "configFile", "dynamic.yml")
		},
		9: func() { send("POST", "/api/routes/old/toggle", m{"enable": false}) },
		10: func() {
			send("POST", "/api/routes/shop/toggle", m{"enable": false})
			send("POST", "/api/routes/shop/toggle", m{"enable": true})
		},
		12: func() {
			out := send("POST", "/api/agents", m{"name": "edge \u00e9", "url": quiet.URL + "/agent", "confirm_password": dayPassword})
			agent = out["agent"].(m)["id"].(string)
		},
		14: func() {
			out := send("POST", "/api/notifications/channels", m{"kind": "generic", "name": "Hook", "url": quiet.URL + "/hook/x", "username": "u", "password": "channel-pass", "enabled": true, "events": []string{"route_down"}})
			if c, isMap := out["channel"].(m); isMap {
				channel, _ = c["id"].(string)
			}
		},
		16: func() {
			out := send("POST", "/api/mw/templates", m{"name": "Headers \u00e9", "yaml": "headers:\n  frameDeny: true\n"})
			if one, isMap := out["template"].(m); isMap {
				out = one
			}
			template, _ = out["id"].(string)
		},
		18: func() {
			send("POST", "/api/dashboard/config", m{"custom_groups": []any{m{"name": "Apps", "routes": []string{"shop"}}}, "route_overrides": m{"shop": m{"name": "Shop", "icon_slug": "plex"}}})
		},
		20: func() { send("POST", "/api/tls-options", m{"name": "modern", "minVersion": "VersionTLS13"}) },
		25: func() {
			send("POST", "/api/services", m{"name": "both", "type": "weighted", "children": []any{m{"kind": "service", "name": "web", "weight": 1}, m{"kind": "service", "name": "shop", "weight": 2}}})
		},
		30: func() { send("POST", "/api/settings/tabs", m{"certs": true, "crowdsec": true}) },
		40: func() { send("POST", "/api/settings/route-health", m{"enabled": true, "interval": 300}) },
		45: func() { send("POST", "/api/backup/create", m{}) },
		60: func() {
			save("/save", "serviceName", "far2", "protocol", "http", "isEdit", "false", "configFile", "dynamic.yml", "agent_id", agent, "targetIp", "10.0.0.8", "targetPort", "80", "httpRule", "Host(`far2.test`)", "scheme", "http")
		},
		90:  func() { send("POST", "/api/routes/far/toggle", m{"enable": false, "agent_id": agent}) },
		100: func() { world.traefikDown.Store(true) },
		130: func() { world.traefikDown.Store(false) },
		200: func() { world.agentDown.Store(true) },
		260: func() { world.agentDown.Store(false) },
		300: func() {
			save("/save", "serviceName", "shop2", "protocol", "http", "isEdit", "true", "originalId", "shop", "configFile", "dynamic.yml", "targetIp", "10.0.0.5", "targetPort", "8080", "httpRule", "Host(`shop2.test`)", "scheme", "http", "middlewares", "limit")
		},
		400: func() {
			send("POST", "/api/crowdsec/decisions", m{"value": "203.0.113.77", "type": "ban", "duration": "4h"})
		},
		500: func() {
			send("POST", "/api/static/config", m{"content": "entryPoints: {web: {address: ':80'}}\nlog: {level: DEBUG}\n"})
		},
		600: func() { send("POST", "/api/settings/backup-retention", m{"backup_keep_count": 7}) },
		700: func() {
			send("POST", "/api/notifications/add", m{"type": "info", "message": "caf\u00e9 <b>"})
			send("POST", "/api/notifications/read", m{"all": true})
		},
		800: func() { save("/delete/db", "configFile", "dynamic.yml", "protocol", "tcp") },
		900: func() {
			send("PUT", "/api/mw/templates/"+template, m{"name": "Headers 2", "yaml": "headers:\n  frameDeny: false\n"})
		},
	}
	for minute.Load() < 24*60 {
		n := int(minute.Add(1))
		if step := plan[n]; step != nil {
			step()
		}
		if n%60 == 0 {
			do("GET", "/api/crowdsec/decisions?full=1", "", "")
			do("GET", "/api/routes/all", "", "")
		}
		checks.owner.Monitor.RunOnce(context.Background(), false)
	}
	waiting, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	checks.list.Notify.WaitSent(waiting)
	checks.stop(time.Second)
	a.parts.pushes(waiting)
	if agent == "" || template == "" || channel == "" {
		t.Errorf("agent %q, template %q, channel %q", agent, template, channel)
	}
	quiet.Close()
	answers := map[string]json.RawMessage{}
	for _, path := range []string{"/api/settings", "/api/routes", "/api/agents", "/api/notifications", "/api/notifications/channels", "/api/dashboard/config", "/api/mw/templates", "/api/auth/apikey/status", "/api/tls-options",
		"/api/configs", "/api/backups", "/api/static/config", "/api/auth/otp/status", "/api/auth/oidc", "/api/routes/shop2/raw", "/api/backup/git/status"} {
		w := a.send(key, "GET", path, "", strings.NewReader(""), 0)
		if w.Code != 200 {
			t.Errorf("%s: %d %.300s", path, w.Code, w.Body)
		}
		answers[path] = json.RawMessage(bytes.Clone(w.Body.Bytes()))
	}
	var notes []m
	json.Unmarshal(answers["/api/notifications"], &notes)
	text := fmt.Sprint(notes)
	for _, want := range []string{"edge \u00e9", "caf\u00e9 <b>", "shop2", "Traefik"} {
		if !strings.Contains(text, want) {
			t.Errorf("no notification about %q in %d: %.3000s", want, len(notes), text)
		}
	}
	if strings.Contains(a.logs.String(), "ERROR") || strings.Contains(a.logs.String(), "panic") {
		t.Errorf("log\n%s", a.logs.String())
	}
	t.Logf("%d steps, %d notifications, %d webhooks", steps, len(notes), world.hooks.Load())
	leftovers, _ := filepath.Glob(filepath.Join(a.dir, "*.tmp*"))
	if len(leftovers) > 0 {
		t.Errorf("left behind: %v", leftovers)
	}
	if out := os.Getenv("TM_DAY_OUT"); out != "" {
		if err := os.CopyFS(filepath.Join(out, "config"), os.DirFS(a.dir)); err != nil {
			t.Fatal(err)
		}
		b, _ := json.MarshalIndent(map[string]any{"dir": a.dir, "key": appKey, "secret_key": strings.Repeat("k", 64), "answers": answers}, "", " ")
		if err := fileio.WriteAtomic(filepath.Join(out, "answers.json"), b, fileio.Options{Private: true}); err != nil {
			t.Fatal(err)
		}
	}
}
