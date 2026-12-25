package staticapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	installPath   = "/api/plugins/install"
	bouncer       = "plugins:\n  bouncer: {moduleName: github.com/a/bouncer, version: v1}\n"
	bouncerMw     = "http:\n  middlewares:\n    crowd: {plugin: {bouncer: {enabled: true}}}\n"
	guarded       = "http:\n  routers:\n    web: {rule: a, service: s, middlewares: [auth]}\n  middlewares:\n    auth: {basicAuth: {users: ['a:b']}}\n"
	pluginMwsFile = "tree/plugin-middlewares.yml"
)

func installRig(t *testing.T, extra string) *rig {
	t.Helper()
	r := newRig(t, extra)
	delete(r.env, "CONFIG_PATHS")
	r.env["CONFIG_DIR"] = r.dir + "/tree"
	if err := os.Mkdir(r.dir+"/tree", 0o755); err != nil {
		t.Fatal(err)
	}
	r.write("tree/dynamic.yml", guarded)
	return r
}

func (r *rig) install(more map[string]any) (int, string) {
	body := map[string]any{"static_yaml": bouncer, "middleware_yaml": bouncerMw}
	for k, v := range more {
		body[k] = v
	}
	code, out := r.post(installPath, body)
	raw, _ := json.Marshal(out)
	return code, string(raw)
}

func (r *rig) untouched(what string) {
	r.t.Helper()
	if r.read("traefik.yml") != "log: {}\n" || r.read("tree/dynamic.yml") != guarded || r.read(pluginMwsFile) != "" {
		r.t.Errorf("%s changed a file\n%s\n%s\n%s", what, r.read("traefik.yml"), r.read("tree/dynamic.yml"), r.read(pluginMwsFile))
	}
	if strings.Contains(r.read("notifications.yml"), "Plugin installed") {
		r.t.Errorf("%s was announced", what)
	}
}

func TestInstallWritesBothFilesOrNothing(t *testing.T) {
	refused := map[string]struct {
		body map[string]any
		code int
		text string
	}{
		"name of a sign-in":    {map[string]any{"middleware_yaml": strings.Replace(bouncerMw, "crowd", "auth", 1)}, 409, "A middleware named auth already exists"},
		"escaped braces":       {map[string]any{"middleware_yaml": `middlewares: {m: {plugin: {bouncer: {key: "\x7b\x7b env \"SECRET\" }}"}}}}`}, 400, "template placeholders"},
		"braces in a key":      {map[string]any{"middleware_yaml": `middlewares: {m: {plugin: {bouncer: {"\u007b\u007bk": 1}}}}`}, 400, "template placeholders"},
		"broken middleware":    {map[string]any{"middleware_yaml": "http: ["}, 400, "Invalid YAML"},
		"tcp middleware":       {map[string]any{"middleware_yaml": "tcp: {middlewares: {a: {ipAllowList: {}}}}"}, 400, "must hold http middlewares"},
		"file outside":         {map[string]any{"middleware_file": "../traefik.yml"}, 400, "cannot be used"},
		"absolute file":        {map[string]any{"middleware_file": "/etc/passwd"}, 400, "cannot be used"},
		"list as static":       {map[string]any{"static_yaml": []string{"a"}}, 400, "Invalid request body"},
		"unknown agent":        {map[string]any{"server": "nope"}, 404, "Agent not found"},
		"unknown agent by id":  {map[string]any{"agent_id": "nope"}, 404, "Agent not found"},
		"plugin without a map": {map[string]any{"static_yaml": "plugins: {a: text}"}, 400, "plugins block"},
	}
	for name, tc := range refused {
		r := installRig(t, "")
		if code, body := r.install(tc.body); code != tc.code || !strings.Contains(body, tc.text) {
			t.Errorf("%s: %d %s", name, code, body)
		}
		r.untouched(name)
	}
	r := installRig(t, push)
	if code, body := r.install(nil); code != 200 || !strings.Contains(body, `"middleware_file":"plugin-middlewares.yml"`) {
		t.Fatalf("%d %s", code, body)
	}
	if !strings.Contains(r.read("traefik.yml"), "github.com/a/bouncer") || !strings.Contains(r.read(pluginMwsFile), "crowd:") || r.read("tree/dynamic.yml") != guarded {
		t.Errorf("%s\n%s", r.read("traefik.yml"), r.read(pluginMwsFile))
	}
	r.api.Backups.WaitForPushes(t.Context())
	if len(r.git.pushes) != 1 {
		t.Errorf("pushes %v", r.git.pushes)
	}
	if code, body := r.install(map[string]any{"static_yaml": strings.Replace(bouncer, "v1", "v2", 1)}); code != 200 || !strings.Contains(r.read("traefik.yml"), "version: v2") {
		t.Errorf("the same middleware again with a newer plugin: %d %s", code, body)
	}
}

func TestInstallTakesThePluginBackWhenTheMiddlewareFails(t *testing.T) {
	r := installRig(t, "")
	r.onLog = func(line string) {
		if strings.Contains(line, "Backup created") && strings.Contains(line, "traefik.yml") {
			os.Mkdir(filepath.Join(r.dir, pluginMwsFile), 0o755)
		}
	}
	code, body := r.install(nil)
	if code != 500 || !strings.Contains(body, "so the plugin was not installed") || r.read("traefik.yml") != "log: {}\n" {
		t.Errorf("%d %s\n%s", code, body, r.read("traefik.yml"))
	}
}

func TestInstallNeedsAConfigFolderForTheMiddleware(t *testing.T) {
	r := newRig(t, "")
	if code, body := r.install(nil); code != 400 || !strings.Contains(body, "No config directory is configured") || r.read("traefik.yml") != "log: {}\n" {
		t.Errorf("%d %s\n%s", code, body, r.read("traefik.yml"))
	}
	if code, body := r.install(map[string]any{"middleware_yaml": ""}); code != 200 || !strings.Contains(r.read("traefik.yml"), "bouncer") {
		t.Errorf("only the plugin: %d %s", code, body)
	}
}

