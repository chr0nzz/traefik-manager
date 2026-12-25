package routesapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routes"
)

const mwFileA = `# hand written
http:
  routers:
    plain: {rule: a, service: s, middlewares: [auth, gzip]}
    named: {rule: b, service: s, middlewares: ["auth@file"]}
    docker: {rule: c, service: s, middlewares: ["auth@docker", gzip]}
    chained: {rule: d, service: s, middlewares: [secure]}
  middlewares:
    # who may enter
    auth: {basicAuth: {users: ["a:b"]}}
    gzip: {compress: {}}
    secure: {chain: {middlewares: [gzip, auth]}}
    lonely: {chain: {middlewares: [auth]}}
tcp:
  routers:
    db: {rule: x, service: s, middlewares: [auth]}
  middlewares:
    allow: {ipAllowList: {sourceRange: [10.0.0.0/8]}}
`

const mwFileB = "http:\n  routers:\n    other: {rule: e, service: s, middlewares: [gzip, auth]}\n  middlewares:\n    second: {compress: {}}\n"

const mwDisabled = `disabled_routes: {"off": {"protocol": "http", "router": {"rule": "f", "service": "s", "middlewares": ["auth", "gzip"]}, "service": {}}, "agent_a1::far": {"protocol": "http", "router": {"middlewares": ["auth"]}}}
`

type entityGate struct {
	*helpGate
	t *testing.T
	b string
}

func newEntityGate(t *testing.T, a, b, extra string) *entityGate {
	t.Helper()
	h := &entityGate{helpGate: newHelpGate(t, extra+"traefik_api_url: http://127.0.0.1:1\n", nil), t: t}
	h.api.Reach = &reach.Client{Getter: &reach.HTTPGetter{Client: reach.NewHTTPClient(func(string) string { return "" })}}
	h.b = filepath.Join(h.dir, "b.yml")
	os.WriteFile(h.cfg, []byte(a), 0o644)
	os.WriteFile(h.b, []byte(b), 0o644)
	h.env["CONFIG_PATHS"] = h.cfg + "," + h.b
	return h
}

func (h *entityGate) files() [2]string {
	a, _ := os.ReadFile(h.cfg)
	b, _ := os.ReadFile(h.b)
	return [2]string{string(a), string(b)}
}

func (h *entityGate) manager() string {
	b, _ := readSettings(h.settings)
	return string(b)
}

func (h *entityGate) form(path string, fields ...string) *httptest.ResponseRecorder {
	h.t.Helper()
	v := url.Values{}
	for i := 0; i+1 < len(fields); i += 2 {
		v.Set(fields[i], fields[i+1])
	}
	w := h.do("POST", path, v.Encode(), formHeaders)
	return w
}

func (h *entityGate) saveMw(name, content string, more ...string) *httptest.ResponseRecorder {
	h.t.Helper()
	return h.form("/save-middleware", append([]string{"middlewareName", name, "middlewareContent", content}, more...)...)
}

func (h *entityGate) editMw(old, name, content string, more ...string) *httptest.ResponseRecorder {
	h.t.Helper()
	return h.saveMw(name, content, append([]string{"isMwEdit", "true", "originalMwId", old}, more...)...)
}

func (h *entityGate) refuses(what string, w *httptest.ResponseRecorder, status int, text string) {
	h.t.Helper()
	if w.Code != status || !strings.Contains(w.Body.String(), text) {
		h.t.Errorf("%s: %d %s, want %d with %q", what, w.Code, w.Body, status, text)
	}
}

func mwLists(t *testing.T, texts ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, text := range texts {
		p, err := routes.ParseText("f.yml", text)
		if err != nil || p.Error != nil {
			t.Fatalf("%v %v\n%s", err, p, text)
		}
		for _, proto := range []string{"http", "tcp"} {
			block, _ := p.Display.M[proto].(*routes.Dict)
			if block == nil {
				continue
			}
			routers, _ := block.M["routers"].(*routes.Dict)
			if routers == nil {
				continue
			}
			for _, name := range routers.Keys {
				out[proto+"/"+name] = fmt.Sprint(routers.M[name].(*routes.Dict).M["middlewares"])
			}
		}
	}
	return out
}

