package agentsapi

import (
	"net/http"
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
	if gets != 0 || posts != 4 {
		t.Fatalf("without a type: %d reads, %d saves", gets, posts)
	}
}
