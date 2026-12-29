package routesapi

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const freeText = `{"content":"http:\n  routers:\n    web:\n      rule: Host(` + "`raw.example.com`" + `)\n      service: web-http\n  services:\n    web-http:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.1:80\n"%s}`

type world struct {
	name   string
	id     string
	target string
	hosts  []string
	files  map[string]string
	saved  []string
	setup  func(p *samePlace)
}

func locked(p *samePlace) {
	if p.agent != nil {
		p.agent.unreadable = []any{map[string]any{"name": "locked.yml", "code": "file_unreadable", "error": "no", "params": map[string]any{"file": "locked.yml", "detail": "no"}}}
		return
	}
	p.paths("dynamic.yml", "other.yml", "locked.yml")
	p.write("locked.yml", "http: [")
}

func (p *samePlace) paths(names ...string) {
	all := make([]string, len(names))
	for i, n := range names {
		all[i] = filepath.Join(p.dir, n)
		os.MkdirAll(filepath.Dir(all[i]), 0o755)
	}
	p.env["CONFIG_PATHS"] = strings.Join(all, ",")
}

func folderOfOne(p *samePlace) {
	if p.agent != nil {
		p.agent.names = []string{"dynamic.yml"}
		return
	}
	os.Mkdir(filepath.Join(p.dir, "conf"), 0o755)
	delete(p.env, "CONFIG_PATHS")
	p.env["CONFIG_DIR"] = filepath.Join(p.dir, "conf")
}

func onlyOne(single any) func(p *samePlace) {
	return func(p *samePlace) {
		if p.agent != nil {
			p.agent.names, p.agent.single = []string{"main.yml"}, single
			return
		}
		p.paths("main.yml")
	}
}

func twoFolders(p *samePlace) { p.paths("a/dynamic.yml", "b/dynamic.yml", "other.yml") }

var both = []string{"host", "agent"}

func (w world) stored(key string, proto string) world {
	w.saved = append(w.saved, key+" "+proto)
	return w
}

func (p *samePlace) everything() map[string]string {
	out := map[string]string{}
	filepath.WalkDir(p.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.Contains(path, ".locks") || strings.HasSuffix(path, ".lock") || d.Name() == ".rate_limits.json" {
			return nil
		}
		b, _ := os.ReadFile(path)
		text := string(b)
		if d.Name() == "manager.yml" {
			var all any
			yaml.Unmarshal(b, &all)
			text = fmt.Sprint(all)
		}
		out[strings.TrimPrefix(path, p.dir)] = text
		return nil
	})
	if p.agent != nil {
		for n, text := range p.agent.files {
			out["agent/"+n] = text
		}
		out["posts"] = fmt.Sprint(len(p.agent.posts))
	}
	return out
}

func (w world) build(t *testing.T, p *samePlace) {
	if p.agent != nil {
		p.agent.files = map[string]string{}
	}
	if w.setup != nil {
		w.setup(p)
	}
	for name, text := range w.files {
		if p.agent == nil && p.env["CONFIG_DIR"] != "" {
			name = "conf/" + name
		}
		p.write(name, text)
	}
	rows := make([]string, len(w.saved))
	for i, s := range w.saved {
		key, proto, _ := strings.Cut(s, " ")
		file, _, own := strings.Cut(key, "::")
		if !own {
			file = "dynamic.yml"
		}
		rows[i] = strings.Replace(storedAs(p.prefix+key, proto), "configFile: dynamic.yml", "configFile: "+file, 1)
	}
	p.appendSettings(t, "disabled_routes: {"+strings.Join(rows, ", ")+"}\nmanaged_middlewares: {'"+p.prefix+"tp::web-transport': {kind: route-transport, route: web}, '"+p.prefix+"web-headers': {kind: route-headers, route: web}}\n")
}

type act struct {
	name string
	run  func(p *samePlace, w world, typed bool) *httptest.ResponseRecorder
}