func TestMiddlewareEditsTouchOnlyRoutesThatUseIt(t *testing.T) {
	before := mwLists(t, mwFileA, mwFileB)
	for _, tc := range []struct {
		name string
		do   func(h *entityGate) *httptest.ResponseRecorder
		want map[string]string
		off  string
		gone string
	}{
		{"force delete", func(h *entityGate) *httptest.ResponseRecorder {
			return h.form("/delete-middleware/auth", "force", "true")
		}, map[string]string{"http/plain": "[gzip]", "http/named": "<nil>", "http/other": "[gzip]"}, "[gzip]", "secure: {chain: {middlewares: [gzip]}}\n    lonely: {chain: {middlewares: []}}"},
		{"rename", func(h *entityGate) *httptest.ResponseRecorder {
			return h.editMw("auth", "login", "basicAuth: {users: [\"a:b\"]}", "configFile", "dynamic.yml")
		}, map[string]string{"http/plain": "[login gzip]", "http/named": "[login]", "http/other": "[gzip login]"}, "[login gzip]", "secure: {chain: {middlewares: [gzip, login]}}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newEntityGate(t, mwFileA, mwFileB, mwDisabled)
			if w := tc.do(h); w.Code != 200 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			now := h.files()
			want := map[string]string{}
			for k, v := range before {
				want[k] = v
			}
			for k, v := range tc.want {
				want[k] = v
			}
			if got := mwLists(t, now[0], now[1]); !reflect.DeepEqual(got, want) {
				t.Errorf("middlewares of the routes\n got %v\nwant %v", got, want)
			}
			if !strings.Contains(now[0], tc.gone) || !strings.Contains(now[0], "# who may enter") {
				t.Errorf("file\n%s", now[0])
			}
			s, _ := h.api.readableSettings()
			disabled, _ := dictSetting(s, "disabled_routes")
			b, _ := json.Marshal(disabled)
			text := string(b)
			lists := strings.NewReplacer("[gzip]", `"Value":["gzip"]`, "[login gzip]", `"Value":["login","gzip"]`).Replace(tc.off)
			if !strings.Contains(text, lists) || !strings.Contains(text, `"Value":["auth"]`) {
				t.Errorf("disabled routes: %s", text)
			}
		})
	}
}

func TestTakenMiddlewareNamesAreRefused(t *testing.T) {
	h := newEntityGate(t, mwFileA, mwFileB, "")
	before := h.files()
	h.refuses("new", h.saveMw("auth", "compress: {}"), 409, "A middleware named auth already exists")
	h.refuses("new, other file", h.saveMw("second", "compress: {}"), 409, "already exists")
	h.refuses("new, into the other file", h.saveMw("auth", "compress: {}", "configFile", "b.yml"), 409, "already exists")
	h.refuses("rename", h.editMw("gzip", "auth", "compress: {}"), 409, "already exists")
	h.refuses("rename onto the other file", h.editMw("gzip", "second", "compress: {}"), 409, "already exists")
	h.refuses("tcp block onto a tcp name", h.saveMw("allow", "tcp: {middlewares: {x: {inFlightConn: {amount: 1}}}}"), 409, "already exists")
	if h.files() != before {
		t.Errorf("a refused save changed a file\n%s", h.files())
	}
	if w := h.saveMw("auth", "inFlightConn: {amount: 1}", "mwProtocol", "tcp"); w.Code != 200 {
		t.Errorf("the same name for TCP: %d %s", w.Code, w.Body)
	}
}

