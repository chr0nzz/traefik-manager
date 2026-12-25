package routesapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const svcFileA = `# by hand
http:
  routers:
    web: {rule: a, service: one}
    file: {rule: b, service: one@file}
    docker: {rule: c, service: one@docker}
    shop: {rule: d, service: mix}
  services:
    # the main one
    one: {loadBalancer: {servers: [{url: 'http://1'}], passHostHeader: false, sticky: {cookie: {name: s}}, serversTransport: tp, healthCheck: {path: /a, future: x}}}
    two: {loadBalancer: {servers: [{url: 'http://2'}]}}
    mix: {weighted: {services: [{name: mix-backend-1, weight: 1}, {name: one, weight: 2}, {name: one@docker}]}}
    mix-backend-1: {loadBalancer: {servers: [{url: 'http://m'}]}}
    mix-backend-9: {loadBalancer: {servers: [{url: 'http://by-hand'}]}}
  middlewares:
    err: {errors: {status: ['500'], service: one, query: /}}
tcp:
  routers:
    db: {rule: x, service: one}
`

const svcFileB = "http:\n  routers:\n    far: {rule: e, service: one}\n    uses-child: {rule: f, service: mix-backend-1}\n  services:\n    three: {failover: {service: one, fallback: two}}\n    three-b: {loadBalancer: {servers: [{url: 'http://3'}]}}\n"

const svcSettings = `managed_middlewares:
  svc::mix: {kind: composite-service, type: weighted, children: [mix-backend-1, one, one@docker], file: dynamic.yml}
  svc::mix-backend-1: {kind: composite-service, type: loadBalancer, child: true, parent: mix, file: dynamic.yml}
  svc::three: {kind: composite-service, type: failover, children: [one, two], file: b.yml}
disabled_routes:
  "off": {protocol: http, router: {rule: x, service: one}, service: {}}
  "agent_a1::far": {protocol: http, router: {rule: x, service: one}, service: {}}
  "offtcp": {protocol: tcp, router: {rule: x, service: one}, service: {}}
`

func (h *entityGate) call(method, path string, body any) *httptest.ResponseRecorder {
	h.t.Helper()
	raw := ""
	if body != nil {
		b, _ := json.Marshal(body)
		raw = string(b)
	}
	w := h.do(method, path, raw, nil)
	return w
}

func svc(name, original, kind string, children ...string) map[string]any {
	list := []any{}
	for _, c := range children {
		child := map[string]any{"kind": "manual", "address": c}
		if ref, ok := strings.CutPrefix(c, "="); ok {
			child = map[string]any{"kind": "service", "name": ref}
		}
		list = append(list, child)
	}
	return map[string]any{"name": name, "originalName": original, "type": kind, "children": list}
}

func svcRefsIn(t *testing.T, texts ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch x := v.(type) {
		case *routes.Dict:
			for _, k := range x.Keys {
				s, isText := x.M[k].(string)
				if isText && (k == "service" || k == "fallback" || k == "name" && strings.Contains(path, "/services[")) {
					out[path+"/"+k] = s
					continue
				}
				walk(path+"/"+k, x.M[k])
			}
		case []any:
			for i, e := range x {
				walk(fmt.Sprintf("%s[%d]", path, i), e)
			}
		}
	}
	for _, text := range texts {
		p, err := routes.ParseText("f.yml", text)
		if err != nil || p.Error != nil {
			t.Fatalf("%v\n%s", err, text)
		}
		walk("", p.Display)
	}
	return out
}

func TestServiceRenameTouchesOnlyItsOwnUsers(t *testing.T) {
	h := newEntityGate(t, svcFileA, svcFileB, svcSettings)
	want := svcRefsIn(t, svcFileA, svcFileB)
	if w := h.call("POST", "/api/services", svc("uno", "one", "loadBalancer", "10.0.0.1:80")); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, path := range []string{"/http/routers/web", "/http/routers/file", "/http/routers/far", "/http/middlewares/err/errors", "/http/services/three/failover"} {
		want[path+"/service"] = "uno"
	}
	want["/http/services/mix/weighted/services[1]/name"] = "uno"
	now := h.files()
	if got := svcRefsIn(t, now[0], now[1]); !reflect.DeepEqual(got, want) {
		t.Errorf("references\n got %v\nwant %v", got, want)
	}
	for _, kept := range []string{"passHostHeader: false", "sticky: {cookie: {name: s}}", "serversTransport: tp", "healthCheck: {path: /a, future: x}", "http://10.0.0.1:80", "# the main one"} {
		if !strings.Contains(now[0], kept) {
			t.Errorf("%q is gone\n%s", kept, now[0])
		}
	}
	s, _ := h.api.readableSettings()
	off, _ := dictSetting(s, "disabled_routes")
	for key, service := range map[string]string{"off": "uno", "agent_a1::far": "one", "offtcp": "one"} {
		snap, _ := off.Get(key)
		router, _ := snap.(yamlrt.Map).Get("router")
		if got, _ := router.(yamlrt.Map).Get("service"); got != service {
			t.Errorf("disabled %s uses %v, want %s", key, got, service)
		}
	}
}

