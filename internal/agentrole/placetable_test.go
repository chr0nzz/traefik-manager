package agentrole

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheAgentPicksOneFileForTheRawEditor(t *testing.T) {
	for _, w := range []struct {
		name, id string
		files    map[string]string
		single   bool
		read     int
		save     int
	}{
		{"file there", "a.yml::web", map[string]string{"a.yml": sameHTTP, "b.yml": strings.ReplaceAll(strings.ReplaceAll(sameHTTP, "service: web", "service: other"), "services:\n    web:", "services:\n    other:")}, false, 200, 200},
		{"file gone", "gone.yml::web", map[string]string{"a.yml": sameHTTP, "b.yml": "{}\n"}, false, 404, 409},
		{"file gone folder of one", "gone.yml::web", map[string]string{"a.yml": sameHTTP}, false, 404, 409},
		{"file unreadable", "locked.yml::web", map[string]string{"a.yml": sameHTTP, "locked.yml": sameHTTP}, false, 409, 409},
		{"one file renamed", "old.yml::web", map[string]string{"main.yml": sameHTTP}, true, 409, 409},
		{"bare name one", "web", map[string]string{"a.yml": "{}\n", "b.yml": sameHTTP}, false, 200, 200},
		{"bare name several", "web", map[string]string{"a.yml": sameHTTP, "b.yml": sameHTTP}, false, 409, 409},
		{"bare name several beside a broken file", "web", map[string]string{"a.yml": "http: [", "b.yml": sameHTTP, "c.yml": sameHTTP}, false, 409, 409},
	} {
		for _, typed := range []bool{true, false} {
			t.Run(fmt.Sprint(w.name, " typed ", typed), func(t *testing.T) {
				dir := t.TempDir()
				for name, text := range w.files {
					lay(t, dir, map[string]string{"config/" + name: text})
				}
				a := within(t, dir)
				if w.single {
					a.cfg.ConfigPath = filepath.Join(dir, "config", "main.yml")
				}
				if _, there := w.files["locked.yml"]; there {
					os.Chmod(filepath.Join(dir, "config", "locked.yml"), 0)
					if _, err := os.ReadFile(filepath.Join(dir, "config", "locked.yml")); err == nil {
						t.Skip("this user reads every file")
					}
				}
				state := func() map[string]string {
					out := map[string]string{}
					for name := range w.files {
						b, _ := os.ReadFile(filepath.Join(dir, "config", name))
						out[name] = string(b)
					}
					all, _ := filepath.Glob(filepath.Join(dir, "*", "*"))
					out["files"] = strings.Join(all, " ")
					return out
				}
				was, query, sent := state(), "", []any{}
				if typed {
					query, sent = "?protocol=http", []any{"protocol", "http"}
				}
				if w2 := a.ask("GET", "/api/routes/"+w.id+"/raw"+query, "", mainKey); w2.Code != w.read {
					t.Errorf("read %d, not %d: %s", w2.Code, w.read, w2.Body)
				}
				got := a.saveRaw(w.id, strings.Replace(sameHTTP, "10.0.0.1", "10.0.0.9", 1), sent...)
				if got.Code != w.save {
					t.Fatalf("save %d, not %d: %s", got.Code, w.save, got.Body)
				}
				if changed := !maps.Equal(state(), was); changed != (w.save == 200) {
					t.Errorf("changed %v\n%v\nbefore\n%v", changed, state(), was)
				}
			})
		}
	}
}