func TestInstallRefusesOwnFilesAndLinks(t *testing.T) {
	r := installRig(t, "")
	before := r.read("manager.yml")
	os.Remove(r.dir + "/traefik.yml")
	os.Symlink(r.dir+"/manager.yml", r.dir+"/traefik.yml")
	if code, body := r.install(nil); code != 403 && code != 404 || r.read("manager.yml") != before {
		t.Errorf("%d %s", code, body)
	}
}

func TestInstallOnAnAgent(t *testing.T) {
	for name, tc := range map[string]struct {
		mwStatus, staticStatus int
		change                 bool
		code                   int
		text                   string
		posts                  string
	}{
		"works":            {200, 200, false, 200, "plugin-middlewares.yml", "/api/static /api/configs"},
		"middleware fails": {500, 200, false, 500, "so the plugin was not installed", "/api/static /api/configs /api/static"},
		"static refused":   {200, 403, false, 502, "rejected", "/api/static"},
		"static changed":   {200, 200, true, 409, "nothing was saved", ""},
	} {
		t.Run(name, func(t *testing.T) {
			static, reads, posts, keys := "log: {}\n", 0, []string{}, map[string]bool{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
				keys[q.Header.Get("X-Api-Key")] = true
				w.Header().Set("Content-Type", "application/json")
				switch {
				case q.Method == "GET" && q.URL.Path == "/api/static":
					if reads++; reads == 2 && tc.change {
						static += "# edited\n"
					}
					json.NewEncoder(w).Encode(map[string]any{"content": static})
				case q.Method == "GET":
					fmt.Fprintf(w, `{"files": [{"name": "dynamic.yml", "content": %q}], "single": false}`, guarded)
				case q.URL.Path == "/api/static":
					posts = append(posts, q.URL.Path)
					var in struct{ Content string }
					json.NewDecoder(q.Body).Decode(&in)
					if tc.staticStatus == 200 {
						static = in.Content
					}
					w.WriteHeader(tc.staticStatus)
				default:
					posts = append(posts, q.URL.Path)
					w.WriteHeader(tc.mwStatus)
				}
			}))
			t.Cleanup(srv.Close)
			r := installRig(t, "")
			r.write("agents.yml", "agents:\n- {id: a1, name: a1, url: '"+srv.URL+"', api_key: k-1}\n")
			for _, name := range []string{"..", "a..b.yml"} {
				if code, body := r.install(map[string]any{"server": "a1", "middleware_file": name}); code != 400 || !strings.Contains(body, "cannot be used") {
					t.Errorf("file %s on an agent: %d %s", name, code, body)
				}
			}
			reads, static = 0, "log: {}\n"
			code, body := r.install(map[string]any{"server": "a1"})
			if code != tc.code || !strings.Contains(body, tc.text) || strings.Join(posts, " ") != tc.posts {
				t.Errorf("%d %s, posts %v", code, body, posts)
			}
			if installed := strings.Contains(static, "bouncer"); installed != (tc.code == 200) {
				t.Errorf("static of the agent\n%s", static)
			}
			if len(keys) != 1 || !keys["k-1"] || strings.Contains(r.logs.String(), "k-1") {
				t.Errorf("keys %v", keys)
			}
			if r.read("traefik.yml") != "log: {}\n" || r.read("tree/dynamic.yml") != guarded || r.read(pluginMwsFile) != "" {
				t.Error("an install on an agent changed the Host")
			}
		})
	}
}

func TestInstallChecksNameAndAgentBeforeV1(t *testing.T) {
	taken := strings.Replace(bouncerMw, "crowd", "auth", 1)
	tab := "plugins:\n  bouncer:\t{moduleName: github.com/a/bouncer, version: v1}\n"
	odd := map[string]struct{ static, mwFile, dynamic string }{
		"tab in the static snippet": {tab, "", guarded},
		"static file of v1":         {bouncer, "x: &a 1\ny: *a\n", guarded},
		"dynamic file of v1":        {bouncer, "", "x: &a {basicAuth: {users: ['a:b']}}\nhttp: {middlewares: {auth: *a}}\n"},
	}
	for name, tc := range odd {
		r := installRig(t, "")
		r.write("tree/dynamic.yml", tc.dynamic)
		if tc.mwFile != "" {
			r.write("traefik.yml", tc.mwFile)
		}
		static := r.read("traefik.yml")
		for what, no := range map[string]struct {
			body map[string]any
			code int
			text string
		}{
			"taken name":       {map[string]any{"middleware_yaml": taken}, 409, "A middleware named auth already exists"},
			"unknown agent":    {map[string]any{"server": "nope"}, 404, "Agent not found"},
			"unknown agent_id": {map[string]any{"agent_id": "nope"}, 404, "Agent not found"},
			"refused file":     {map[string]any{"middleware_file": "../traefik.yml"}, 400, "cannot be used"},
			"template":         {map[string]any{"middleware_yaml": "middlewares: {m: {plugin: {bouncer: {k: '{{ x }}'}}}}"}, 400, "template placeholders"},
		} {
			no.body["static_yaml"] = tc.static
			if code, body := r.install(no.body); code != no.code || !strings.Contains(body, no.text) {
				t.Errorf("%s, %s: %d %s", name, what, code, body)
			}
		}
		if r.read("traefik.yml") != static || r.read("tree/dynamic.yml") != tc.dynamic || r.read(pluginMwsFile) != "" {
			t.Errorf("%s: a file changed", name)
		}
	}
}