func typedAs(typed bool, field string, more ...string) []string {
	if typed {
		return append(more, field, "http")
	}
	return more
}

func edits(proto string, more ...string) func(p *samePlace, w world, typed bool) *httptest.ResponseRecorder {
	return func(p *samePlace, w world, typed bool) *httptest.ResponseRecorder {
		return p.save(w.id, proto, typedAs(typed, "originalProtocol", append([]string{"configFile", w.target}, more...)...)...)
	}
}

func rawCall(p *samePlace, method string, w world, typed bool) *httptest.ResponseRecorder {
	path, body, more := "/api/routes/"+w.id+"/raw", "", ""
	if method == "GET" && typed {
		path += "?protocol=http"
	}
	if typed {
		more = `,"protocol":"http"`
	}
	if method == "POST" {
		body = fmt.Sprintf(freeText, more)
	}
	return p.do(method, path, body, nil)
}

var acts = []act{
	{"edit", edits("http")},
	{"rename", edits("http", "serviceName", "fresh")},
	{"move", func(p *samePlace, w world, typed bool) *httptest.ResponseRecorder {
		w.target = "other.yml"
		return edits("http")(p, w, typed)
	}},
	{"type", edits("tcp")},
	{"delete", func(p *samePlace, w world, typed bool) *httptest.ResponseRecorder {
		file, _, _ := strings.Cut(w.id, "::")
		return p.drop(w.id, typedAs(typed, "protocol", "configFile", file)...)
	}},
	{"delete elsewhere", func(p *samePlace, w world, typed bool) *httptest.ResponseRecorder {
		return p.drop(w.id, typedAs(typed, "protocol", "configFile", "dynamic.yml")...)
	}},
	{"delete by id", func(p *samePlace, w world, typed bool) *httptest.ResponseRecorder {
		return p.drop(w.id, typedAs(typed, "protocol")...)
	}},
	{"off", func(p *samePlace, w world, typed bool) *httptest.ResponseRecorder {
		return p.toggle(w.id, false, map[bool]string{true: "http"}[typed])
	}},
	{"on", func(p *samePlace, w world, typed bool) *httptest.ResponseRecorder {
		return p.toggle(w.id, true, map[bool]string{true: "http"}[typed])
	}},
	{"raw read", func(p *samePlace, w world, typed bool) *httptest.ResponseRecorder { return rawCall(p, "GET", w, typed) }},
	{"raw save", func(p *samePlace, w world, typed bool) *httptest.ResponseRecorder {
		return rawCall(p, "POST", w, typed)
	}},
}

