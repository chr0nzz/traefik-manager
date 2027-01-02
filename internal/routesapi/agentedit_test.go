package routesapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

type fileAgent struct {
	srv    *httptest.Server
	mu     sync.Mutex
	names  []string
	files  map[string]string
	single any
	posts  []string
	gets   int
	onGet  func(n int)
	onPost func(name string) int

	unreadable []any
	version    string
	stuck      *stuck
}

func newFileAgent(t *testing.T, single any, files ...string) *fileAgent {
	t.Helper()
	f := &fileAgent{files: map[string]string{}, single: single}
	for i := 0; i < len(files); i += 2 {
		f.names = append(f.names, files[i])
		f.files[files[i]] = files[i+1]
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fileAgent) serve(w http.ResponseWriter, r *http.Request) {
	if f.stuck != nil && r.URL.Path == "/api/traefik/version" {
		f.stuck.hang(w, r)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/api/static" {
		w.WriteHeader(404)
		w.Write([]byte(`{"ok": false, "code": "static_config_missing"}`))
		return
	}
	if r.URL.Path == "/api/traefik/version" {
		if f.version == "" {
			w.WriteHeader(502)
		}
		json.NewEncoder(w).Encode(map[string]any{"Version": f.version})
		return
	}
	if r.Method == "GET" {
		f.gets++
		if f.onGet != nil {
			f.onGet(f.gets)
		}
		list := []any{}
		for _, n := range f.names {
			list = append(list, map[string]any{"name": n, "content": f.files[n]})
		}
		body := map[string]any{"files": list}
		if f.unreadable != nil {
			body["unreadable"] = f.unreadable
		}
		if f.single != nil {
			body["single"] = f.single
		}
		json.NewEncoder(w).Encode(body)
		return
	}
	var in struct{ Name, Content string }
	json.NewDecoder(r.Body).Decode(&in)
	f.posts = append(f.posts, in.Name)
	if f.onPost != nil {
		if code := f.onPost(in.Name); code != 0 {
			w.WriteHeader(code)
			return
		}
	}
	name := in.Name
	if f.single == true {
		name = f.names[0]
	}
	if _, ok := f.files[name]; !ok {
		f.names = append(f.names, name)
	}
	f.files[name] = in.Content
	w.Write([]byte(`{"ok": true}`))
}

var formHeaders = map[string]string{"Content-Type": "application/x-www-form-urlencoded", "X-Requested-With": "fetch"}

const twoRoutes = "http:\n  routers:\n    web: {rule: \"Host(`{{ env \"H\" }}`)\", service: web-service}\n    other: {rule: Host(`o`), service: other}\n" +
	"  services:\n    web-service: {loadBalancer: {servers: [{url: 'http://w'}]}}\n    other: {loadBalancer: {servers: [{url: 'http://o'}]}}\n"

func saveBody(name string, more ...string) string {
	v := url.Values{"serviceName": {name}, "protocol": {"http"}, "targetIp": {"10.0.0.9"}, "targetPort": {"80"}, "agent_id": {"a1"}}
	for i := 0; i+1 < len(more); i += 2 {
		v.Set(more[i], more[i+1])
	}
	return v.Encode()
}

func TestSingleFileAgentKeepsItsRoutesUnderAnotherName(t *testing.T) {
	edits := map[string]string{
		"new without a file": saveBody("fresh"),
		"new in a new file":  saveBody("fresh", "configFile", "new.yml"),
		"edit":               saveBody("web", "isEdit", "true", "originalId", "web"),
		"edit with old name": saveBody("web", "isEdit", "true", "originalId", "old.yml::web", "configFile", "old.yml"),
		"move":               saveBody("web", "isEdit", "true", "originalId", "only.yml::web", "configFile", "new.yml"),
	}
	for name, body := range edits {
		t.Run(name, func(t *testing.T) {
			f := newFileAgent(t, true, "only.yml", twoRoutes)
			h := agentGate(t, map[string]string{"a1": f.srv.URL})
			w := h.do("POST", "/save", body, formHeaders)
			got := f.files["only.yml"]
			if w.Code != 200 || !strings.Contains(got, "other:") || !strings.Contains(got, "web:") {
				t.Fatalf("answer %d %s, file\n%s", w.Code, w.Body, got)
			}
			if len(f.posts) != 1 || f.posts[0] != "only.yml" || len(f.files) != 1 {
				t.Fatalf("written: %v, files %v", f.posts, f.names)
			}
		})
	}
	t.Run("enable", func(t *testing.T) {
		f := newFileAgent(t, true, "only.yml", twoRoutes)
		h := agentGate(t, map[string]string{"a1": f.srv.URL})
		h.appendSettings(t, "disabled_routes: {'agent_a1::off': {protocol: http, router: {rule: x, service: off}, service: {}}}\n")
		w := h.do("POST", "/api/routes/off/toggle", `{"agent_id": "a1", "enable": true}`, nil)
		if got := f.files["only.yml"]; w.Code != 200 || !strings.Contains(got, "other:") || !strings.Contains(got, "off:") {
			t.Fatalf("answer %d, file\n%s", w.Code, got)
		}
	})
	t.Run("an agent that does not say", func(t *testing.T) {
		f := newFileAgent(t, nil, "only.yml", twoRoutes)
		h := agentGate(t, map[string]string{"a1": f.srv.URL})
		if w := h.do("POST", "/save", edits["new in a new file"], formHeaders); w.Code != 409 || !strings.Contains(w.Body.String(), "only.yml") || len(f.posts) != 0 {
			t.Fatalf("answered %d %s, written %v", w.Code, w.Body, f.posts)
		}
		if w := h.do("POST", "/save", edits["new without a file"], formHeaders); w.Code != 200 || strings.Join(f.posts, " ") != "only.yml" || !strings.Contains(f.files["only.yml"], "other:") {
			t.Fatalf("no file name: %d %s, written %v", w.Code, w.Body, f.posts)
		}
	})
}

func TestAgentFileChangedDuringAnEditIsNotOverwritten(t *testing.T) {
	for name, change := range map[string]func(f *fileAgent){
		"edited":  func(f *fileAgent) { f.files["dynamic.yml"] += "# edited on the server\n" },
		"broken":  func(f *fileAgent) { f.files["dynamic.yml"] = "http: [\n" },
		"removed": func(f *fileAgent) { f.names = nil },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFileAgent(t, false, "dynamic.yml", twoRoutes, "b.yml", "")
			f.onGet = func(n int) {
				if n == 2 {
					change(f)
				}
			}
			h := agentGate(t, map[string]string{"a1": f.srv.URL})
			w := h.do("POST", "/api/routes/web/toggle", `{"agent_id": "a1", "enable": false}`, nil)
			if w.Code != 409 || !strings.Contains(w.Body.String(), "changed on disk") || len(f.posts) != 0 {
				t.Fatalf("answer %d, written %v", w.Code, f.posts)
			}
		})
	}
}

