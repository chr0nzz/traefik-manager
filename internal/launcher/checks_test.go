package launcher

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/monitor"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

type lineLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lineLog) Write(p []byte) (int, error) { l.mu.Lock(); defer l.mu.Unlock(); return l.b.Write(p) }
func (l *lineLog) String() string              { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func checksOn(t *testing.T, dir string) (*checks, *lineLog) {
	t.Helper()
	logs := &lineLog{}
	l := log.New(logs, "", 0)
	store := &settings.Store{Path: filepath.Join(dir, "manager.yml"), Env: func(string) (string, bool) { return "", false }}
	list := &monitor.Checks{Settings: store, Notify: &notify.Store{Path: filepath.Join(dir, "notifications.yml"), Settings: store}}
	return newChecks(dir, list, func() bool { return true }, l, l, l), logs
}

func lockFree(t *testing.T, dir string) bool {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, monitor.LockName), os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
}

func TestGoOwnsTheMonitorAndWaitsForSettingsItCanRead(t *testing.T) {
	for name, tc := range map[string]struct {
		text string
		runs bool
	}{
		"no file yet":           {"", true},
		"normal":                {"domains: [example.com]\n", true},
		"JSON":                  {"{\n  \"domains\": [\"example.com\"]\n}\n", true},
		"a tab":                 {"domains: [example.com] # x\ty\n", true},
		"a tag":                 {"domains: !!seq [example.com]\n", true},
		"broken":                {"domains: [\n", false},
		"a list":                {"- a\n", false},
		"a number out of range": {"route_check_interval: .inf\n", false},
		"a folder instead":      {"DIR", false},
		"unknown agent key":     {"domains: [a.test]\nsomething_new: 1\n", true},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "manager.yml")
		switch tc.text {
		case "":
		case "DIR":
			os.Mkdir(path, 0o755)
		default:
			os.WriteFile(path, []byte(tc.text), 0o600)
		}
		k, logs := checksOn(t, dir)
		var ran atomic.Int32
		k.owner.Every = time.Millisecond
		k.owner.Monitor.Checks = []monitor.Check{{Name: "one", Every: time.Hour, Run: func(context.Context, *monitor.State) ([]monitor.Alert, error) {
			ran.Add(1)
			return nil, nil
		}}}
		if !k.owner.Take() || lockFree(t, dir) {
			t.Errorf("%s: Go does not own the checks", name)
		}
		k.once(context.Background())
		if (ran.Load() > 0) != tc.runs || strings.Contains(logs.String(), "The background checks wait") == tc.runs {
			t.Errorf("%s: ran %d times: %s", name, ran.Load(), logs)
		}
		if !tc.runs {
			os.RemoveAll(path)
			os.WriteFile(path, []byte("domains: [example.com]\n"), 0o600)
			k.once(context.Background())
			if ran.Load() == 0 {
				t.Errorf("%s: the checks do not go on after the repair", name)
			}
		}
		k.stop(5 * time.Second)
	}
}

func TestTheMonitorModesAreOnlyForTests(t *testing.T) {
	c, err := Load(func(k string) string {
		if strings.Contains(k, "MONITOR") || strings.HasPrefix(k, "TM_TEST") {
			return "off"
		}
		return ""
	})
	if err != nil || c.TestMonitor != "" {
		t.Errorf("%+v %v", c, err)
	}
	defer func(old string) { testMonitor = old }(testMonitor)
	testMonitor = "once"
	if c, err := Load(env(nil)); err != nil || c.TestMonitor != "once" {
		t.Errorf("%+v %v", c, err)
	}
}

func TestStopWaitsForTheCycleAndFreesTheLockLast(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "manager.yml"), []byte("domains: [example.com]\n"), 0o600)
	k, logs := checksOn(t, dir)
	k.owner.Every = time.Millisecond
	running, let := make(chan struct{}), make(chan struct{})
	var raised, freed atomic.Bool
	k.owner.Monitor.Checks = []monitor.Check{{Name: "slow", Every: time.Hour, Run: func(ctx context.Context, s *monitor.State) ([]monitor.Alert, error) {
		close(running)
		<-let
		freed.Store(lockFree(t, dir))
		s.Section("slow").Set("done", true)
		return []monitor.Alert{{Type: "info", Message: notify.Message{Text: "found"}, Category: "config"}}, nil
	}}}
	k.owner.Monitor.Raise = func(monitor.Alert) { raised.Store(true) }
	if !k.owner.Take() {
		t.Fatal("not the owner")
	}
	k.start()
	<-running
	stopped := make(chan struct{})
	go func() { k.stop(10 * time.Second); close(stopped) }()
	select {
	case <-stopped:
		t.Fatal("stopped while the check runs")
	case <-time.After(50 * time.Millisecond):
	}
	if lockFree(t, dir) {
		t.Fatal("the lock is free while the check runs")
	}
	close(let)
	<-stopped
	state, _ := os.ReadFile(filepath.Join(dir, "monitor.json"))
	if freed.Load() || !raised.Load() || !strings.Contains(string(state), `"done": true`) {
		t.Errorf("lock free early %v, raised %v, state %s\n%s", freed.Load(), raised.Load(), state, logs)
	}
	if !lockFree(t, dir) {
		t.Error("the lock is still held after the stop")
	}
}

func TestStopGivesUpOnACheckThatHangs(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "manager.yml"), []byte("domains: [example.com]\n"), 0o600)
	k, logs := checksOn(t, dir)
	running, let := make(chan struct{}), make(chan struct{})
	k.owner.Monitor.Checks = []monitor.Check{{Name: "hangs", Every: time.Hour, Run: func(context.Context, *monitor.State) ([]monitor.Alert, error) {
		close(running)
		<-let
		return nil, nil
	}}}
	k.owner.Take()
	k.start()
	<-running
	begin := time.Now()
	k.stop(50 * time.Millisecond)
	if time.Since(begin) > 5*time.Second || lockFree(t, dir) || !strings.Contains(logs.String(), "still running") {
		t.Errorf("after %v, lock free %v: %s", time.Since(begin), lockFree(t, dir), logs)
	}
	close(let)
	<-k.done
}