var liveWorlds = []world{
	{name: "file there", id: "dynamic.yml::web", target: "dynamic.yml", hosts: both, files: map[string]string{"dynamic.yml": sameNames(true, "http"), "other.yml": ""}},
	{name: "file gone", id: "gone.yml::web", target: "dynamic.yml", hosts: both, files: map[string]string{"dynamic.yml": sameNames(true, "http"), "other.yml": ""}},
	{name: "file gone folder of one", id: "gone.yml::web", target: "dynamic.yml", hosts: both, setup: folderOfOne, files: map[string]string{"dynamic.yml": sameNames(true, "http")}},
	{name: "file listed but not there", id: "gone.yml::web", target: "dynamic.yml", hosts: both[:1], setup: func(p *samePlace) { p.paths("dynamic.yml", "other.yml", "gone.yml") },
		files: map[string]string{"dynamic.yml": sameNames(true, "http"), "other.yml": ""}},
	{name: "file unreadable", id: "locked.yml::web", target: "dynamic.yml", hosts: both, setup: locked, files: map[string]string{"dynamic.yml": sameNames(true, "http"), "other.yml": ""}},
	{name: "one file renamed", id: "dynamic.yml::web", target: "main.yml", hosts: both, setup: onlyOne(true), files: map[string]string{"main.yml": sameNames(true, "http")}},
	{name: "one file agent does not say", id: "dynamic.yml::web", target: "main.yml", hosts: both[1:], setup: onlyOne(nil), files: map[string]string{"main.yml": sameNames(true, "http")}},
	{name: "two folders one route", id: "dynamic.yml::web", target: "dynamic.yml", hosts: both[:1], setup: twoFolders, files: map[string]string{"a/dynamic.yml": "", "b/dynamic.yml": sameNames(true, "http"), "other.yml": ""}},
	{name: "two folders two routes", id: "dynamic.yml::web", target: "dynamic.yml", hosts: both[:1], setup: twoFolders, files: map[string]string{"a/dynamic.yml": sameNames(true, "http"), "b/dynamic.yml": sameNames(true, "http"), "other.yml": ""}},
	{name: "bare name one", id: "web", hosts: both, files: map[string]string{"dynamic.yml": "", "other.yml": sameNames(true, "http")}},
	{name: "bare name to move", id: "web", hosts: both, files: map[string]string{"dynamic.yml": sameNames(true, "http"), "other.yml": ""}},
	{name: "bare name of no route", id: "web", hosts: both, files: map[string]string{"dynamic.yml": "", "other.yml": ""}},
	{name: "bare name several", id: "web", hosts: both, files: map[string]string{"dynamic.yml": sameNames(true, "http"), "other.yml": sameNames(true, "http")}},
	{name: "bare name live and stored", id: "web", hosts: both, files: map[string]string{"dynamic.yml": sameNames(true, "http"), "other.yml": ""}, saved: []string{"other.yml::web http"}},
}

var storedWorlds = []world{
	{name: "file there", id: "dynamic.yml::web", target: "dynamic.yml", hosts: both, files: map[string]string{"dynamic.yml": "", "other.yml": ""}, saved: []string{"dynamic.yml::web http"}},
	{name: "file gone", id: "gone.yml::web", target: "gone.yml", hosts: both, files: map[string]string{"dynamic.yml": sameNames(true, "udp"), "other.yml": ""}, saved: []string{"gone.yml::web http"}},
	{name: "file gone folder of one", id: "gone.yml::web", target: "gone.yml", hosts: both, setup: folderOfOne, files: map[string]string{"dynamic.yml": sameNames(true, "udp")}, saved: []string{"gone.yml::web http"}},
	{name: "file listed but not there", id: "gone.yml::web", target: "gone.yml", hosts: both[:1], setup: func(p *samePlace) { p.paths("dynamic.yml", "other.yml", "gone.yml") },
		files: map[string]string{"dynamic.yml": sameNames(true, "udp"), "other.yml": ""}, saved: []string{"gone.yml::web http"}},
	{name: "file unreadable", id: "locked.yml::web", target: "locked.yml", hosts: both, setup: locked, files: map[string]string{"dynamic.yml": "", "other.yml": ""}, saved: []string{"locked.yml::web http"}},
	{name: "one file renamed", id: "dynamic.yml::web", target: "main.yml", hosts: both, setup: onlyOne(true), files: map[string]string{"main.yml": ""}, saved: []string{"dynamic.yml::web http"}},
	{name: "two folders", id: "dynamic.yml::web", target: "dynamic.yml", hosts: both[:1], setup: twoFolders, files: map[string]string{"a/dynamic.yml": "", "b/dynamic.yml": "", "other.yml": ""}, saved: []string{"dynamic.yml::web http"}},
	{name: "bare name one", id: "web", hosts: both, files: map[string]string{"dynamic.yml": "", "other.yml": ""}, saved: []string{"other.yml::web http"}},
	{name: "bare name several", id: "web", hosts: both, files: map[string]string{"dynamic.yml": "", "other.yml": ""}, saved: []string{"dynamic.yml::web http", "other.yml::web http"}},
	{name: "other server only", id: "web", hosts: both, files: map[string]string{"dynamic.yml": "", "other.yml": ""}},
}

