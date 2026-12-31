package agentsapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestTheCountOfAnOldAgentUsesItsLastLines(t *testing.T) {
	const line = `{"RequestScheme":"https","RouterName":"web@file","TLSCurve":"X25519MLKEM768","entryPointName":"websecure"}`
	answers, asked := map[string]any{}, ""
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/traefik/logs" {
			asked = r.URL.RawQuery
		}
		body, there := answers[r.URL.Path]
		if !there {
			w.WriteHeader(404)
			body = map[string]any{"error": "not found"}
		}
		json.NewEncoder(w).Encode(body)
	}))
	defer agent.Close()
	r := newRig(t, agent.URL)
	count := func(query string) (int, map[string]any) {
		w := r.do("GET", "/api/agents/proxy/a1/logs/pq"+query, "")
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	answers["/api/traefik/logs"] = map[string]any{"lines": []string{line, line, "x"}}
	if code, got := count(""); code != 200 || got["pq"] != 2.0 || got["broken"] != 1.0 || got["source"] != "lines" || got["whole"] != false || asked != "lines=1000" {
		t.Errorf("%d %v, asked %s", code, got, asked)
	}
	if count("?lines=200"); asked != "lines=200" {
		t.Errorf("asked %s", asked)
	}
	if code, _ := count("?lines=99999999999999999999"); code != 200 || asked != "lines=50000" {
		t.Errorf("a very large number: %d, asked %s", code, asked)
	}
	for _, bad := range []string{"0", "-1", "x", "1.5", ""} {
		if code, got := count("?lines=" + bad); code != 400 || got["code"] != "invalid_lines" {
			t.Errorf("lines=%s: %d %v", bad, code, got)
		}
	}
	answers["/api/traefik/logs"] = map[string]any{"lines": []string{`{"RequestScheme":"https"}`}}
	answers["/api/traefik/version"] = map[string]any{"Version": "3.7.16"}
	if _, got := count("?lines=301"); got["reason"] != "too_old" || got["version"] != "3.7.16" {
		t.Errorf("%v", got)
	}
	answers["/api/traefik/logs"] = map[string]any{"lines": []any{}, "error": "ACCESS_LOG_PATH not configured", "code": "access_log_missing"}
	if _, got := count("?lines=302"); got["reason"] != "no_path" || got["known"] != false {
		t.Errorf("%v", got)
	}
	answers["/api/logs/pq"] = map[string]any{"ok": true, "source": "log", "pq": 7}
	if _, got := count(""); got["pq"] != 7.0 || got["source"] != "log" {
		t.Errorf("a new agent counts itself: %v", got)
	}
}

func TestAnOldAgentSendsItsLogOnceAtATime(t *testing.T) {
	var now, most, sent atomic.Int32
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/traefik/logs" {
			w.WriteHeader(404)
			w.Write([]byte(`{"error": "not found"}`))
			return
		}
		sent.Add(1)
		if n := now.Add(1); n > most.Load() {
			most.Store(n)
		}
		time.Sleep(30 * time.Millisecond)
		now.Add(-1)
		w.Write([]byte(`{"lines": ["{\"TLSCurve\":\"X25519\",\"RouterName\":\"a@file\"}"]}`))
	}))
	defer agent.Close()
	r := newRig(t, agent.URL)
	var all sync.WaitGroup
	for i := range 24 {
		all.Go(func() {
			w := r.do("GET", fmt.Sprintf("/api/agents/proxy/a1/logs/pq?lines=%d", 100+i%3), "")
			if w.Code != 200 || !strings.Contains(w.Body.String(), `"classic":1`) {
				t.Errorf("%d %s", w.Code, w.Body)
			}
		})
	}
	all.Wait()
	if most.Load() != 1 {
		t.Errorf("%d logs at once, %d in all", most.Load(), sent.Load())
	}
	was := sent.Load()
	r.do("GET", "/api/agents/proxy/a1/logs/pq?lines=700", "")
	r.do("GET", "/api/agents/proxy/a1/logs/pq?lines=700", "")
	if sent.Load() != was+1 {
		t.Errorf("a fresh count was asked for again: %d", sent.Load()-was)
	}
}

