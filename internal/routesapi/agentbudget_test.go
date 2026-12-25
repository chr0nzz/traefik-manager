package routesapi

import (
	"context"
	"net/http/httptest"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/routes"
)

var peakMu sync.Mutex

func heapObjects() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

func peakDuring(f func()) uint64 {
	peakMu.Lock()
	defer peakMu.Unlock()
	old := debug.SetGCPercent(5)
	defer debug.SetGCPercent(old)
	runtime.GC()
	base := heapObjects()
	var peak atomic.Uint64
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			if h := heapObjects(); h > peak.Load() {
				peak.Store(h)
			}
			select {
			case <-done:
				return
			case <-time.After(200 * time.Microsecond):
			}
		}
	}()
	f()
	close(done)
	<-stopped
	if peak.Load() < base {
		return 0
	}
	return peak.Load() - base
}

func TestAgentRepliesAreUnderTheRequestBudget(t *testing.T) {
	big := "x: [" + strings.TrimSuffix(strings.Repeat("0,", 3<<20), ",") + "]\n"
	anchor := "a: &a [" + strings.TrimSuffix(strings.Repeat("0,", 1000), ",") + "]\nx: [" + strings.TrimSuffix(strings.Repeat("*a,", 1000), ",") + "]\n"
	tokens := []byte(`{"files": [], "pad": [` + strings.TrimSuffix(strings.Repeat("0,", 4<<20-64), ",") + `]}`)
	for _, shape := range []struct {
		name    string
		content string
		raw     []byte
	}{{"flow-list-6MiB", big, nil}, {"aliases-1M", anchor, nil}, {"json-tokens-8MiB", "", tokens}} {
		t.Run(shape.name, func(t *testing.T) { agentBudgetCases(t, shape.content, shape.raw) })
	}
}

func agentBudgetCases(t *testing.T, content string, raw []byte) {
	f := newFakeAgent(t, content, 0)
	f.raw = raw
	h := agentGate(t, map[string]string{"a1": f.srv.URL})
	cases := []struct {
		name string
		run  func() *httptest.ResponseRecorder
	}{
		{"toggle", func() *httptest.ResponseRecorder { return toggleAgent(h, "a1") }},
		{"delete", func() *httptest.ResponseRecorder {
			return h.do("POST", "/delete/r0", "agent_id=a1", map[string]string{"Content-Type": "application/x-www-form-urlencoded", "X-Requested-With": "fetch"})
		}},
		{"router-names", func() *httptest.ResponseRecorder { return h.do("GET", "/api/manager/router-names?server=a1", "", nil) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var w *httptest.ResponseRecorder
			peak := peakDuring(func() { w = tc.run() })
			t.Logf("%s: peak %d MiB", tc.name, peak>>20)
			if named := tc.name == "router-names" && w.Code == 409 && strings.Contains(w.Body.String(), routes.TooLarge); !named && !(w.Code == 409 && strings.Contains(w.Body.String(), "too large")) && (raw == nil || w.Code != 502) {
				t.Fatalf("6 MiB agent reply: %d %.200s", w.Code, w.Body)
			}
			if peak > 128<<20 {
				t.Fatalf("peak %d MiB before hand-off", peak>>20)
			}
		})
	}
	if f.posts.Load() != 0 {
		t.Fatal("agent written")
	}
}

func safeLoad(b *routes.Budget, content string) (routes.AgentFile, bool) {
	f, err := routes.LoadAgentFile(context.Background(), b, "f.yml", content)
	return f, err == nil
}

func TestAgentAliasesStopAtTheBudget(t *testing.T) {
	content := "a: &a [" + strings.TrimSuffix(strings.Repeat("0,", 1000), ",") + "]\nx: [" + strings.TrimSuffix(strings.Repeat("*a,", 1000), ",") + "]\n"
	b := routes.NewBudget()
	if _, ok := safeLoad(b, content); ok {
		t.Fatal("1M expanded values loaded")
	}
	b = routes.NewBudgetOf(int64(4*len(content)) + 4096*512)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, ok := safeLoad(b, content)
	runtime.ReadMemStats(&after)
	if ok {
		t.Fatal("expansion past the budget loaded")
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 4<<20 {
		t.Fatalf("%d KiB allocated past the budget", alloc>>10)
	}
	if _, ok := safeLoad(routes.NewBudget(), "x: [1, 2]\n"); !ok {
		t.Fatal("small list refused")
	}
}
