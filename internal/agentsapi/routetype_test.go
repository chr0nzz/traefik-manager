package agentsapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

func TestAnAgentThatIgnoresTheTypeIsNotTrusted(t *testing.T) {
	var mu sync.Mutex
	posts, gets, proto := 0, 0, "http"
	r := newRig(t, echoAgent(t, func(w http.ResponseWriter, q *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if q.Method == "POST" {
			posts++
			w.Write([]byte(`{"ok": true}`))
			return
		}
		gets++
		if strings.HasSuffix(q.URL.Path, "/configs") {
			w.Write([]byte(`{"files": [{"name": "dynamic.yml", "content": "tcp: {routers: {web: {service: a}}}"}]}`))
			return
		}
		if proto == "" {
			w.WriteHeader(404)
			w.Write([]byte(`{"ok": false, "code": "route_not_found", "error": "Route not found"}`))
			return
		}
		w.Write([]byte(`{"raw": "x: 1", "proto": "` + proto + `"}`))
	}))
	const path = "/api/agents/proxy/a1/routes/dynamic.yml::web/raw"
	refused := func(method, path, body string) {
		t.Helper()
		if w := r.do(method, path, body); w.Code != 409 || !strings.Contains(w.Body.String(), "route_type_unsupported") || !strings.Contains(w.Body.String(), "the name web") {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body)
		}
	}
	passed := func(method, path, body string, want int) {
		t.Helper()
		if w := r.do(method, path, body); w.Code != want {
			t.Fatalf("%s %s: %d %s", method, body, w.Code, w.Body)
		}
	}
	refused("GET", path+"?protocol=tcp", "")
	refused("POST", path, `{"content": "x: 1", "protocol": "tcp"}`)
	if posts != 0 {
		t.Fatal("the save reached the agent")
	}
	passed("GET", path+"?protocol=http", "", 200)
	passed("POST", path, `{"content": "x: 1", "protocol": "http"}`, 200)
	proto = "tcp"
	passed("GET", path+"?protocol=TCP", "", 200)
	passed("POST", path, `{"content": "x: 1", "protocol": "tcp"}`, 200)
	proto = ""
	passed("POST", path, `{"content": "x: 1", "protocol": "tcp"}`, 404)
	if posts != 2 {
		t.Fatalf("%d saves reached the agent", posts)
	}
	gets = 0
	passed("POST", path, `{"content": "x: 1"}`, 200)
	passed("POST", path, `{"content": "x: 1", "protocol": "other"}`, 200)
	if gets != 2 || posts != 4 {
		t.Fatalf("without a type: %d reads, %d saves", gets, posts)
	}
}

const bothTypes = "http:\n  routers:\n    web: {rule: Host(`a`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://h:1'}]}}\n" +
	"tcp:\n  routers:\n    web: {rule: HostSNI(`*`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{address: 'h:2'}]}}\n"