func TestBrokenAnswersOfAnOldAgentGiveNoCount(t *testing.T) {
	for _, body := range []string{"", "[]", `{"lines": {}}`, `{"lines": ["a"`, `{"lines": [1]}`, `{"x": [}`, `{"error": "x"}`} {
		if report, _, ok := oldLines([]byte(body)); ok {
			t.Errorf("%s: %+v", body, report)
		}
	}
	if report, problem, ok := oldLines([]byte(`{"error": null, "lines": ["{}"], "x": {"lines": []}}`)); !ok || problem || report == nil {
		t.Errorf("%v %v %v", report, problem, ok)
	}
}

func TestLargeLogsOfAgentsPassAFewAtATime(t *testing.T) {
	var now, most atomic.Int32
	large := `{"lines": ["` + strings.Repeat("a", 2<<20) + `"]}`
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n := now.Add(1); n > most.Load() {
			most.Store(n)
		}
		time.Sleep(20 * time.Millisecond)
		now.Add(-1)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(large))
	}))
	defer agent.Close()
	r := newRig(t, agent.URL)
	var all sync.WaitGroup
	for range 15 {
		all.Go(func() {
			if w := r.do("GET", "/api/agents/proxy/a1/traefik/logs", ""); w.Code != 200 || w.Body.Len() < 2<<20 {
				t.Errorf("%d, %d bytes", w.Code, w.Body.Len())
			}
		})
	}
	all.Wait()
	own := r.api.logs.of("a1")
	if most.Load() > logsPerAgent || len(largeSlots)+len(own.large)+len(own.calls) != 0 {
		t.Errorf("%d at once, slots still taken: %d %d %d", most.Load(), len(largeSlots), len(own.large), len(own.calls))
	}
}

func TestAHangingAgentHoldsUpOnlyItself(t *testing.T) {
	end := make(chan struct{})
	hanging := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-end:
		case <-r.Context().Done():
		}
	}))
	stalling := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"lines": ["`))
		w.(http.Flusher).Flush()
		select {
		case <-end:
		case <-r.Context().Done():
		}
	}))
	large := `{"lines": ["` + strings.Repeat("a", 2<<20) + `"]}`
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/logs/pq" {
			w.WriteHeader(404)
			w.Write([]byte(`{}`))
			return
		}
		w.Write([]byte(large))
	}))
	r := newRig(t, hanging.URL)
	agents, _ := r.api.Agents.Load()
	for id, url := range map[string]string{"a2": healthy.URL, "a3": stalling.URL} {
		agents = append(agents, agentstore.New(yamlrt.Map{{Key: "id", Value: id}, {Key: "name", Value: id}, {Key: "url", Value: url}, {Key: "api_key", Value: agentKey}}))
	}
	if err := r.api.Agents.Save(agents); err != nil {
		t.Fatal(err)
	}
	var all sync.WaitGroup
	for i := range 12 {
		all.Go(func() {
			req := r.request("GET", fmt.Sprintf("/api/agents/proxy/%s/%s", []string{"a1", "a3"}[i%2], []string{"traefik/logs", "logs/pq"}[i/6]), "", "")
			ctx, stop := context.WithTimeout(req.Context(), 3*time.Second)
			defer stop()
			r.gate.ServeHTTP(httptest.NewRecorder(), req.WithContext(ctx))
		})
	}
	time.Sleep(300 * time.Millisecond)
	for _, path := range []string{"traefik/logs", "logs/pq"} {
		at := time.Now()
		if w := r.do("GET", "/api/agents/proxy/a2/"+path, ""); w.Code != 200 || time.Since(at) > time.Second {
			t.Errorf("%s of a healthy agent: %d after %s", path, w.Code, time.Since(at))
		}
	}
	close(end)
	all.Wait()
	for _, s := range []*httptest.Server{hanging, stalling, healthy} {
		s.Close()
	}
}
