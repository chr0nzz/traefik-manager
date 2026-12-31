package agentsapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestAnOlderAgentGetsNoRawSaveForAnUnclearFile(t *testing.T) {
	http1 := strings.Split(bothTypes, "tcp:")[0]
	single := func(v any) map[string]any {
		if v == nil {
			return map[string]any{}
		}
		return map[string]any{"single": v}
	}
	for _, w := range []struct {
		name, id   string
		files      []string
		single     any
		read, save int
		code       string
	}{
		{"file there", "a.yml::web", []string{"a.yml", http1, "b.yml", http1}, false, 200, 200, ""},
		{"file gone", "gone.yml::web", []string{"a.yml", http1, "b.yml", ""}, false, 200, 404, "route_not_found"},
		{"file gone folder of one", "gone.yml::web", []string{"a.yml", http1}, false, 200, 404, "route_not_found"},
		{"file gone agent does not say", "gone.yml::web", []string{"a.yml", http1}, nil, 200, 404, "route_not_found"},
		{"file unreadable", "locked.yml::web", []string{"a.yml", http1}, false, 200, 409, "raw_name_unchecked"},
		{"one file renamed", "old.yml::web", []string{"main.yml", http1}, true, 200, 200, ""},
		{"bare name one", "web", []string{"a.yml", "", "b.yml", http1}, false, 200, 200, ""},
		{"bare name several", "web", []string{"a.yml", http1, "b.yml", http1}, false, 409, 409, "route_file_needed"},
	} {
		for _, typed := range []bool{true, false} {
			t.Run(fmt.Sprint(w.name, " typed ", typed), func(t *testing.T) {
				var mu sync.Mutex
				posts := 0
				r := newRig(t, echoAgent(t, func(rw http.ResponseWriter, q *http.Request) {
					mu.Lock()
					defer mu.Unlock()
					rw.Header().Set("Content-Type", "application/json")
					switch {
					case q.Method == "POST":
						posts++
						rw.Write([]byte(`{"ok": true}`))
					case strings.HasSuffix(q.URL.Path, "/configs"):
						body, files := single(w.single), []any{}
						for i := 0; i < len(w.files); i += 2 {
							files = append(files, map[string]any{"name": w.files[i], "content": w.files[i+1]})
						}
						body["files"], body["unreadable"] = files, []any{map[string]any{"name": "locked.yml", "code": "file_unreadable", "error": "no"}}
						b, _ := json.Marshal(body)
						rw.Write(b)
					default:
						rw.Write([]byte(`{"raw": "x: 1", "proto": "http"}`))
					}
				}))
				path, more := "/api/agents/proxy/a1/routes/"+w.id+"/raw", ""
				query := ""
				if typed {
					query, more = "?protocol=http", `"protocol": "http", `
				}
				ask := func(method, path, body string, want int) {
					t.Helper()
					got := httptest.NewRecorder()
					r.gate.ServeHTTP(got, r.request(method, path, body, "application/json"))
					if got.Code != want || want >= 400 && !strings.Contains(got.Body.String(), w.code) {
						t.Errorf("%s %d, not %d: %s", method, got.Code, want, got.Body)
					}
				}
				ask("GET", path+query, "", w.read)
				ask("POST", path, `{`+more+`"content": "http: {routers: {web: {service: a}}}"}`, w.save)
				if reached := posts == 1; reached != (w.save == 200) {
					t.Errorf("%d saves reached the agent", posts)
				}
			})
		}
	}
}