func TestNewAgentFileThatAppearsDuringASaveIsNotOverwritten(t *testing.T) {
	f := newFileAgent(t, false, "a.yml", twoRoutes, "b.yml", "")
	f.onGet = func(n int) {
		if _, ok := f.files["new.yml"]; !ok && n == 4 {
			f.names, f.files["new.yml"] = append(f.names, "new.yml"), "tcp: {}\n"
		}
	}
	h := agentGate(t, map[string]string{"a1": f.srv.URL})
	w := h.do("POST", "/save", saveBody("fresh", "configFile", "new.yml"), formHeaders)
	if f.gets < 4 || w.Code != 409 || len(f.posts) != 0 || f.files["new.yml"] != "tcp: {}\n" {
		t.Fatalf("gets %d, answer %d, written %v", f.gets, w.Code, f.posts)
	}
}

func TestSecondAgentWriteFailingNamesBothFiles(t *testing.T) {
	f := newFileAgent(t, false, "dynamic.yml", twoRoutes, "b.yml", "http:\n  routers: {}\n")
	f.onPost = func(name string) int {
		if name == "dynamic.yml" {
			return 500
		}
		return 0
	}
	h := agentGate(t, map[string]string{"a1": f.srv.URL})
	w := h.do("POST", "/save", saveBody("web", "isEdit", "true", "originalId", "dynamic.yml::web", "configFile", "b.yml"), formHeaders)
	if w.Code != 500 || !strings.Contains(w.Body.String(), "saved in b.yml") || !strings.Contains(w.Body.String(), "removed from dynamic.yml") {
		t.Fatalf("answer %d %s", w.Code, w.Body)
	}
	if strings.Join(f.posts, " ") != "b.yml dynamic.yml" || f.files["dynamic.yml"] != twoRoutes || !strings.Contains(f.files["b.yml"], "web:") {
		t.Fatalf("written %v\n%s", f.posts, f.files["b.yml"])
	}
}