func runTable(t *testing.T, worlds []world, want map[string]map[string]string) {
	log := map[string][]string{}
	for _, w := range worlds {
		for _, a := range acts {
			row, listed := want[w.name][a.name]
			if !listed {
				t.Errorf("%s, %s: no row", w.name, a.name)
				continue
			}
			if row == "-" {
				continue
			}
			codes := strings.Fields(row)
			for i, typed := range []bool{true, false} {
				for h, side := range w.hosts {
					if side == "agent" && strings.HasPrefix(a.name, "raw") {
						continue
					}
					code := codes[min(i+2*h, len(codes)-1)]
					if len(codes) == 2 {
						code = codes[i]
					}
					t.Run(fmt.Sprintf("%s %s %s typed %v", w.name, a.name, side, typed), func(t *testing.T) {
						onOne(t, side, func(p *samePlace) {
							w.build(t, p)
							was := p.everything()
							got := a.run(p, w, typed)
							now := p.everything()
							log[w.name] = append(log[w.name], fmt.Sprintf("%s/%s/%v %d", a.name, side, typed, got.Code))
							if fmt.Sprint(got.Code) != strings.TrimSuffix(code, "=") {
								t.Fatalf("answer %d, not %s: %s", got.Code, code, got.Body)
							}
							same := maps.Equal(was, now)
							if (got.Code != 200 || strings.HasSuffix(code, "=") || a.name == "raw read") && !same {
								t.Errorf("something changed\n%v\nbefore\n%v", now, was)
							}
							if got.Code == 200 && !strings.HasSuffix(code, "=") && a.name != "raw read" && same {
								t.Errorf("nothing changed: %s", got.Body)
							}
							if got.Code != 200 {
								var said struct{ Message, Error string }
								if json.Unmarshal(got.Body.Bytes(), &said); said.Message == "" && said.Error == "" {
									t.Errorf("no reason: %s", got.Body)
								}
							}
							if got.Code == 200 {
								w.onlyOneChanged(t, p, was, now, a.name)
							}
						})
					})
				}
			}
		}
	}
}

func (w world) onlyOneChanged(t *testing.T, p *samePlace, was, now map[string]string, action string) {
	t.Helper()
	for name, text := range was {
		if !strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, "manager.yml") || strings.Contains(name, "notifications") {
			continue
		}
		if action != "move" && now[name] != text && text != "" && !strings.Contains(text, "web:") {
			t.Errorf("%s changed", name)
		}
		if strings.Contains(text, "udp:") && !strings.Contains(now[name], "service: web-udp") {
			t.Errorf("the route of another type is gone from %s\n%s", name, now[name])
		}
	}
}

func onOne(t *testing.T, side string, run func(p *samePlace)) {
	f := newFileAgent(t, false, "dynamic.yml", "", "other.yml", "")
	p := &samePlace{helpGate: agentGate(t, map[string]string{"a1": f.srv.URL}), t: t}
	if side == "agent" {
		p.agent, p.prefix = f, "agent_a1::"
	}
	p.env["CONFIG_PATHS"] = p.cfg + "," + filepath.Join(p.dir, "other.yml")
	p.write("dynamic.yml", "")
	p.write("other.yml", "")
	run(p)
}

func each(code string, but map[string]string) map[string]string {
	out := map[string]string{}
	for _, a := range acts {
		out[a.name] = code
	}
	out["delete elsewhere"] = "-"
	maps.Copy(out, but)
	return out
}