func TestASaveWithoutTheTypeIsNotGuessed(t *testing.T) {
	const tcpBody = `"content": "tcp: {routers: {db: {service: web}}}"`
	for _, tc := range []struct {
		name, ctype, body, files string
		knows                    bool
		want                     int
		code                     string
	}{
		{"old agent", "application/json", `{` + tcpBody + `}`, bothTypes, false, 409, "route_type_needed"},
		{"old agent, plain text without the type", "text/plain", `{` + tcpBody + `}`, bothTypes, false, 409, "route_type_needed"},
		{"old agent, plain text", "text/plain", `{"protocol": "tcp", ` + tcpBody + `}`, bothTypes, false, 409, "route_type_unsupported"},
		{"old agent, the type it shows", "application/json", `{"protocol": "http", ` + tcpBody + `}`, bothTypes, false, 409, "route_type_unsupported"},
		{"old agent, the only type", "application/json", `{"protocol": "http", ` + tcpBody + `}`, strings.Split(bothTypes, "tcp:")[0], false, 200, ""},
		{"old agent, another spelling", "application/json", `{"Protocol": "tcp", ` + tcpBody + `}`, bothTypes, false, 409, "route_type_unsupported"},
		{"old agent, sent twice", "text/plain", `{"protocol": "http", "protocol": "tcp", ` + tcpBody + `}`, bothTypes, false, 409, "route_type_unsupported"},
		{"old agent, no JSON", "text/plain", "content: x", bothTypes, false, 409, "route_type_needed"},
		{"old agent, content then null", "text/plain", `{` + tcpBody + `, "Content": null}`, bothTypes, false, 409, "route_type_needed"},
		{"old agent, content twice", "text/plain", `{"content": "x: 1", ` + tcpBody + `}`, bothTypes, false, 409, "route_type_needed"},
		{"old agent, the type then null", "text/plain", `{"protocol": "tcp", "Protocol": null, ` + tcpBody + `}`, bothTypes, false, 409, "route_type_needed"},
		{"old agent, one type", "application/json", `{` + tcpBody + `}`, strings.Split(bothTypes, "tcp:")[0], false, 200, ""},
		{"old agent, no such route", "application/json", `{` + tcpBody + `}`, "http: {}", false, 200, ""},
		{"old agent, no content", "application/json", `{}`, bothTypes, false, 200, ""},
		{"old agent, content without sections", "application/json", `{"content": "x"}`, bothTypes, false, 200, ""},
		{"old agent, empty map", "application/json", `{"content": "{}"}`, bothTypes, false, 409, "route_type_needed"},
		{"new agent", "application/json", `{` + tcpBody + `}`, bothTypes, true, 200, ""},
		{"new agent, the first type", "application/json", `{"protocol": "http", ` + tcpBody + `}`, bothTypes, true, 200, ""},
		{"new agent, another spelling", "text/plain", `{"PROTOCOL": "tcp", ` + tcpBody + `}`, bothTypes, true, 200, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			posts := 0
			r := newRig(t, echoAgent(t, func(w http.ResponseWriter, q *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				proto := "http"
				if tc.knows {
					proto = q.URL.Query().Get("protocol")
				}
				switch {
				case q.Method == "POST":
					posts++
					w.Write([]byte(`{"ok": true}`))
				case strings.HasSuffix(q.URL.Path, "/configs"):
					b, _ := json.Marshal(map[string]any{"files": []any{map[string]any{"name": "dynamic.yml", "content": tc.files}}})
					w.Write(b)
				default:
					w.Write([]byte(`{"raw": "x: 1", "proto": "` + proto + `"}`))
				}
			}))
			for _, id := range []string{"web/raw", "dynamic.yml::web/raw", "dynamic.yml::web/%2572aw"} {
				posts = 0
				w := httptest.NewRecorder()
				r.gate.ServeHTTP(w, r.request("POST", "/api/agents/proxy/a1/routes/"+id, tc.body, tc.ctype))
				if w.Code != tc.want || !strings.Contains(w.Body.String(), tc.code) {
					t.Errorf("%s: %d %s", id, w.Code, w.Body)
				}
				if reached := posts == 1; reached != (tc.want == 200) {
					t.Errorf("%s: %d saves reached the agent", id, posts)
				}
			}
		})
	}
}