func TestTakenServiceNamesAreRefused(t *testing.T) {
	h := newEntityGate(t, svcFileA, svcFileB, svcSettings)
	before, settings := h.files(), h.manager()
	h.refuses("rename onto another", h.call("POST", "/api/services", svc("two", "one", "loadBalancer", "a:1")), 409, "A service named 'two' already exists")
	h.refuses("rename onto one in the other file", h.call("POST", "/api/services", svc("three-b", "one", "loadBalancer", "a:1")), 409, "already exists")
	h.refuses("new composite over a service", h.call("POST", "/api/services", svc("two", "", "weighted", "a:1", "b:1")), 409, "already exists")
	h.refuses("new load balancer over a service", h.call("POST", "/api/services", svc("two", "", "loadBalancer", "a:1")), 409, "A service named 'two' already exists")
	h.refuses("new load balancer over one in the other file", h.call("POST", "/api/services", svc("three-b", "", "loadBalancer", "a:1")), 409, "already exists")
	h.refuses("new composite over an own one", h.call("POST", "/api/services", svc("mix", "", "weighted", "a:1", "b:1")), 409, "already exists")
	h.refuses("child named like a service", h.call("POST", "/api/services", svc("mix", "mix", "weighted", "a:1", "b:1", "c:1", "d:1", "e:1", "f:1", "g:1", "h:1", "i:1")), 409, "A service named 'mix-backend-9' already exists")
	h.refuses("not managed", h.call("POST", "/api/services", svc("x", "gone", "loadBalancer", "a:1")), 403, "not managed here")
	h.refuses("cycle over two files", h.call("POST", "/api/services", svc("one", "one", "weighted", "=three")), 400, "would make a cycle")
	if h.files() != before || h.manager() != settings {
		t.Errorf("a refused save changed something\n%s", h.files())
	}
	if w := h.call("POST", "/api/services", svc("fresh", "", "weighted", "=one@docker", "=two")); w.Code != 200 {
		t.Errorf("a docker service of the same name: %d %s", w.Code, w.Body)
	}
	if w := h.call("POST", "/api/services", svc("two", "two", "loadBalancer", "a:1")); w.Code != 200 {
		t.Errorf("an edit: %d %s", w.Code, w.Body)
	}
}

func TestOnlyUnusedOwnChildrenAreRemoved(t *testing.T) {
	h := newEntityGate(t, svcFileA, svcFileB, svcSettings)
	before := h.files()
	h.refuses("child used in the other file", h.call("POST", "/api/services", svc("mix", "mix", "weighted", "=one")), 409, "mix-backend-1 is still used by uses-child")
	h.refuses("delete, child used in the other file", h.call("DELETE", "/api/services/mix?force=0", nil), 409, "still used by")
	if h.files() != before {
		t.Error("a refused save changed a file")
	}
	os.WriteFile(h.b, []byte(strings.Replace(svcFileB, "mix-backend-1", "two", 1)), 0o644)
	if w := h.call("POST", "/api/services", svc("mix", "mix", "weighted", "=one")); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if now := h.files()[0]; strings.Contains(now, "mix-backend-1") || !strings.Contains(now, "by-hand") {
		t.Errorf("own child kept or a foreign one removed\n%s", now)
	}
	if strings.Contains(h.manager(), "svc::mix-backend-1") || !strings.Contains(h.manager(), "svc::mix:") {
		t.Errorf("ledger\n%s", h.manager())
	}
}

