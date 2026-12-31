package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestTheAgentPicksOneFileForTheRawEditor(t *testing.T) {
	other := strings.ReplaceAll(strings.ReplaceAll(sameHTTP, "service: web", "service: other"), "    web: {load", "    other: {load")
	for _, w := range []struct {
		name, id   string
		files      map[string]string
		single     bool
		read, save int
	}{
		{"file there", "a.yml::web", map[string]string{"a.yml": sameHTTP, "b.yml": other}, false, 200, 200},
		{"file gone", "gone.yml::web", map[string]string{"a.yml": sameHTTP, "b.yml": "{}\n"}, false, 400, 400},
		{"file gone folder of one", "gone.yml::web", map[string]string{"a.yml": sameHTTP}, false, 400, 400},
		{"file unreadable", "locked.yml::web", map[string]string{"a.yml": sameHTTP, "locked.yml": sameHTTP}, false, 404, 500},
		{"one file renamed", "old.yml::web", map[string]string{"main.yml": sameHTTP}, true, 409, 409},
		{"bare name one", "web", map[string]string{"a.yml": "{}\n", "b.yml": sameHTTP}, false, 200, 200},
		{"bare name several", "web", map[string]string{"a.yml": sameHTTP, "b.yml": sameHTTP}, false, 409, 409},
		{"bare name several beside a broken file", "web", map[string]string{"a.yml": "http: [", "b.yml": sameHTTP, "c.yml": sameHTTP}, false, 409, 409},
	} {
		for _, typed := range []bool{true, false} {
			t.Run(fmt.Sprint(w.name, " typed ", typed), func(t *testing.T) {
				dir, backups := t.TempDir(), t.TempDir()
				for name, text := range w.files {
					os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644)
				}
				a := &App{cfg: &Config{ConfigPath: dir, BackupDir: backups}}
				if w.single {
					a.cfg.ConfigPath = filepath.Join(dir, "main.yml")
				}
				if _, there := w.files["locked.yml"]; there {
					os.Chmod(filepath.Join(dir, "locked.yml"), 0)
					if _, err := os.ReadFile(filepath.Join(dir, "locked.yml")); err == nil {
						t.Skip("this user reads every file")
					}
				}
				state := func() map[string]string {
					out := map[string]string{}
					for _, folder := range []string{dir, backups} {
						all, _ := filepath.Glob(filepath.Join(folder, "*"))
						for _, path := range all {
							b, _ := os.ReadFile(path)
							out[path] = string(b)
						}
					}
					return out
				}
				was, query := state(), ""
				body := map[string]any{"content": strings.Replace(sameHTTP, "10.0.0.1", "10.0.0.9", 1)}
				if typed {
					query, body["protocol"] = "?protocol=http", "http"
				}
				read := httptest.NewRecorder()
				a.routeRawGetHandler(read, httptest.NewRequest("GET", "/api/routes/x/raw"+query, nil), w.id)
				if read.Code != w.read {
					t.Errorf("read %d, not %d: %s", read.Code, w.read, read.Body)
				}
				sent, _ := json.Marshal(body)
				save := httptest.NewRecorder()
				a.routeRawSaveHandler(save, httptest.NewRequest("POST", "/api/routes/x/raw", strings.NewReader(string(sent))), w.id)
				if save.Code != w.save {
					t.Fatalf("save %d, not %d: %s", save.Code, w.save, save.Body)
				}
				if changed := !reflect.DeepEqual(state(), was); changed != (w.save == 200) {
					t.Errorf("changed %v\n%v", changed, state())
				}
			})
		}
	}
}