func TestEveryActionPicksOneLiveRoute(t *testing.T) {
	gone := each("404", map[string]string{"raw save": "409", "delete elsewhere": "404"})
	bare := func(code string, but map[string]string) map[string]string {
		out := each(code, map[string]string{"delete": "-", "on": "200="})
		maps.Copy(out, but)
		return out
	}
	runTable(t, liveWorlds, map[string]map[string]string{
		"file there":                  each("200", map[string]string{"on": "200="}),
		"file gone":                   gone,
		"file gone folder of one":     gone,
		"file listed but not there":   each("404", map[string]string{"raw save": "404 409", "delete elsewhere": "404"}),
		"file unreadable":             each("409", map[string]string{"delete elsewhere": "404"}),
		"one file renamed":            each("200", map[string]string{"move": "-", "on": "200="}),
		"one file agent does not say": each("404", map[string]string{"move": "-"}),
		"two folders one route":       each("200", map[string]string{"on": "200="}),
		"two folders two routes":      each("409", map[string]string{"on": "200="}),
		"bare name one":               bare("200", nil),
		"bare name to move":           bare("200", nil),
		"bare name of no route":       bare("404", map[string]string{"off": "404 200=", "on": "404 200="}),
		"bare name several":           bare("409", nil),
		"bare name live and stored":   bare("409", map[string]string{"off": "200", "on": "409", "raw read": "200", "raw save": "200"}),
	})
}

func TestEveryActionPicksOneStoredRoute(t *testing.T) {
	with := func(code string, more map[string]string) map[string]string {
		out := each(code, map[string]string{"raw read": "404", "raw save": "404 409", "off": "200="})
		maps.Copy(out, more)
		return out
	}
	bare := map[string]string{"delete": "-", "off": "404 200=", "raw save": "404"}
	runTable(t, storedWorlds, map[string]map[string]string{
		"file there": with("200", nil),
		"file gone": with("200", map[string]string{"raw save": "409", "delete elsewhere": "404",
			"edit": "409 409 200 200", "rename": "409 409 200 200", "type": "409 409 200 200"}),
		"file gone folder of one":   with("200", map[string]string{"raw save": "409", "move": "-"}),
		"file listed but not there": with("200", map[string]string{"raw save": "404 409", "delete elsewhere": "404"}),
		"file unreadable":           with("409", map[string]string{"raw read": "409", "raw save": "409", "off": "200= 409 409 409", "delete elsewhere": "404"}),
		"one file renamed":          with("200", map[string]string{"move": "-"}),
		"two folders":               with("200", map[string]string{"raw save": "404"}),
		"bare name one":             with("200", bare),
		"bare name several":         with("409", bare),
		"other server only":         with("404", map[string]string{"delete": "-", "off": "404 200=", "on": "404 200=", "raw save": "404"}),
	})
}

func withFile(file string) []act {
	edit := func(proto string, more ...string) func(p *samePlace, w world, typed bool) *httptest.ResponseRecorder {
		return edits(proto, append(more, "originalConfigFile", file)...)
	}
	toggle := func(enable bool) func(p *samePlace, w world, typed bool) *httptest.ResponseRecorder {
		return func(p *samePlace, w world, typed bool) *httptest.ResponseRecorder {
			sent := map[string]any{"enable": enable, "configFile": file, "agent_id": strings.TrimSuffix(strings.TrimPrefix(p.prefix, "agent_"), "::")}
			if typed {
				sent["protocol"] = "http"
			}
			body, _ := json.Marshal(sent)
			return p.do("POST", "/api/routes/"+w.id+"/toggle", string(body), nil)
		}
	}
	return []act{
		{"edit", edit("http")},
		{"rename", edit("http", "serviceName", "fresh")},
		{"move", func(p *samePlace, w world, typed bool) *httptest.ResponseRecorder {
			w.target = "third.yml"
			return edit("http")(p, w, typed)
		}},
		{"type", edit("tcp")},
		{"delete", func(p *samePlace, w world, typed bool) *httptest.ResponseRecorder {
			return p.drop(w.id, typedAs(typed, "protocol", "configFile", file)...)
		}},
		{"off", toggle(false)},
		{"on", toggle(true)},
		{"raw read", func(p *samePlace, w world, typed bool) *httptest.ResponseRecorder {
			return p.do("GET", "/api/routes/"+w.id+"/raw?configFile="+file+map[bool]string{true: "&protocol=http"}[typed], "", nil)
		}},
		{"raw save", func(p *samePlace, w world, typed bool) *httptest.ResponseRecorder {
			return p.do("POST", "/api/routes/"+w.id+"/raw", fmt.Sprintf(freeText, `,"configFile":"`+file+`"`+map[bool]string{true: `,"protocol":"http"`}[typed]), nil)
		}},
	}
}