func TestServiceDeleteKeepsWhatOthersNeed(t *testing.T) {
	noShop := strings.Replace(svcFileA, "    shop: {rule: d, service: mix}\n", "", 1)
	h := newEntityGate(t, noShop, svcFileB, svcSettings)
	before := h.files()
	h.refuses("a child used elsewhere", h.call("DELETE", "/api/services/mix", nil), 409, "mix-backend-1 is still used by uses-child")
	if h.files() != before {
		t.Error("a refused delete changed a file")
	}
	if w := h.call("DELETE", "/api/services/mix?force=1", nil); w.Code != 200 || !strings.Contains(h.files()[0], "    mix-backend-1:") || strings.Contains(h.files()[0], "    mix:") {
		t.Errorf("forced: %d %s\n%s", w.Code, w.Body, h.files()[0])
	}
	chained := strings.NewReplacer("service: one, query", "service: parent, query", "    two: {load", "    parent: {weighted: {services: [{name: two}]}}\n    two: {load").Replace(svcFileA)
	h = newEntityGate(t, chained, svcFileB, svcSettings)
	before = h.files()
	w := h.call("DELETE", "/api/services/two?force=1", nil)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "parent is still used by err") || h.files() != before {
		t.Errorf("a parent a middleware needs: %d %s", w.Code, w.Body)
	}
}

func TestServiceAnswersShowTheRealNames(t *testing.T) {
	const a = "http:\n  routers:\n    '{{ env \"N\" }}-web': {rule: a, service: one, middlewares: [m]}\n  services:\n    one: {loadBalancer: {servers: [{url: x}]}}\n    mix: {weighted: {services: [{name: '{{ env \"S\" }}'}, {name: one}]}}\n  middlewares:\n    m: {compress: {}}\n"
	h := newEntityGate(t, a, "http: {}\n", "")
	for what, w := range map[string]*httptest.ResponseRecorder{"service": h.call("DELETE", "/api/services/one", nil), "middleware": h.form("/delete-middleware/m")} {
		if w.Code != 409 || !strings.Contains(w.Body.String(), `"inUseBy":["{{ env \"N\" }}-web"]`) {
			t.Errorf("%s: %d %s", what, w.Code, w.Body)
		}
	}
	if w := h.call("POST", "/api/services/mix/ownership", map[string]any{"adopt": true}); w.Code != 200 || !strings.Contains(h.manager(), `- '{{ env "S" }}'`) || strings.Contains(h.manager(), "__TM_") {
		t.Errorf("%d %s\n%s", w.Code, w.Body, h.manager())
	}
	if w := h.call("POST", "/api/services", svc("mixed", "mix", "weighted", "=one")); w.Code != 200 {
		t.Errorf("an adopted service with a template can be renamed: %d %s", w.Code, w.Body)
	}
}