func TestSecondAgentFileChangedBeforeItsWriteIsKept(t *testing.T) {
	f := newFileAgent(t, false, "dynamic.yml", twoRoutes, "b.yml", "http:\n  routers: {}\n")
	f.onPost = func(name string) int {
		if name == "b.yml" {
			f.files["dynamic.yml"] += "# edited on the server\n"
		}
		return 0
	}
	h := agentGate(t, map[string]string{"a1": f.srv.URL})
	w := h.do("POST", "/save", saveBody("web", "isEdit", "true", "originalId", "dynamic.yml::web", "configFile", "b.yml"), formHeaders)
	if w.Code != 500 || strings.Join(f.posts, " ") != "b.yml" || !strings.HasSuffix(f.files["dynamic.yml"], "# edited on the server\n") {
		t.Fatalf("answer %d %s, written %v", w.Code, w.Body, f.posts)
	}
}

func TestAgentWriteOutlivesTheCaller(t *testing.T) {
	f := newFileAgent(t, false, "dynamic.yml", twoRoutes, "b.yml", "http:\n  routers: {}\n")
	h := agentGate(t, map[string]string{"a1": f.srv.URL})
	ctx, cancel := context.WithCancel(context.Background())
	f.onPost = func(name string) int {
		if name == "b.yml" {
			cancel()
			time.Sleep(50 * time.Millisecond)
		}
		return 0
	}
	r := httptest.NewRequest("POST", "http://localhost/save", strings.NewReader(saveBody("web", "isEdit", "true", "originalId", "dynamic.yml::web", "configFile", "b.yml"))).WithContext(ctx)
	r.RemoteAddr = "127.0.0.1:4242"
	r.Header.Set("X-Api-Key", helpKey)
	for k, v := range formHeaders {
		r.Header.Set(k, v)
	}
	h.g.ServeHTTP(httptest.NewRecorder(), r)
	if strings.Join(f.posts, " ") != "b.yml dynamic.yml" || strings.Contains(f.files["dynamic.yml"], "web:") {
		t.Fatalf("a closed connection stopped the save half way: %v\n%s", f.posts, f.files["dynamic.yml"])
	}
}

func TestAgentEditKeepsTemplatesInComments(t *testing.T) {
	src := twoRoutes + "tls:\n  # see {{ env \"NOTE\" }} and __TM_TPL_ text\n  options: {m: {minVersion: '{{ v }}'}}\n"
	f := newFileAgent(t, false, "dynamic.yml", src, "b.yml", "")
	h := agentGate(t, map[string]string{"a1": f.srv.URL})
	w := h.do("POST", "/api/routes/other/toggle", `{"agent_id": "a1", "enable": false}`, nil)
	got := f.files["dynamic.yml"]
	if w.Code != 200 || !strings.HasSuffix(got, src[len(twoRoutes):]) || !strings.Contains(got, "Host(`{{ env \"H\" }}`)") || strings.Contains(got, "other:") {
		t.Fatalf("answer %d\n%s", w.Code, got)
	}
}

func (h *helpGate) appendSettings(t *testing.T, more string) {
	t.Helper()
	b, err := readSettings(h.settings)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.settings, append(b, more...), 0o600); err != nil {
		t.Fatal(err)
	}
}