func threeFiles(p *samePlace) {
	if p.agent == nil {
		p.paths("dynamic.yml", "other.yml", "third.yml")
	}
}

func TestTheSentFileIsTheFileOfTheRoute(t *testing.T) {
	twins := map[string]string{"dynamic.yml": sameNames(true, "http"), "other.yml": sameNames(true, "http"), "third.yml": ""}
	none := map[string]string{"dynamic.yml": "", "other.yml": "", "third.yml": ""}
	kept := []string{"dynamic.yml::web http", "other.yml::web http"}
	for _, row := range []struct {
		name, id, file, code string
		files                map[string]string
		saved                []string
		but                  map[string]string
	}{
		{name: "bare name", id: "web", file: "other.yml", code: "200", files: twins, but: map[string]string{"on": "200"}},
		{name: "named file", id: "other.yml::web", file: "other.yml", code: "200", files: twins, but: map[string]string{"on": "200"}},
		{name: "another file in the id", id: "dynamic.yml::web", file: "other.yml", code: "404", files: twins, but: map[string]string{"raw save": "409"}},
		{name: "no route there", id: "web", file: "third.yml", code: "404", files: twins, but: map[string]string{"raw save": "404 409"}},
		{name: "no such file", id: "web", file: "gone.yml", code: "404", files: twins, but: map[string]string{"raw save": "409"}},
		{name: "stored bare name", id: "web", file: "other.yml", code: "200", files: none, saved: kept, but: map[string]string{"off": "404", "raw read": "404", "raw save": "404 409"}},
		{name: "stored named file", id: "other.yml::web", file: "other.yml", code: "200", files: none, saved: kept, but: map[string]string{"off": "200", "raw read": "404", "raw save": "404 409"}},
		{name: "stored and another file in the id", id: "dynamic.yml::web", file: "other.yml", code: "404", files: none, saved: kept, but: map[string]string{"raw save": "409"}},
		{name: "stored bare key of another file", id: "web", file: "other.yml", code: "404", files: none, saved: []string{"web http"}, but: map[string]string{"raw save": "404 409"}},
	} {
		for _, a := range withFile(row.file) {
			for _, side := range both {
				if side == "agent" && strings.HasPrefix(a.name, "raw") {
					continue
				}
				for _, typed := range []bool{true, false} {
					t.Run(fmt.Sprintf("%s %s %s typed %v", row.name, a.name, side, typed), func(t *testing.T) {
						onOne(t, side, func(p *samePlace) {
							w := world{id: row.id, target: "other.yml", files: row.files, saved: row.saved, setup: threeFiles}
							w.build(t, p)
							was := p.everything()
							got := a.run(p, w, typed)
							now := p.everything()
							code := row.code
							if other := strings.Fields(row.but[a.name]); len(other) > 0 {
								code = other[len(other)-1]
								if typed {
									code = other[0]
								}
							}
							if fmt.Sprint(got.Code) != code {
								t.Fatalf("answer %d, not %s: %s", got.Code, code, got.Body)
							}
							if now["dynamic.yml"] != was["dynamic.yml"] {
								t.Errorf("the route of dynamic.yml changed\n%s", now["dynamic.yml"])
							}
							if got.Code != 200 && !maps.Equal(was, now) {
								t.Errorf("something changed\n%v\nbefore\n%v", now, was)
							}
						})
					})
				}
			}
		}
	}
}