func TestServiceDeleteFollowsTraefik(t *testing.T) {
	h := newEntityGate(t, svcFileA, svcFileB, svcSettings)
	w := h.call("DELETE", "/api/services/one", nil)
	if w.Code != 409 || !strings.Contains(w.Body.String(), `"middlewares":["err"]`) {
		t.Errorf("used by a middleware: %d %s", w.Code, w.Body)
	}
	os.WriteFile(h.cfg, []byte(strings.Replace(svcFileA, "service: one, query", "service: two, query", 1)), 0o644)
	w = h.call("DELETE", "/api/services/one", nil)
	var body struct {
		InUseBy, Parents []string
	}
	json.Unmarshal(w.Body.Bytes(), &body)
	if w.Code != 409 || !reflect.DeepEqual(body.InUseBy, []string{"far", "file", "off", "web"}) || !reflect.DeepEqual(body.Parents, []string{"mix", "three"}) {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	h.refuses("docker service", h.call("DELETE", "/api/services/one@docker?force=1", nil), 404, "Service not found")
	if w = h.call("DELETE", "/api/services/one@file?force=true", nil); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	now := h.files()
	for _, kept := range []string{"docker: {rule: c, service: one@docker}", "db: {rule: x, service: one}", "shop:", "name: one@docker"} {
		if !strings.Contains(now[0], kept) {
			t.Errorf("%q is gone\n%s", kept, now[0])
		}
	}
	for _, gone := range []string{"web:", "file:", "    one:", "far:", "service: one,"} {
		if strings.Contains(now[0]+now[1], "    "+strings.TrimSpace(gone)) {
			t.Errorf("%q is still there\n%s", gone, now)
		}
	}
	if !strings.Contains(now[1], "three: {failover: {fallback: two}}") || !strings.Contains(h.manager(), `service: one`) {
		t.Errorf("%s", now[1])
	}
}

func TestServiceEditsNeedReadableFiles(t *testing.T) {
	h := newEntityGate(t, svcFileA, "http: [\n", svcSettings)
	before := h.files()
	h.refuses("save", h.call("POST", "/api/services", svc("one", "one", "loadBalancer", "a:1")), 409, "b.yml could not be parsed")
	h.refuses("delete", h.call("DELETE", "/api/services/two?force=1", nil), 409, "b.yml could not be parsed")
	if w := h.call("POST", "/api/services/mix/ownership", map[string]any{"adopt": false}); w.Code != 200 || strings.Contains(h.manager(), "svc::mix:") {
		t.Errorf("release: %d %s", w.Code, w.Body)
	}
	h.refuses("list as body", h.do("POST", "/api/services", `["x"]`, nil), 400, "Invalid request body")
	h.refuses("unknown agent", h.call("POST", "/api/services", map[string]any{"name": "a", "type": "loadBalancer", "children": []any{map[string]any{"address": "x"}}, "agent_id": "zz"}), 404, "Agent not found")
	h.refuses("unknown agent, delete", h.call("DELETE", "/api/services/two?agent_id=zz&force=1", nil), 404, "Agent not found")
	h.refuses("number as agent", h.call("POST", "/api/services", map[string]any{"name": "a", "agent_id": 5}), 400, "Invalid request body")
	if h.files() != before {
		t.Error("a refused request changed a file")
	}
}

func TestLiveServicesKeepRowsOfDisabledRoutes(t *testing.T) {
	const rows = `managed_middlewares:
  svc::gone: {kind: composite-service, type: weighted, children: [], file: ''}
  svc::parked: {kind: composite-service, type: weighted, children: [parked-backend-1], file: ''}
  svc::parked-backend-1: {kind: composite-service, type: loadBalancer, child: true, parent: parked, file: ''}
  agent_a1::svc::far: {kind: composite-service, type: weighted, children: [], file: ''}
disabled_routes:
  "off": {protocol: http, router: {rule: x, service: parked}, service: {weighted: {services: [{name: parked-backend-1}]}}}
`
	h := newEntityGate(t, svcFileA, svcFileB, rows)
	w := h.call("GET", "/api/traefik/services", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ownedChildren":["parked-backend-1"],"ownedServices":["parked"]`) {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if m := h.manager(); strings.Contains(m, "svc::gone") || !strings.Contains(m, "svc::parked:") || !strings.Contains(m, "agent_a1::svc::far") {
		t.Errorf("rows\n%s", m)
	}
	h = newEntityGate(t, svcFileA, "http: [\n", rows)
	before := h.manager()
	if h.do("GET", "/api/traefik/services", "", nil); h.manager() != before {
		t.Error("rows were removed although a file could not be read")
	}
}

func TestStaleRowsAreRemovedUnderTheEditLock(t *testing.T) {
	h := newEntityGate(t, svcFileA, svcFileB, "managed_middlewares:\n  svc::gone: {kind: composite-service, type: weighted, children: [], file: ''}\n")
	unlock, ok := fileio.StrictEditLock(h.settings, "config:local")
	if !ok {
		t.Fatal("lock")
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- h.do("GET", "/api/traefik/services", "", nil) }()
	select {
	case w := <-done:
		unlock()
		t.Fatalf("answered while another edit held the lock: %d", w.Code)
	case <-time.After(300 * time.Millisecond):
	}
	unlock()
	if w := <-done; w.Code != 200 || strings.Contains(h.manager(), "svc::gone") {
		t.Errorf("%d\n%s", w.Code, h.manager())
	}
}

func TestAgentServiceEdits(t *testing.T) {
	agentRows := strings.NewReplacer("  svc::", "  agent_a1::svc::").Replace(svcSettings)
	f := newFileAgent(t, false, "dynamic.yml", svcFileA, "b.yml", svcFileB)
	h := &entityGate{helpGate: agentGate(t, map[string]string{"a1": f.srv.URL}), t: t}
	h.appendSettings(t, agentRows)
	body := svc("uno", "one", "loadBalancer", "10.0.0.1:80")
	body["agent_id"] = "a1"
	if w := h.call("POST", "/api/services", body); w.Code != 200 || strings.Join(f.posts, " ") != "dynamic.yml b.yml" {
		t.Fatalf("%d %s, written %v", w.Code, w.Body, f.posts)
	}
	refs := svcRefsIn(t, f.files["dynamic.yml"], f.files["b.yml"])
	if refs["/http/routers/far/service"] != "uno" || refs["/tcp/routers/db/service"] != "one" || refs["/http/routers/docker/service"] != "one@docker" || !strings.Contains(f.files["dynamic.yml"], "sticky: {cookie: {name: s}}") {
		t.Errorf("%v\n%s", refs, f.files["dynamic.yml"])
	}
	local, _ := os.ReadFile(h.cfg)
	if strings.Contains(string(local), "uno") {
		t.Error("the Host's file changed")
	}
	f = newFileAgent(t, true, "only.yml", svcFileA)
	h = &entityGate{helpGate: agentGate(t, map[string]string{"a1": f.srv.URL}), t: t}
	body = svc("fresh", "", "loadBalancer", "a:1")
	body["agent_id"], body["configFile"] = "a1", "other.yml"
	if w := h.call("POST", "/api/services", body); w.Code != 200 || len(f.files) != 1 || !strings.Contains(f.files["only.yml"], "fresh:") {
		t.Errorf("single file agent: %d %s, files %v", w.Code, w.Body, f.names)
	}
}

func TestAgentKeyStaysOnTheAgent(t *testing.T) {
	other := 0
	away := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { other++ }))
	defer away.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, away.URL+"/x", http.StatusFound) }))
	defer srv.Close()
	h := agentGate(t, map[string]string{"a1": srv.URL})
	h.do("GET", "/api/traefik/services?agent_id=a1", "", nil)
	h.do("DELETE", "/api/services/one?agent_id=a1", "", nil)
	h.do("POST", "/delete-middleware/auth", "agent_id=a1", formHeaders)
	if other != 0 {
		t.Errorf("%d requests followed a redirect", other)
	}
}

