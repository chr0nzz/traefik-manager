package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	sameHTTP = "http:\n  routers:\n    web: {rule: Host(`web.example.com`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://10.0.0.1:80'}]}}\n"
	sameTCP  = "tcp:\n  routers:\n    web: {rule: HostSNI(`*`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{address: '10.0.0.2:5432'}]}}\n"
)

func TestTheRawEditorTouchesOneRoute(t *testing.T) {
	dir := t.TempDir()
	a := &App{cfg: &Config{ConfigPath: dir, BackupDir: t.TempDir()}}
	path := filepath.Join(dir, "routes.yml")
	ask := func(method, id, query string, body map[string]any, status int, code string) map[string]any {
		t.Helper()
		sent, _ := json.Marshal(body)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/api/routes/x/raw"+query, strings.NewReader(string(sent)))
		if method == http.MethodGet {
			a.routeRawGetHandler(rec, req, id)
		} else {
			a.routeRawSaveHandler(rec, req, id)
		}
		var got map[string]any
		json.Unmarshal(rec.Body.Bytes(), &got)
		if found, _ := got["code"].(string); rec.Code != status || found != code {
			t.Fatalf("%s %s: %d %s", method, query, rec.Code, rec.Body)
		}
		return got
	}
	for _, id := range []string{"web", "routes.yml::web"} {
		os.WriteFile(path, []byte(sameHTTP+sameTCP), 0o644)
		if shown := ask("GET", id, "", nil, 200, ""); shown["proto"] != "http" {
			t.Fatalf("shown %v", shown)
		}
		ask("GET", id, "?protocol=udp", nil, 404, "route_not_found")
		shown := ask("GET", id, "?protocol=TCP", nil, 200, "")
		raw, _ := shown["raw"].(string)
		if shown["proto"] != "tcp" || strings.Contains(raw, "http") {
			t.Fatalf("shown %v", shown)
		}
		renamed := strings.Replace(strings.Replace(raw, "web:", "db:", 1), "5432", "5433", 1)
		ask("POST", id, "", map[string]any{"content": renamed}, 409, "route_type_needed")
		ask("POST", id, "", map[string]any{"content": raw}, 409, "raw_route_taken")
		ask("POST", id, "", map[string]any{"content": renamed, "protocol": "udp"}, 404, "route_not_found")
		if got, _ := os.ReadFile(path); string(got) != sameHTTP+sameTCP {
			t.Fatalf("a refused save changed the file\n%s", got)
		}
		was := readConfigFile(path)["http"]
		ask("POST", id, "", map[string]any{"content": renamed, "protocol": "tcp"}, 200, "")
		now := readConfigFile(path)
		if !reflect.DeepEqual(now["http"], was) || sectionMap(now, "tcp", "routers")["db"] == nil || len(sectionMap(now, "tcp", "routers")) != 1 {
			t.Errorf("saved %v", now)
		}
	}
	os.WriteFile(path, []byte(sameTCP), 0o644)
	ask("GET", "web", "", nil, 200, "")
	ask("POST", "web", "", map[string]any{"content": strings.Replace(sameTCP, "5432", "5434", 1)}, 200, "")
}
