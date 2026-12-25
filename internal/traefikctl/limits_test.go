package traefikctl

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

func limits(t *testing.T, env map[string]string, now *time.Time) (*Limits, string) {
	t.Helper()
	dir := t.TempDir()
	store := &auth.RateStore{ConfigDir: dir, Now: func() time.Time { return *now }}
	return NewLimits(store, func(k string) (string, bool) { v, ok := env[k]; return v, ok }), dir
}

func at(t time.Time) float64 { return float64(t.Unix()) }

func TestRestartsPerCallerAndInTotal(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l, dir := limits(t, map[string]string{"RESTART_TOTAL_LIMIT": "4 per minute"}, &now)
	for i := range 3 {
		if _, wait := l.Take("198.51.100.1", HostScope, at(now)); wait != 0 {
			t.Fatalf("restart %d refused", i)
		}
	}
	now = now.Add(20 * time.Second)
	for range 5 {
		if _, wait := l.Take("198.51.100.1", HostScope, at(now)); wait != 40 {
			t.Fatalf("wait %d, want 40", wait)
		}
	}
	if _, wait := l.Take("198.51.100.2", HostScope, at(now)); wait != 0 {
		t.Fatal("a refused caller used up the total")
	}
	if _, wait := l.Take("198.51.100.3", HostScope, at(now)); wait == 0 {
		t.Fatal("the total is not limited")
	}
	if _, wait := l.Take("198.51.100.1", AgentScope("a1"), at(now)); wait != 0 {
		t.Fatal("the host and an agent share a count")
	}
	b, _ := os.ReadFile(filepath.Join(dir, auth.RateStoreFile))
	for _, key := range []string{`"LIMITER/traefik-restart/198.51.100.1/host/3/1/minute":[3,`, `"LIMITER/traefik-restart/all/host/4/1/minute":[4,`,
		`"LIMITER/traefik-restart/all/agent/a1/4/1/minute":[1,`} {
		if !strings.Contains(string(b), key) {
			t.Errorf("missing %s in %s", key, b)
		}
	}
	now = now.Add(41 * time.Second)
	if _, wait := l.Take("198.51.100.1", HostScope, at(now)); wait != 0 {
		t.Fatal("still refused after the window")
	}
}

func TestGiveBack(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l, _ := limits(t, nil, &now)
	for range 8 {
		slot, wait := l.Take("a", HostScope, at(now))
		if wait != 0 {
			t.Fatal("failed restarts used up the limit")
		}
		l.GiveBack(slot)
		l.GiveBack(slot)
	}
	once, _ := l.Take("b", HostScope, at(now))
	l.Take("b", HostScope, at(now))
	l.Take("b", HostScope, at(now))
	l.GiveBack(once)
	l.GiveBack(once)
	if _, wait := l.Take("b", HostScope, at(now)); wait != 0 {
		t.Fatal("the slot was not given back")
	}
	if _, wait := l.Take("b", HostScope, at(now)+500); wait != 1 {
		t.Fatalf("one slot was given back twice, or the wait is under a second: %d", wait)
	}
	old, _ := l.Take("a", HostScope, at(now))
	now = now.Add(61 * time.Second)
	for range 3 {
		l.Take("a", HostScope, at(now))
	}
	l.GiveBack(old)
	l.GiveBack(nil)
	if _, wait := l.Take("a", HostScope, at(now)); wait == 0 {
		t.Fatal("a slot of an old window was given back in a new one")
	}
}

func TestLimitsCanBeOffAndWrongValuesUseTheDefault(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	off, _ := limits(t, map[string]string{"RESTART_LIMIT": "off", "RESTART_TOTAL_LIMIT": ""}, &now)
	for range 20 {
		if _, wait := off.Take("a", HostScope, at(now)); wait != 0 {
			t.Fatal("limited while off")
		}
	}
	bad, _ := limits(t, map[string]string{"RESTART_LIMIT": "many"}, &now)
	for range 3 {
		bad.Take("a", HostScope, at(now))
	}
	if _, wait := bad.Take("a", HostScope, at(now)); wait == 0 {
		t.Fatal("a wrong RESTART_LIMIT turned the limit off")
	}
}

func TestSimultaneousRestartsStayWithinTheLimit(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l, _ := limits(t, nil, &now)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, wait := l.Take("a", HostScope, at(now)); wait == 0 {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 3 {
		t.Fatalf("%d restarts let through, want 3", ok)
	}
}
