package agentsapi

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/routes"
)

type wayAgent struct {
	files   map[string]string
	wrote   int
	lists   int
	late    func(f map[string]string)
	refuse  bool
	hidden  func(lists int) bool
	between func(f map[string]string)
}

func (g *wayAgent) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	var in struct{ Name, Content string }
	json.NewDecoder(r.Body).Decode(&in)
	switch {
	case r.Method == "POST" && r.URL.Path == "/api/configs":
		g.wrote++
		if g.refuse {
			w.WriteHeader(500)
			return
		}
		g.files[in.Name] = in.Content
		w.Write([]byte(`{"ok": true}`))
	case r.Method == "POST":
		g.files["b.yml"], g.lists = in.Content, 0
		if g.between != nil {
			g.between(g.files)
		}
		w.Write([]byte(`{"ok": true}`))
	case r.URL.Path == "/api/configs":
		if g.lists++; g.lists == 2 && g.late != nil {
			g.late(g.files)
		}
		if g.hidden != nil && g.hidden(g.lists) {
			w.WriteHeader(500)
			return
		}
		list := []any{}
		for _, n := range slices.Sorted(maps.Keys(g.files)) {
			list = append(list, map[string]any{"name": n, "content": g.files[n]})
		}
		json.NewEncoder(w).Encode(map[string]any{"files": list, "single": false})
	default:
		w.Write([]byte(`{}`))
	}
}

func TestWritesThroughTheProxyKeepTheWayOpen(t *testing.T) {
	const kept = "http:\n  routers:\n    tm: {rule: \"Host(`tm.test`)\", entryPoints: [websecure], service: s, tls: {options: tm-compatible}}\ntls: {options: {tm-compatible: {minVersion: VersionTLS12}, mtls: {}}}\n"
	route := func(tls string) string {
		return "http:\n  routers:\n    new: {rule: \"Host(`tm.test`)\", entryPoints: [websecure], service: s, tls: " + tls + "}\n"
	}
	const someone, old = "http: {} # someone else\n", "http: {routers: {new: {rule: \"Host(`n.test`)\", service: s}}}\n"
	for name, tc := range map[string]struct {
		path, file, content, after string
		off, refuse, silent        bool
		hidden                     func(lists int) bool
		between, late              func(f map[string]string)
		code, writes               int
		told                       string
	}{
		"a file with a new route":           {path: "configs", content: route("{}"), after: "options: tm-compatible", code: 200, writes: 1, told: "got the TLS profile"},
		"a new file with a new route":       {path: "configs", file: "new.yml", content: route("{}"), after: "options: tm-compatible", code: 200, writes: 1, told: "got the TLS profile"},
		"a new file that closes the way":    {path: "configs", file: "new.yml", content: route("{options: mtls}"), after: "", code: 409, told: "way_closed"},
		"another profile":                   {path: "configs", content: route("{options: mtls}"), after: old, code: 409, told: "way_closed"},
		"the raw editor":                    {path: "routes/new/raw", content: route("{}"), after: "options: tm-compatible", code: 200, writes: 1, told: "got the TLS profile"},
		"the raw editor, another profile":   {path: "routes/new/raw", content: route("{options: mtls}"), after: old, code: 409, writes: 1, told: "way_closed"},
		"the raw editor, edited since":      {path: "routes/new/raw", content: route("{options: mtls}"), after: "# later", late: func(f map[string]string) { f["b.yml"] += "# later\n" }, code: 200, told: "could not put it right"},
		"the correction fails":              {path: "routes/new/raw", content: route("{}"), after: "tls: {}", refuse: true, code: 200, writes: 1, told: "could not put it right"},
		"the way back fails":                {path: "routes/new/raw", content: route("{options: mtls}"), after: "options: mtls", refuse: true, code: 200, writes: 1, told: "could not put it right"},
		"the raw editor names the file":     {path: "routes/b.yml::new/raw", content: route("{}"), after: "options: tm-compatible", code: 200, writes: 1, told: "got the TLS profile"},
		"the file and another profile":      {path: "routes/b.yml::new/raw", content: route("{options: mtls}"), after: old, code: 409, writes: 1, told: "way_closed"},
		"Traefik is silent, a file":         {path: "configs", content: "http: {services: {}}\n", after: "services", silent: true, code: 200, writes: 1, told: "did not say which routes"},
		"Traefik is silent, a route":        {path: "routes/new/raw", content: old, after: old, silent: true, code: 200, told: "did not say which routes"},
		"the files are hidden before":       {path: "configs", content: route("{}"), after: "tls: {}", hidden: func(n int) bool { return n == 11 }, code: 200, writes: 1, told: "files of this agent could not be read"},
		"the files are hidden afterwards":   {path: "routes/new/raw", content: route("{}"), after: "tls: {}", hidden: func(n int) bool { return n == 1 }, code: 200, told: "files of this agent could not be read"},
		"a backup is only warned":           {path: "restore/x.bak", content: route("{options: mtls}"), after: "options: mtls", code: 200, told: "warnings"},
		"a backup with a name it refuses":   {path: "restore/x.bak", content: route("{}") + "tls: {options: {n: {curvePreferences: [MLKEM1024]}}}\n", after: "MLKEM1024", off: true, code: 200, told: "does not accept MLKEM1024"},
		"no way is kept":                    {path: "configs", content: route("{options: mtls}"), after: "options: mtls", off: true, code: 200, writes: 1},
		"something else is changed":         {path: "configs", content: "http: {services: {}}\n", after: "services", code: 200, writes: 1},
		"someone else edits another file":   {path: "routes/new/raw", content: route("{options: mtls}"), after: old, between: func(f map[string]string) { f["c.yml"] = someone + "x: 1\n" }, code: 409, writes: 1, told: "way_closed"},
		"someone else adds a file meantime": {path: "routes/new/raw", content: route("{options: mtls}"), after: old, between: func(f map[string]string) { f["d.yml"] = someone }, code: 409, writes: 1, told: "way_closed"},
	} {
		g := &wayAgent{files: map[string]string{"a.yml": kept, "b.yml": old, "c.yml": someone}, refuse: tc.refuse, between: tc.between, late: tc.late, hidden: tc.hidden, lists: 9}
		agent := httptest.NewServer(http.HandlerFunc(g.serve))
		r := newRig(t, agent.URL)
		r.api.Way = func(_ *gate.Call, id string) (live routes.WayLive, hosts []string) {
			live.Version = func() string { return "3.8.0" }
			if tc.off || id != "a1" {
				return live, nil
			}
			live.Unread = tc.silent
			return live, []string{"tm.test"}
		}
		file := "b.yml"
		if tc.file != "" {
			file = tc.file
		}
		if tc.file != "" {
			tc.content = strings.Replace(tc.content, "new:", "fresh:", 1)
		}
		body, _ := json.Marshal(map[string]any{"name": file, "content": tc.content})
		w := r.do("POST", "/api/agents/proxy/a1/"+tc.path, string(body))
		agent.Close()
		if w.Code != tc.code || !strings.Contains(g.files[file], tc.after) || tc.after == "" && g.files[file] != "" || g.files["a.yml"] != kept || !strings.HasPrefix(g.files["c.yml"], someone) || g.wrote != tc.writes ||
			tc.told != "" && !strings.Contains(w.Body.String(), tc.told) || tc.told == "" && strings.Contains(w.Body.String(), "warnings") || tc.refuse && strings.Contains(w.Body.String(), "got the TLS profile") {
			t.Errorf("%s: %d %s, %d writes\n%s", name, w.Code, w.Body, g.wrote, g.files)
		}
		if name == "someone else edits another file" && !strings.Contains(g.files["c.yml"], "x: 1") {
			t.Errorf("the edit of someone else is gone: %s", g.files["c.yml"])
		}
	}
}