func TestAnAgentThatCannotListItsFilesGetsNoSaveWithoutTheType(t *testing.T) {
	posts := 0
	r := newRig(t, echoAgent(t, func(w http.ResponseWriter, q *http.Request) {
		if q.Method == "POST" {
			posts++
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(500)
		w.Write([]byte(`{"ok": false}`))
	}))
	if w := r.do("POST", "/api/agents/proxy/a1/routes/web/raw", `{"content": "x: 1"}`); w.Code < 500 || posts != 0 {
		t.Errorf("%d %s, %d saves", w.Code, w.Body, posts)
	}
}

func TestTheSentFileChoosesTheRouteOnTheAgent(t *testing.T) {
	http1 := strings.Split(bothTypes, "tcp:")[0]
	two, one := []string{"a.yml", "b.yml"}, []string{"a.yml"}
	for _, c := range []struct {
		id, file string
		files    []string
		want     string
	}{
		{"web", "b.yml", two, "b.yml::web"},
		{"::web", "b.yml", two, "b.yml::web"},
		{"b.yml::web", "b.yml", two, "b.yml::web"},
		{"a%2Fb", "b.yml", two, "b.yml::a/b"},
		{"web", "a.yml", one, "web"},
		{"a.yml::web", "a.yml", one, "web"},
		{"a.yml::web", "b.yml", two, ""},
		{"web", "../b.yml", two, ""},
		{"web", "b.yml/../../configs?x=", two, ""},
		{"web", "..%2fb.yml", two, ""},
		{"web", "x::b.yml", two, ""},
	} {
		t.Run(c.id+" "+c.file, func(t *testing.T) {
			var asked []string
			r := newRig(t, echoAgent(t, func(w http.ResponseWriter, q *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if q.URL.Path == "/api/configs" {
					files := []any{}
					for _, f := range c.files {
						files = append(files, map[string]any{"name": f, "content": http1})
					}
					b, _ := json.Marshal(map[string]any{"files": files})
					w.Write(b)
					return
				}
				asked = append(asked, q.URL.Path)
				w.Write([]byte(`{"raw": "x: 1", "proto": "http", "ok": true}`))
			}))
			path := "/api/agents/proxy/a1/routes/" + c.id + "/raw"
			body, _ := json.Marshal(map[string]any{"content": http1, "protocol": "http", "configFile": c.file})
			code := 200
			if c.want == "" {
				code = 404
			}
			if w := r.do("GET", path+"?protocol=http&configFile="+url.QueryEscape(c.file), ""); w.Code != code {
				t.Errorf("read: %d %s", w.Code, w.Body)
			}
			if c.id != "a%2Fb" {
				if w := r.do("POST", path, string(body)); w.Code != code {
					t.Errorf("save: %d %s", w.Code, w.Body)
				}
			}
			for _, at := range asked {
				if at != "/api/routes/"+c.want+"/raw" {
					t.Errorf("the agent was asked for %s", at)
				}
			}
			if (len(asked) > 0) != (c.want != "") {
				t.Errorf("asked %v", asked)
			}
		})
	}
}

func TestAConfigWriteNamesTheOnlyFileOfTheAgent(t *testing.T) {
	const list = `{"files": [%s]%s}`
	one, two := `{"name": "a.yml", "content": "http: {}"}`, `{"name": "a.yml", "content": ""}, {"name": "b.yml", "content": ""}`
	for _, c := range []struct {
		name, files, single, body string
		listed, want, posts       int
	}{
		{"another name", one, "", `{"name": "b.yml", "content": "x: 1"}`, 200, 409, 0},
		{"the default name", one, "", `{"name": "dynamic.yml", "content": "x: 1"}`, 200, 409, 0},
		{"no name", one, "", `{"content": "x: 1"}`, 200, 409, 0},
		{"another spelling", one, "", `{"name": "a.yml", "NAME": "b.yml", "content": "x: 1"}`, 200, 409, 0},
		{"an agent that says it", one, `, "single": true`, `{"name": "b.yml", "content": "x: 1"}`, 200, 409, 0},
		{"the real name", one, "", `{"name": "a.yml", "content": "x: 1"}`, 200, 200, 1},
		{"a folder with one file", one, `, "single": false`, `{"name": "b.yml", "content": "x: 1"}`, 200, 200, 1},
		{"several files", two, "", `{"name": "c.yml", "content": "x: 1"}`, 200, 200, 1},
		{"no file yet", "", "", `{"name": "b.yml", "content": "x: 1"}`, 200, 200, 1},
		{"no path yet", "", "", `{"name": "b.yml", "content": "x: 1"}`, 404, 200, 1},
		{"a list that failed", "", "", `{"name": "b.yml", "content": "x: 1"}`, 500, 502, 0},
	} {
		for _, path := range []string{"configs", "configs/", "%63onfigs"} {
			t.Run(c.name+" "+path, func(t *testing.T) {
				posts := 0
				r := newRig(t, echoAgent(t, func(w http.ResponseWriter, q *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if q.Method == "POST" {
						posts++
						w.Write([]byte(`{"ok": true}`))
						return
					}
					w.WriteHeader(c.listed)
					fmt.Fprintf(w, list, c.files, c.single)
				}))
				got := r.do("POST", "/api/agents/proxy/a1/"+path, c.body)
				if got.Code != c.want || posts != c.posts || c.want == 409 && !strings.Contains(got.Body.String(), "single_config_file") {
					t.Errorf("%d, %d writes: %s", got.Code, posts, got.Body)
				}
			})
		}
	}
}
