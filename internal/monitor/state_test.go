package monitor

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/notify"
)

type vectors struct {
	Now        float64
	RoundTrips []struct{ Name, Text, Plain, Edited string } `json:"round_trips"`
	Cycles     []struct {
		Text   string
		Force  bool
		Ran    []string
		Raised [][3]string
		After  string
	}
}

func load(t *testing.T) vectors {
	f, err := os.Open(filepath.Join("testdata", "state.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.NewDecoder(zr).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func newFile(t *testing.T, text string) (*File, *bytes.Buffer) {
	var out bytes.Buffer
	f := &File{Path: filepath.Join(t.TempDir(), "monitor.json"), Warn: log.New(&out, "", 0)}
	if text != "" {
		if err := os.WriteFile(f.Path, []byte(text), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	return f, &out
}

func text(t *testing.T, f *File) string {
	b, err := os.ReadFile(f.Path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func aside(f *File) []string {
	m, _ := filepath.Glob(f.Path + ".corrupt-*")
	return m
}

func TestStateFilesMatchV1(t *testing.T) {
	v := load(t)
	if len(v.RoundTrips) < 400 {
		t.Fatal("vectors missing")
	}
	for _, c := range v.RoundTrips {
		f, _ := newFile(t, c.Text)
		s := f.Read()
		f.Write(s)
		if got := text(t, f); got != c.Plain {
			t.Errorf("%s:\n got %s\nwant %s", c.Name, got, c.Plain)
			continue
		}
		for _, name := range []string{"traefik", "routes", "certs", "agents"} {
			section := s.Section(name)
			section.MigrateHostKeys()
			section.Prune(map[string]bool{"host": true, "a1": true})
		}
		s.Section("due").Set("new", v.Now)
		f.Write(s)
		if got := text(t, f); got != c.Edited {
			t.Errorf("%s edited:\n got %s\nwant %s", c.Name, got, c.Edited)
		}
		if st, _ := os.Stat(f.Path); st.Mode().Perm() != 0o640 {
			t.Errorf("%s: mode %o", c.Name, st.Mode().Perm())
		}
	}
}

func TestCyclesMatchV1(t *testing.T) {
	v := load(t)
	now := func() time.Time { return time.UnixMicro(int64(v.Now * 1e6)) }
	for i, c := range v.Cycles {
		f, _ := newFile(t, c.Text)
		ran := []string{}
		check := func(name string, every time.Duration, kind string) Check {
			return Check{Name: name, Every: every, Run: func(_ context.Context, s *State) ([]Alert, error) {
				ran = append(ran, name)
				section := s.Section(name)
				old, _ := section.Get("runs")
				n, _ := number(old)
				section.Set("runs", int64(n)+1)
				switch kind {
				case "fails":
					return nil, errors.New("no")
				case "ok":
					return []Alert{{"info", notify.Plain(name + " says"), "config"}, {"error", notify.Plain(name + " again"), "agent"}}, nil
				}
				return nil, nil
			}}
		}
		raised := [][3]string{}
		m := &Monitor{File: f, Now: now, Raise: func(a Alert) { raised = append(raised, [3]string{a.Type, a.Message.Text, a.Category}) },
			Checks: []Check{check("fast", time.Minute, "ok"), check("slow", 24*time.Hour, "ok"), check("fails", time.Minute, "fails"), check("quiet", 2*time.Minute, "")}}
		m.RunOnce(context.Background(), c.Force)
		if !reflect.DeepEqual(ran, c.Ran) || !reflect.DeepEqual(raised, c.Raised) {
			t.Errorf("%d: ran %v want %v, raised %v want %v", i, ran, c.Ran, raised, c.Raised)
		}
		if got := text(t, f); got != c.After {
			t.Errorf("%d:\n got %s\nwant %s", i, got, c.After)
		}
	}
}

func TestNotANumberIsMissingAndSurrogatesStay(t *testing.T) {
	f, _ := newFile(t, `{"due": {"a": NaN, "b": 5, "c": Infinity, "d": -Infinity}, "l": [NaN, 1], "s": {"NaN": "NaN \" Infinity", "x": "a\ud800b"}, "n": NaN}`)
	f.Write(f.Read())
	if got, want := text(t, f), `{"due": {"b": 5}, "l": [null, 1], "s": {"NaN": "NaN \" Infinity", "x": "a\ufffdb"}}`; got != want {
		t.Fatalf("%s", got)
	}
	if len(aside(f)) != 0 {
		t.Fatal("set aside")
	}
}

func TestABrokenStateIsKeptAsideOnce(t *testing.T) {
	deep := strings.Repeat("[", 12<<20)
	for _, src := range []string{"{", "[1]", "5", `"x"`, `{"a": 1} x`, "{\"a\": tru}", `{"a":` + deep, `{"a":` + strings.Repeat("[", 600) + strings.Repeat("]", 600) + "}", "{\"a\": 1,}"} {
		f, out := newFile(t, src)
		s := f.Read()
		if len(s.m) != 0 {
			t.Fatalf("%.20q: %v", src, s.m)
		}
		s.Section("due").Set("x", int64(1))
		f.Write(s)
		k := aside(f)
		if len(k) != 1 || text(t, f) != `{"due": {"x": 1}}` {
			t.Fatalf("%.20q: kept %v, now %s", src, k, text(t, f))
		}
		if b, _ := os.ReadFile(k[0]); string(b) != src {
			t.Fatalf("%.20q: kept %.20q", src, b)
		}
		if st, _ := os.Stat(k[0]); st.Mode().Perm()&0o007 != 0 {
			t.Fatalf("mode %o", st.Mode().Perm())
		}
		if f.Read(); len(aside(f)) != 1 || strings.Count(out.String(), "\n") != 1 {
			t.Fatalf("%.20q: %v %s", src, aside(f), out)
		}
	}
	for _, src := range []string{"", "  \n", "\ufeff{}"} {
		f, out := newFile(t, "x")
		os.WriteFile(f.Path, []byte(src), 0o600)
		if f.Read(); len(aside(f)) != 0 || out.Len() != 0 {
			t.Fatalf("%q: %v", src, aside(f))
		}
	}
}

func TestATooLargeStateIsKeptAside(t *testing.T) {
	f, _ := newFile(t, "{}")
	if err := os.Truncate(f.Path, fileio.MaxStateRead+1); err != nil {
		t.Fatal(err)
	}
	f.Write(f.Read())
	if len(aside(f)) != 1 || text(t, f) != "{}" {
		t.Fatalf("%v", aside(f))
	}
}

func TestABindMountedBrokenStateIsCopiedAside(t *testing.T) {
	old := renameState
	renameState = func(string, string) error { return &os.LinkError{Op: "rename", Err: syscall.EBUSY} }
	defer func() { renameState = old }()
	f, _ := newFile(t, "{broken")
	f.Write(f.Read())
	k := aside(f)
	if len(k) != 1 || text(t, f) != "{}" {
		t.Fatalf("%v %s", k, text(t, f))
	}
	if b, _ := os.ReadFile(k[0]); string(b) != "{broken" {
		t.Fatalf("%q", b)
	}
}

func TestAFailedSaveLetsTheMemoryWin(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes everywhere")
	}
	f, out := newFile(t, `{"due": {"x": 5.0}}`)
	dir := filepath.Dir(f.Path)
	s := f.Read()
	s.Section("due").Set("x", 99.0)
	os.Chmod(dir, 0o500)
	defer os.Chmod(dir, 0o700)
	f.Write(s)
	f.Write(s)
	if v, _ := f.Read().Section("due").Get("x"); v != 99.0 || text(t, f) != `{"due": {"x": 5.0}}` {
		t.Fatalf("%v", v)
	}
	if strings.Count(out.String(), "\n") != 1 {
		t.Fatalf("logged %s", out)
	}
	s.Section("due").Set("x", 1.0)
	if v, _ := f.Read().Section("due").Get("x"); v != 99.0 {
		t.Fatal("the memory shares the caller's state")
	}
	os.Chmod(dir, 0o700)
	f.Write(f.Read())
	if v, _ := f.Read().Section("due").Get("x"); v != 99.0 || text(t, f) != `{"due": {"x": 99.0}}` {
		t.Fatalf("%v", v)
	}
	os.WriteFile(f.Path, []byte(`{"due": {"x": 7}}`), 0o600)
	if v, _ := f.Read().Section("due").Get("x"); v != int64(7) {
		t.Fatalf("the file is not trusted again: %v", v)
	}
}

func TestAStateThatCannotBeReadIsNotWrittenOver(t *testing.T) {
	f, out := newFile(t, `{"due": {"x": 5.0}}`)
	if os.Geteuid() != 0 {
		os.Chmod(f.Path, 0)
		s := f.Read()
		s.Section("due").Set("x", 1.0)
		f.Write(s)
		os.Chmod(f.Path, 0o600)
		if text(t, f) != `{"due": {"x": 5.0}}` || strings.Count(out.String(), "\n") != 1 {
			t.Fatalf("%s %s", text(t, f), out)
		}
		if v, _ := f.Read().Section("due").Get("x"); v != 1.0 {
			t.Fatalf("the memory is gone: %v", v)
		}
	}
	fifo, _ := newFile(t, "")
	syscall.Mkfifo(fifo.Path, 0o600)
	done := make(chan struct{})
	go func() { fifo.Write(fifo.Read()); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("blocks on a FIFO")
	}
	if st, _ := os.Lstat(fifo.Path); st.Mode()&os.ModeNamedPipe == 0 {
		t.Fatal("the FIFO was replaced")
	}
}

func TestAMissingStateStartsEmpty(t *testing.T) {
	f, out := newFile(t, "")
	f.Write(f.Read())
	if text(t, f) != "{}" || out.Len() != 0 {
		t.Fatalf("%s %s", text(t, f), out)
	}
}

func TestAStoppedCycleKeepsWhatIsDone(t *testing.T) {
	f, _ := newFile(t, `{"due": {"one": 5, "two": 5}, "a": {}}`)
	ctx, stop := context.WithCancel(context.Background())
	var raised []string
	after := false
	m := &Monitor{File: f, Now: func() time.Time { return time.Unix(1766100000, 0) }, Raise: func(a Alert) { raised = append(raised, a.Message.Text) }, Checks: []Check{
		{Name: "one", Every: time.Minute, Run: func(_ context.Context, s *State) ([]Alert, error) {
			s.Section("a").Set("one", true)
			return []Alert{{"info", notify.Plain("one"), "config"}}, nil
		}},
		{Name: "two", Every: time.Minute, Run: func(ctx context.Context, s *State) ([]Alert, error) {
			s.Section("a").Set("half", true)
			stop()
			<-ctx.Done()
			return []Alert{{"info", notify.Plain("half"), "config"}}, ctx.Err()
		}},
		{Name: "three", Every: time.Minute, Run: func(context.Context, *State) ([]Alert, error) { after = true; return nil, nil }},
	}}
	m.RunOnce(ctx, false)
	if got := text(t, f); got != `{"due": {"one": 1766100000.0, "two": 5}, "a": {"one": true}}` || !reflect.DeepEqual(raised, []string{"one"}) || after {
		t.Fatalf("%s, raised %v, a check started after the stop: %v", got, raised, after)
	}
	m.RunOnce(ctx, true)
	if after {
		t.Fatal("runs after the stop")
	}
}

func TestAStopDuringACheckThatEndsWellKeepsItsAlerts(t *testing.T) {
	f, _ := newFile(t, `{"due": {"tabs": 5}}`)
	ctx, stop := context.WithCancel(context.Background())
	raised, late := 0, false
	m := &Monitor{File: f, Raise: func(Alert) { raised++ }, Checks: []Check{
		{Name: "tabs", Every: time.Minute, Run: func(_ context.Context, s *State) ([]Alert, error) {
			stop()
			s.Section("tabs").Set("on", true)
			return []Alert{{"info", notify.Plain("on"), "config"}}, nil
		}},
		{Name: "next", Every: time.Minute, Run: func(context.Context, *State) ([]Alert, error) { late = true; return nil, nil }}}}
	m.RunOnce(ctx, false)
	if got := text(t, f); got != `{"due": {"tabs": 5}, "tabs": {"on": true}}` || raised != 1 || late {
		t.Fatalf("%s, %d raised, next ran %v", got, raised, late)
	}
}

func TestAStopWithNothingDoneWritesNothing(t *testing.T) {
	src := `{ "a": {} }`
	f, _ := newFile(t, src)
	ctx, stop := context.WithCancel(context.Background())
	m := &Monitor{File: f, Checks: []Check{{Name: "one", Every: time.Minute, Run: func(ctx context.Context, s *State) ([]Alert, error) { stop(); return nil, ctx.Err() }}}}
	if m.RunOnce(ctx, true); text(t, f) != src {
		t.Fatalf("%s", text(t, f))
	}
}

func TestAHangingCheckIsLeftOutUntilItEnds(t *testing.T) {
	f, _ := newFile(t, "")
	var out bytes.Buffer
	free := make(chan struct{})
	var began atomic.Int32
	others := 0
	m := &Monitor{File: f, stopped: 10 * time.Millisecond, Error: log.New(&out, "", 0), Checks: []Check{
		{Name: "hangs", Every: time.Minute, Limit: 10 * time.Millisecond, Run: func(_ context.Context, s *State) ([]Alert, error) {
			began.Add(1)
			<-free
			s.Section("late").Set("x", int64(1))
			return []Alert{{"info", notify.Plain("late"), "config"}}, nil
		}},
		{Name: "other", Every: time.Minute, Run: func(context.Context, *State) ([]Alert, error) { others++; return nil, nil }}}}
	m.RunOnce(context.Background(), true)
	if m.RunOnce(context.Background(), true); began.Load() != 1 || others != 2 {
		t.Fatalf("started %d times, others ran %d times", began.Load(), others)
	}
	if strings.Count(out.String(), "\n") != 1 || strings.Contains(text(t, f), "late") {
		t.Fatalf("%s %s", out.String(), text(t, f))
	}
	close(free)
	for i := 0; i < 200 && began.Load() == 1; i++ {
		time.Sleep(5 * time.Millisecond)
		m.RunOnce(context.Background(), true)
	}
	if began.Load() != 2 || !strings.Contains(text(t, f), "late") {
		t.Fatalf("does not start again: %d %s", began.Load(), text(t, f))
	}
}

func TestAPanicKeepsTheOldStateAndAFailedRaiseIsAlone(t *testing.T) {
	f, _ := newFile(t, `{"a": {"x": 1}}`)
	raised := 0
	m := &Monitor{File: f, Raise: func(Alert) {
		if raised++; raised == 1 {
			panic("no")
		}
	}, Checks: []Check{
		{Name: "panics", Every: time.Minute, Run: func(_ context.Context, s *State) ([]Alert, error) { s.Section("a").Set("x", int64(2)); panic("x") }},
		{Name: "two", Every: time.Minute, Run: func(context.Context, *State) ([]Alert, error) {
			return []Alert{{"info", notify.Plain("a"), "config"}, {"info", notify.Plain("b"), "config"}}, nil
		}}}}
	m.RunOnce(context.Background(), true)
	if !strings.Contains(text(t, f), `"a": {"x": 1}`) || raised != 2 {
		t.Fatalf("%s %d", text(t, f), raised)
	}
}

func TestAClockThatWasWrongDoesNotStopTheChecks(t *testing.T) {
	now := 1766100000.0
	for last, due := range map[any]bool{now - 60: true, now - 59: false, now + 500: false, now + 86400: false, now + 86401: true, now * 2: true, "x": true} {
		if isDue(last, now, 60) != due {
			t.Errorf("%v: due %v", last, !due)
		}
	}
}

func TestACheckThatPanicsOrHangsDoesNotStopTheOthers(t *testing.T) {
	f, _ := newFile(t, "")
	var out bytes.Buffer
	last := false
	m := &Monitor{File: f, Error: log.New(&out, "", 0), Checks: []Check{
		{Name: "panics", Every: time.Minute, Run: func(context.Context, *State) ([]Alert, error) { panic("a\nb") }},
		{Name: "hangs", Every: time.Minute, Limit: 20 * time.Millisecond, Run: func(ctx context.Context, _ *State) ([]Alert, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}},
		{Name: "last", Every: time.Minute, Run: func(context.Context, *State) ([]Alert, error) { last = true; return nil, nil }},
	}}
	m.RunOnce(context.Background(), false)
	if got := out.String(); !last || got != "Monitor check 'panics' failed: a b\nMonitor check 'hangs' failed: context deadline exceeded\n" {
		t.Fatalf("%v %q", last, got)
	}
	if s := text(t, f); !strings.Contains(s, "panics") || !strings.Contains(s, "last") {
		t.Fatalf("%s", s)
	}
}

func TestUnreadableSettingsSkipTheCycle(t *testing.T) {
	f, _ := newFile(t, `{"agents": {"a1|up": true}}`)
	var out bytes.Buffer
	ready, ran := false, 0
	m := &Monitor{File: f, Ready: func() bool { return ready }, Warn: log.New(&out, "", 0), Checks: []Check{
		{Name: "agents", Every: time.Minute, Run: func(_ context.Context, s *State) ([]Alert, error) { ran++; return nil, nil }}}}
	m.RunOnce(context.Background(), true)
	m.RunOnce(context.Background(), true)
	if ran != 0 || text(t, f) != `{"agents": {"a1|up": true}}` || strings.Count(out.String(), "\n") != 1 {
		t.Fatalf("%d %s %s", ran, text(t, f), out.String())
	}
	ready = true
	if m.RunOnce(context.Background(), true); ran != 1 {
		t.Fatal("does not start again")
	}
}

func TestOnlyOneCycleRunsAndTheLoopStops(t *testing.T) {
	f, _ := newFile(t, "")
	var now, most, runs atomic.Int32
	m := &Monitor{File: f, Checks: []Check{{Name: "x", Every: time.Minute, Run: func(context.Context, *State) ([]Alert, error) {
		if n := now.Add(1); n > most.Load() {
			most.Store(n)
		}
		time.Sleep(5 * time.Millisecond)
		now.Add(-1)
		runs.Add(1)
		return nil, nil
	}}}}
	done := make(chan struct{})
	ctx, stop := context.WithCancel(context.Background())
	for i := 0; i < 8; i++ {
		go func() { m.RunOnce(ctx, true); done <- struct{}{} }()
	}
	for i := 0; i < 8; i++ {
		<-done
	}
	if most.Load() != 1 || runs.Load() != 8 {
		t.Fatalf("%d at once, %d runs", most.Load(), runs.Load())
	}
	go func() { (&Owner{Dir: t.TempDir(), Monitor: m}).Run(ctx); close(done) }()
	stop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop goes on")
	}
}

func TestLargeStatesStayFast(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"routes": {`)
	for i := 0; i < 20000; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `"r%d@file": {"state": "up", "fails": 0}`, i)
	}
	b.WriteString("}}")
	f, _ := newFile(t, b.String())
	start := time.Now()
	s := f.Read()
	s.Section("routes").MigrateHostKeys()
	s.Section("routes").Prune(map[string]bool{"host": true})
	f.Write(s)
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("%s for 20,000 routes", d)
	}
	if n := len(s.Section("routes").Keys()); n != 20000 {
		t.Fatalf("%d", n)
	}
}

func TestNothingDueLeavesTheFileAlone(t *testing.T) {
	src := `{ "due":{"x":  1766100000} }`
	f, _ := newFile(t, src)
	m := &Monitor{File: f, Now: func() time.Time { return time.Unix(1766100030, 0) }, Checks: []Check{{Name: "x", Every: time.Minute, Run: func(context.Context, *State) ([]Alert, error) {
		t.Error("runs early")
		return nil, nil
	}}}}
	if m.RunOnce(context.Background(), false); text(t, f) != src {
		t.Fatalf("%s", text(t, f))
	}
}