func TestARenameThroughTheProxyIsNoted(t *testing.T) {
	const tm = "http:\n  routers:\n    %s: {rule: \"Host(`tm.test`)\", entryPoints: [websecure], service: s, tls: {options: tm-compatible}}\ntls: {options: {tm-compatible: {minVersion: VersionTLS12}}}\n"
	file := func(name string) string { return strings.Replace(tm, "%s", name, 1) }
	for name, tc := range map[string]struct {
		path, content string
		broken        bool
		want          string
	}{
		"the raw editor":       {"routes/b.yml::tm/raw", file("tmx"), false, "tmx"},
		"a whole file":         {"configs", file("tmx"), false, "tmx"},
		"nothing renamed":      {"configs", file("tm") + "# x\n", false, ""},
		"the agent refuses":    {"configs", file("tmx"), true, ""},
		"the raw editor fails": {"routes/b.yml::tm/raw", file("tmx"), true, ""},
	} {
		g := &wayAgent{files: map[string]string{"b.yml": file("tm")}, lists: 9}
		agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if tc.broken && r.Method == "POST" {
				w.WriteHeader(500)
				w.Write([]byte(`{"error": "disk full"}`))
				return
			}
			g.serve(w, r)
		}))
		r, noted := newRig(t, agent.URL), ""
		r.api.Way = func(*gate.Call, string) (routes.WayLive, []string) {
			return routes.WayLive{Kept: []string{"tm"}}, []string{"tm.test"}
		}
		r.api.NoteKept = func(_ *gate.Call, id string, now *routes.Followed) {
			if now != nil {
				noted = strings.Join(now.Keep, " ")
			}
		}
		body, _ := json.Marshal(map[string]any{"name": "b.yml", "content": tc.content})
		w := r.do("POST", "/api/agents/proxy/a1/"+tc.path, string(body))
		agent.Close()
		if noted != tc.want || (w.Code == 200) == tc.broken {
			t.Errorf("%s: %d %s, noted %q", name, w.Code, w.Body, noted)
		}
	}
}

func TestANewNameOfASiteIsNotedOnAnAgentWithoutTM(t *testing.T) {
	const site = "http:\n  routers:\n    %s: {rule: \"Host(`bank.test`)\", service: s, tls: {}}\n"
	g := &wayAgent{files: map[string]string{"b.yml": fmt.Sprintf(site, "bank")}}
	agent := httptest.NewServer(http.HandlerFunc(g.serve))
	defer agent.Close()
	r := newRig(t, agent.URL)
	r.api.Way = func(*gate.Call, string) (routes.WayLive, []string) { return routes.WayLive{Own: []string{"bank"}}, nil }
	var got *routes.Followed
	r.api.NoteKept = func(_ *gate.Call, _ string, now *routes.Followed) { got = now }
	body, _ := json.Marshal(map[string]any{"name": "b.yml", "content": fmt.Sprintf(site, "vault")})
	if w := r.do("POST", "/api/agents/proxy/a1/configs", string(body)); w.Code != 200 || got == nil || strings.Join(got.Own["bank"], " ") != "vault" {
		t.Errorf("%d %s %+v", w.Code, w.Body, got)
	}
}