func TestAnEditNamesTheFileThatCannotBeRead(t *testing.T) {
	for _, side := range both {
		onOne(t, side, func(p *samePlace) {
			p.write("dynamic.yml", "")
			if locked(p); p.agent == nil {
				p.paths("dynamic.yml", "locked.yml")
			}
			was := p.everything()
			for _, more := range [][]string{nil, {"originalProtocol", "http"}} {
				got := p.save("web", "http", append([]string{"configFile", "dynamic.yml"}, more...)...)
				if got.Code != 409 || !strings.Contains(got.Body.String(), "locked.yml") || !maps.Equal(was, p.everything()) {
					t.Errorf("%s: %d %s", side, got.Code, got.Body)
				}
			}
		})
	}
}

func TestARouteOfTwoFoldersGoesBackToItsFile(t *testing.T) {
	onOne(t, "host", func(p *samePlace) {
		twoFolders(p)
		p.write("a/dynamic.yml", "")
		p.write("b/dynamic.yml", sameNames(true, "http"))
		p.write("other.yml", "")
		p.code(p.toggle("dynamic.yml::web", false, "http"), 200)
		if p.text("a/dynamic.yml") != "" || len(p.names("b/dynamic.yml", "http", "routers")) != 0 {
			t.Fatal("switched off in the wrong file")
		}
		p.code(p.toggle("dynamic.yml::web", true, "http"), 200)
		if p.text("a/dynamic.yml") != "" || len(p.names("b/dynamic.yml", "http", "routers")) != 1 {
			t.Errorf("switched on in the wrong file\n%s", p.text("a/dynamic.yml"))
		}
		p.code(p.toggle("dynamic.yml::web", false, "http"), 200)
		p.code(p.save("dynamic.yml::web", "http", "originalProtocol", "http"), 200)
		p.code(p.toggle("dynamic.yml::web", true, "http"), 200)
		if p.text("a/dynamic.yml") != "" || !strings.Contains(p.text("b/dynamic.yml"), "10.0.0.9:99") {
			t.Errorf("the edited route is in the wrong file\n%s", p.text("a/dynamic.yml"))
		}
	})
}

func TestAFullPathChoosesBetweenTwoFolders(t *testing.T) {
	onOne(t, "host", func(p *samePlace) {
		full := filepath.Join(p.dir, "b/dynamic.yml")
		for name, run := range map[string]func() *httptest.ResponseRecorder{
			"delete": func() *httptest.ResponseRecorder { return p.drop("dynamic.yml::web", "configFile", full) },
			"edit":   func() *httptest.ResponseRecorder { return p.save("dynamic.yml::web", "http", "configFile", full) },
			"rename": func() *httptest.ResponseRecorder {
				return p.save(full+"::web", "http", "configFile", full, "serviceName", "fresh")
			},
		} {
			twoFolders(p)
			p.write("a/dynamic.yml", sameNames(true, "http"))
			p.write("b/dynamic.yml", sameNames(true, "http"))
			p.write("other.yml", "")
			was := p.text("a/dynamic.yml")
			if w := run(); w.Code != 200 || p.text("a/dynamic.yml") != was || p.text("b/dynamic.yml") == was {
				t.Errorf("%s: %d %s\n%s", name, w.Code, w.Body, p.text("b/dynamic.yml"))
			}
		}
	})
}

func TestARawSaveCreatesAListedFile(t *testing.T) {
	onOne(t, "host", func(p *samePlace) {
		p.paths("dynamic.yml", "new.yml")
		p.write("dynamic.yml", sameNames(true, "udp"))
		was := p.text("dynamic.yml")
		p.code(rawCall(p, "POST", world{id: "new.yml::web"}, false), 200)
		if p.text("dynamic.yml") != was || len(p.names("new.yml", "http", "routers")) != 1 {
			t.Errorf("%s\n%s", p.text("dynamic.yml"), p.text("new.yml"))
		}
	})
}
