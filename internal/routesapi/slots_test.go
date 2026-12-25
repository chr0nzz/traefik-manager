package routesapi

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

func rawGetTook(t *testing.T, h *helpGate) (int, time.Duration) {
	t.Helper()
	start := time.Now()
	w := h.do("GET", "/api/routes/base/raw", "", nil)
	return w.Code, time.Since(start)
}

func TestSlowAgentEditsLeaveLocalSlotsFree(t *testing.T) {
	f := newFakeAgent(t, agentRouter, 1500*time.Millisecond)
	h := agentGate(t, map[string]string{"a0": f.srv.URL, "a1": f.srv.URL})
	var wg sync.WaitGroup
	for _, id := range []string{"a0", "a1"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			toggleAgent(h, id)
		}()
	}
	deadline := time.Now().Add(2 * time.Second)
	for f.inFlight.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if f.inFlight.Load() < 2 {
		t.Fatal("agent edits did not start")
	}
	code, took := rawGetTook(t, h)
	wg.Wait()
	if code != 200 || took > 500*time.Millisecond {
		t.Fatalf("local raw get %d after %s while two agent edits ran", code, took)
	}
}

func TestEditWaitingOnTheLockHoldsNoSlot(t *testing.T) {
	for _, tc := range []struct{ name, path, body string }{
		{"toggle", "/api/routes/base/toggle", `{"enable": true}`},
		{"raw save", "/api/routes/dynamic.yml::base/raw", rawBody},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHelpGate(t, "", nil)
			unlock, ok := fileio.StrictEditLock(h.settings, "config:local")
			if !ok {
				t.Fatal("lock")
			}
			var wg sync.WaitGroup
			for range 3 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					h.do("POST", tc.path, tc.body, nil)
				}()
			}
			time.Sleep(150 * time.Millisecond)
			code, took := rawGetTook(t, h)
			unlock()
			wg.Wait()
			if code != 200 || took > 500*time.Millisecond {
				t.Fatalf("raw get %d after %s while edits waited on the lock", code, took)
			}
		})
	}
}

func TestEditSlotWaitIsBounded(t *testing.T) {
	old := editSlotWait
	editSlotWait = 100 * time.Millisecond
	defer func() { editSlotWait = old }()
	h := newHelpGate(t, "", nil)
	var held []func()
	for range cap(localEditSlots) {
		r, ok := acquireSlot(context.Background(), localEditSlots)
		if !ok {
			t.Fatal("slot")
		}
		held = append(held, r)
	}
	defer func() {
		for _, r := range held {
			r()
		}
	}()
	done := make(chan int, 1)
	go func() {
		code, _ := rawGetTook(t, h)
		done <- code
	}()
	select {
	case code := <-done:
		if code != 503 {
			t.Fatalf("raw get %d, want 503", code)
		}
	case <-time.After(3 * time.Second):
		for _, r := range held {
			r()
		}
		held = nil
		<-done
		t.Fatal("raw get waited for a slot without bound")
	}
	agentRelease, ok := acquireEditSlot(context.Background(), true)
	if !ok {
		t.Fatal("agent pool shares the local slots")
	}
	agentRelease()
}

func TestAgentRouterNamesUseTheAgentPool(t *testing.T) {
	f := newFakeAgent(t, agentRouter, 0)
	h := agentGate(t, map[string]string{"a0": f.srv.URL})
	old := editSlotWait
	editSlotWait = 100 * time.Millisecond
	defer func() { editSlotWait = old }()
	var held []func()
	for range cap(localEditSlots) {
		r, _ := acquireSlot(context.Background(), localEditSlots)
		held = append(held, r)
	}
	w := h.do("GET", "/api/manager/router-names?server=a0", "", nil)
	for _, r := range held {
		r()
	}
	if w.Code != 200 || f.gets.Load() != 1 {
		t.Fatalf("router names %d, agent loads %d with local slots full", w.Code, f.gets.Load())
	}
}