func TestServiceEditsShareTheLockWithV1(t *testing.T) {
	py := v1Python(t)
	h := newEntityGate(t, strings.Replace(raceBase, "  services:\n", "  services:\n    r0: {loadBalancer: {servers: [{url: 'http://r'}]}}\n", 1), svcFileB, "")
	const n = 25
	cfg := raceV1(t, h, py, 2*n, func(i int) {
		if w := h.call("POST", "/api/services", svc(fmt.Sprintf("r%d", i+1), fmt.Sprintf("r%d", i), "loadBalancer", "a:1")); w.Code != 200 {
			t.Fatalf("rename %d: %d %s", i, w.Code, w.Body)
		}
		if w := h.call("POST", "/api/services", svc(fmt.Sprintf("keep%d", i), "", "weighted", "a:1", "b:1")); w.Code != 200 {
			t.Fatalf("save %d: %d %s", i, w.Code, w.Body)
		}
	})
	services := cfg.M["http"].(*routes.Dict).M["services"].(*routes.Dict)
	for i := range n {
		if name := fmt.Sprintf("keep%d", i); !services.Has(name) || !services.Has(name+"-backend-2") || !strings.Contains(h.manager(), "svc::"+name+":") {
			t.Errorf("%s lost", name)
		}
	}
	if !services.Has(fmt.Sprintf("r%d", n)) || services.Has("r0") {
		t.Errorf("renames lost: %v", services.Keys)
	}
}

func TestAServiceIsUpdatedWithoutTheOriginalName(t *testing.T) {
	h := newEntityGate(t, svcFileA, svcFileB, svcSettings)
	body := func(name, kind string, children ...string) map[string]any {
		out := svc(name, "", kind, children...)
		delete(out, "originalName")
		return out
	}
	before, settings := h.files(), h.manager()
	h.refuses("another type", h.call("POST", "/api/services", body("two", "weighted", "c:9", "d:9")), 409, "already exists")
	if h.files() != before || h.manager() != settings {
		t.Errorf("a refused save changed something\n%s", h.files())
	}
	for _, name := range []string{"one", "three-b"} {
		if w := h.call("POST", "/api/services", body(name, "loadBalancer", "c:9")); w.Code != 200 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	now := h.files()
	if !strings.Contains(now[0], "http://c:9") || !strings.Contains(now[0], "passHostHeader: false") || !strings.Contains(now[0], "serversTransport: tp") {
		t.Errorf("one\n%s", now[0])
	}
	if !strings.Contains(now[1], "http://c:9") {
		t.Errorf("three-b\n%s", now[1])
	}
	if w := h.call("POST", "/api/services", body("mix", "weighted", "c:9", "d:9")); w.Code != 200 {
		t.Errorf("mix: %d %s", w.Code, w.Body)
	}
}