func TestMiddlewareDeleteNamesWhatOpens(t *testing.T) {
	h := newEntityGate(t, mwFileA, mwFileB, mwDisabled)
	w := h.form("/delete-middleware/auth")
	var body struct {
		OK      bool
		InUseBy []string
		Opens   []string
		Warning string
		Message string
	}
	json.Unmarshal(w.Body.Bytes(), &body)
	if w.Code != 409 || body.OK || !reflect.DeepEqual(body.InUseBy, []string{"named", "off", "other", "plain", "lonely", "secure"}) ||
		!reflect.DeepEqual(body.Opens, []string{"chained", "named", "off", "other", "plain"}) || !strings.HasSuffix(body.Message, body.Warning) ||
		body.Warning != "Without it, these routes lose their sign-in or allow list: chained, named, off, other, plain" {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	w = h.form("/delete-middleware/gzip")
	if w.Code != 409 || strings.Contains(w.Body.String(), "warning") || strings.Contains(w.Body.String(), "opens") {
		t.Errorf("not a sign-in: %d %s", w.Code, w.Body)
	}
}

const chainFile = `http:
  routers:
    open: {rule: a, service: s, middlewares: [guarded]}
    deep:
      rule: b
      service: s
      middlewares:
        - outer
    free: {rule: c, service: s, middlewares: [gzip]}
  middlewares:
    allow:
      ipAllowList:
        sourceRange: [10.0.0.0/8]
    # who may enter
    guarded:
      chain:
        middlewares:
          - allow@file # only this one
    gzip: {compress: {}}
`

const chainOther = "http:\n  middlewares:\n    outer: {chain: {middlewares: [guarded, gzip]}}\n    twice: {Chain: {Middlewares: [allow, allow]}}\n"

func TestForceDeleteOfTheOnlyMemberKeepsAnEmptyChain(t *testing.T) {
	h := newEntityGate(t, chainFile, chainOther, "")
	before := h.files()
	w := h.form("/delete-middleware/allow", "mwProtocol", "http")
	var body struct{ InUseBy, Opens []string }
	json.Unmarshal(w.Body.Bytes(), &body)
	if w.Code != 409 || !reflect.DeepEqual(body.InUseBy, []string{"guarded", "twice"}) || !reflect.DeepEqual(body.Opens, []string{"deep", "open"}) || h.files() != before {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w = h.form("/delete-middleware/allow", "force", "true"); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	now := h.files()
	if !strings.Contains(now[0], "# who may enter\n    guarded:\n      chain:\n        middlewares: []\n") || strings.Contains(now[0], "allow") {
		t.Errorf("file\n%s", now[0])
	}
	if !strings.Contains(now[1], "twice: {Chain: {Middlewares: []}}") || !strings.Contains(now[1], "outer: {chain: {middlewares: [guarded, gzip]}}") {
		t.Errorf("other file\n%s", now[1])
	}
	if got, want := mwLists(t, now[0], now[1]), mwLists(t, before[0], before[1]); !reflect.DeepEqual(got, want) {
		t.Errorf("middlewares of the routes %v, want %v", got, want)
	}
	if w = h.form("/delete-middleware/gzip", "force", "true"); w.Code != 200 || !strings.Contains(h.files()[1], "middlewares: [guarded]") {
		t.Errorf("a delete after it: %d %s", w.Code, w.Body)
	}
	if w = h.form("/delete-middleware/guarded", "force", "true"); w.Code != 200 || !strings.Contains(h.files()[1], "outer: {chain: {middlewares: []}}") {
		t.Errorf("a chain that is the only member of a chain: %d %s\n%s", w.Code, w.Body, h.files()[1])
	}
	if all := h.files(); strings.Contains(strings.ToLower(all[0]+all[1]), "chain: {}") {
		t.Errorf("an empty chain block\n%s\n%s", all[0], all[1])
	}
}

func TestMiddlewareSaveWritesNothingWhenAFileIsBroken(t *testing.T) {
	for name, broken := range map[string]string{"syntax": "http: [\n", "twice": "a: 1\na: 2\n", "two documents": "a: 1\n---\nb: 2\n", "not text": "a: \xff\n"} {
		t.Run(name, func(t *testing.T) {
			h := newEntityGate(t, mwFileA, broken, "")
			before := h.files()
			h.refuses("rename", h.editMw("auth", "login", "compress: {}"), 409, "b.yml could not be parsed, so nothing was saved")
			h.refuses("protocol", h.editMw("allow", "allow", "ipAllowList: {}", "originalMwProtocol", "tcp"), 409, "b.yml could not be parsed")
			h.refuses("delete", h.form("/delete-middleware/gzip", "force", "true"), 409, "b.yml could not be parsed")
			if h.files() != before {
				t.Error("a file changed")
			}
			if _, err := os.Stat(h.env["BACKUP_DIR"]); err == nil {
				t.Error("a backup was made")
			}
			if w := h.editMw("gzip", "gzip", "compress: {minResponseBodyBytes: 5}"); w.Code != 200 {
				t.Errorf("an edit that needs no other file: %d %s", w.Code, w.Body)
			}
			h.refuses("into the broken file", h.saveMw("fresh", "compress: {}", "configFile", "b.yml"), 409, "b.yml could not be parsed")
		})
	}
}

func TestMiddlewareProtocolChoice(t *testing.T) {
	both := mwFileA + "    auth: {inFlightConn: {amount: 2}}\n"
	h := newEntityGate(t, both, mwFileB, "")
	h.refuses("delete", h.form("/delete-middleware/auth", "force", "true"), 409, "exists as an HTTP and as a TCP middleware")
	h.refuses("edit", h.editMw("auth", "auth", "compress: {}"), 409, "exists as an HTTP and as a TCP middleware")
	h.refuses("protocol it does not have", h.form("/delete-middleware/gzip", "mwProtocol", "tcp"), 404, "not found")
	if w := h.form("/delete-middleware/auth", "force", "true", "mwProtocol", "TCP"); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	got := mwLists(t, h.files()[0])
	if got["tcp/db"] != "<nil>" || got["http/plain"] != "[auth gzip]" || !strings.Contains(h.files()[0], "auth: {basicAuth") {
		t.Errorf("%v\n%s", got, h.files()[0])
	}
	h = newEntityGate(t, mwFileA, mwFileB, "")
	h.refuses("used by HTTP routes", h.editMw("gzip", "gzip", "ipAllowList: {}", "mwProtocol", "tcp", "originalMwProtocol", "http"), 409, "gzip is still used by")
	if w := h.editMw("allow", "allow", "ipAllowList: {}", "mwProtocol", "http"); w.Code != 200 || strings.Contains(h.files()[0], "tcp:\n  middlewares") {
		t.Errorf("unused TCP middleware to HTTP: %d %s\n%s", w.Code, w.Body, h.files()[0])
	}
}

func TestProtocolChangeLeavesOtherReferencesAlone(t *testing.T) {
	h := newEntityGate(t, strings.Replace(mwFileA, "plain: {rule: a, service: s, middlewares: [auth, gzip]}", "plain: {rule: a, service: s, middlewares: [allow]}", 1), mwFileB, "")
	if w := h.editMw("allow", "allowed", "ipAllowList: {}", "mwProtocol", "http", "originalMwProtocol", "tcp"); w.Code != 200 || mwLists(t, h.files()[0])["http/plain"] != "[allow]" {
		t.Errorf("%d %s\n%s", w.Code, w.Body, h.files()[0])
	}
}

func TestMiddlewareStaysInOneFile(t *testing.T) {
	h := newEntityGate(t, mwFileA, mwFileB, "")
	if w := h.editMw("gzip", "gzip", "compress: {x: 1}", "configFile", "b.yml"); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if now := h.files(); strings.Contains(now[0], "gzip: {compress") || !strings.Contains(now[1], "gzip:\n      compress:\n        x: 1") {
		t.Errorf("moved: %s", now)
	}
	if w := h.editMw("second", "second", "compress: {y: 1}"); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if now := h.files(); strings.Contains(now[0], "second") || !strings.Contains(now[1], "y: 1") {
		t.Errorf("edited without a file name: %s", now)
	}
	h = newEntityGate(t, mwFileA, mwFileB, "")
	third := filepath.Join(h.dir, "c.yml")
	os.WriteFile(third, []byte(mwFileB), 0o644)
	h.env["CONFIG_PATHS"] += "," + third
	h.refuses("in two other files", h.editMw("second", "second", "compress: {}", "configFile", "dynamic.yml"), 409, "second is defined in several files: b.yml, c.yml")
	h.refuses("in two files, none named", h.editMw("second", "second", "compress: {}"), 409, "several files")
	if w := h.form("/delete-middleware/second", "configFile", "c.yml"); w.Code != 200 || !strings.Contains(h.files()[1], "second:") {
		t.Errorf("delete in one of two files: %d %s", w.Code, w.Body)
	}
}

func TestDeletingOneOfTwoCopiesKeepsTheRoutes(t *testing.T) {
	h := newEntityGate(t, mwFileA, mwFileB+"    gzip: {compress: {}}\n", "")
	if w := h.form("/delete-middleware/gzip", "configFile", "b.yml", "force", "true"); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	now := h.files()
	if !reflect.DeepEqual(mwLists(t, now[0], now[1]), mwLists(t, mwFileA, mwFileB)) || strings.Contains(now[1], "    gzip:") {
		t.Errorf("%s", now)
	}
}

func TestOddMiddlewareRequestsAreRefused(t *testing.T) {
	h := newEntityGate(t, mwFileA, mwFileB, "")
	before := h.files()
	for _, file := range []string{"nope.yml", "../dynamic.yml", "manager.yml", "/etc/passwd", "a\\b"} {
		h.refuses("save into "+file, h.saveMw("fresh", "compress: {}", "configFile", file), 400, "cannot be used")
		h.refuses("delete from "+file, h.form("/delete-middleware/gzip", "configFile", file, "force", "1"), 400, "cannot be used")
	}
	for _, name := range []string{"gone", "auth@file", "auth@docker", "..", "<b>", "AUTH"} {
		h.refuses("delete "+name, h.form("/delete-middleware/"+url.PathEscape(name), "force", "true"), 404, "not found")
	}
	h.refuses("unknown agent, save", h.saveMw("fresh", "compress: {}", "agent_id", "zz"), 404, "Agent not found")
	h.refuses("unknown agent, delete", h.form("/delete-middleware/gzip", "agent_id", "zz", "force", "true"), 404, "Agent not found")
	if h.files() != before {
		t.Error("a refused request changed a file")
	}
}

func agentMw(h *helpGate, old, name, content, file string) *httptest.ResponseRecorder {
	v := url.Values{"middlewareName": {name}, "middlewareContent": {content}, "configFile": {file}, "agent_id": {"a1"}, "mwProtocol": {"http"}}
	if old != "" {
		v.Set("isMwEdit", "true")
		v.Set("originalMwId", old)
		v.Set("originalMwProtocol", "http")
	}
	return h.do("POST", "/save-middleware", v.Encode(), formHeaders)
}

func TestAgentMiddlewareEdits(t *testing.T) {
	f := newFileAgent(t, false, "dynamic.yml", mwFileA, "b.yml", mwFileB)
	h := agentGate(t, map[string]string{"a1": f.srv.URL})
	h.appendSettings(t, mwDisabled)
	if w := agentMw(h, "auth", "login", "basicAuth: {users: ['a:b']}", "dynamic.yml"); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	got := mwLists(t, f.files["dynamic.yml"], f.files["b.yml"])
	if got["http/plain"] != "[login gzip]" || got["http/docker"] != "[auth@docker gzip]" || got["tcp/db"] != "[auth]" || got["http/other"] != "[gzip login]" {
		t.Errorf("%v", got)
	}
	if strings.Join(f.posts, " ") != "dynamic.yml b.yml" {
		t.Errorf("written %v", f.posts)
	}
	saved, _ := readSettings(h.settings)
	if text := string(saved); !strings.Contains(text, "- login") || !strings.Contains(text, "- auth") {
		t.Errorf("disabled routes of the agent and the Host\n%s", text)
	}
	f = newFileAgent(t, false, "dynamic.yml", mwFileA, "b.yml", "http: [\n")
	h = agentGate(t, map[string]string{"a1": f.srv.URL})
	if w := agentMw(h, "auth", "login", "compress: {}", "dynamic.yml"); w.Code != 409 || !strings.Contains(w.Body.String(), "b.yml could not be parsed") || len(f.posts) != 0 {
		t.Errorf("broken second file: %d %s, written %v", w.Code, w.Body, f.posts)
	}
	f = newFileAgent(t, false, "dynamic.yml", mwFileA, "b.yml", mwFileB)
	f.onPost = func(name string) int { return map[string]int{"b.yml": 500}[name] }
	h = agentGate(t, map[string]string{"a1": f.srv.URL})
	if w := agentMw(h, "auth", "login", "compress: {}", "dynamic.yml"); w.Code != 500 || !strings.Contains(w.Body.String(), "dynamic.yml was saved, but b.yml could not be changed") {
		t.Errorf("second write fails: %d %s", w.Code, w.Body)
	}
}

func TestCommentsInsideFlowValuesStay(t *testing.T) {
	odd := strings.Replace(mwFileA, "    gzip: {compress: {}}\n", "    gzip: {compress: {\n      # inside\n      minResponseBodyBytes: 5}}\n", 1)
	h := newEntityGate(t, odd, mwFileB, "")
	before := h.files()
	w := h.do("POST", "/save-middleware", url.Values{"middlewareName": {"fresh"}, "middlewareContent": {"compress: {}"}}.Encode(), formHeaders)
	now := h.files()[0]
	if w.Code != 200 || !strings.Contains(now, "# inside") || strings.Replace(now, "    fresh:\n      compress: {}\n", "", 1) != before[0] {
		t.Errorf("answered %d %s\n%s", w.Code, w.Body, now)
	}
}

func TestAHugeLiveAnswerNamesNoUsers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/configs" {
			fmt.Fprintf(w, `{"files": [{"name": "dynamic.yml", "content": %q}], "single": false}`, mwFileA)
			return
		}
		fmt.Fprintf(w, `{"http": [%s1]}`, strings.Repeat("1,", 700_000))
	}))
	defer srv.Close()
	h := agentGate(t, map[string]string{"a1": srv.URL})
	if w := h.do("POST", "/delete-middleware/gzip", "agent_id=a1", formHeaders); w.Code != 409 || !strings.Contains(w.Body.String(), "still used by") {
		t.Errorf("answered %d %s", w.Code, w.Body)
	}
}

func TestSingleFileAgentMiddlewaresStayInItsFile(t *testing.T) {
	for _, single := range []any{true, nil} {
		f := newFileAgent(t, single, "only.yml", mwFileA)
		h := agentGate(t, map[string]string{"a1": f.srv.URL})
		w := agentMw(h, "", "fresh", "compress: {}", "new.yml")
		if single == nil {
			if w.Code != 409 || len(f.posts) != 0 {
				t.Errorf("an agent that does not say: %d %s", w.Code, w.Body)
			}
			continue
		}
		if w.Code != 200 || len(f.files) != 1 || !strings.Contains(f.files["only.yml"], "fresh:") || !strings.Contains(f.files["only.yml"], "auth: {basicAuth") {
			t.Errorf("%d %s\n%s", w.Code, w.Body, f.files["only.yml"])
		}
		if w := h.do("POST", "/delete-middleware/fresh", "agent_id=a1&configFile=new.yml&force=true", formHeaders); w.Code != 200 || strings.Contains(f.files["only.yml"], "fresh:") {
			t.Errorf("delete: %d %s", w.Code, w.Body)
		}
	}
}
