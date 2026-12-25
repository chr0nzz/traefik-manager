package monitor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func v1Python(t *testing.T) string {
	t.Helper()
	set := os.Getenv("TM_PYTHON")
	for _, c := range []string{set, filepath.Join(os.Getenv("HOME"), ".venvs", "traefik-manager", "bin", "python"), "python3"} {
		if c == "" {
			continue
		}
		if p, err := exec.LookPath(c); err == nil && exec.Command(p, "-c", "import ruamel.yaml, flask_babel, requests").Run() == nil {
			return p
		}
		if c == set {
			t.Fatalf("TM_PYTHON=%s cannot run v1", set)
		}
	}
	t.Skip("no Python with the v1 requirements (set TM_PYTHON)")
	return ""
}

func TestOwnerProcess(t *testing.T) {
	dir, mode, _ := strings.Cut(os.Getenv("TM_OWNER_HELPER"), "|")
	if dir == "" {
		t.Skip("helper")
	}
	file := &File{Path: filepath.Join(dir, "monitor.json")}
	if mode == "write" {
		s := &State{}
		big := s.Section("routes")
		for i := range 40_000 {
			big.m(fmt.Sprintf("r%d@file", i))
		}
		for n := 0; ; n++ {
			s.Section("count").Set("n", int64(n))
			file.Write(s)
			if n == 0 {
				fmt.Println("ready")
			}
		}
	}
	out, err := os.OpenFile(filepath.Join(dir, "cycles.log"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	note := func(what string) { fmt.Fprintf(out, "go %d %s\n", os.Getpid(), what) }
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	o := &Owner{Dir: dir, Every: 4 * time.Millisecond, Info: log.New(io.Discard, "", 0), Monitor: &Monitor{File: file, Checks: []Check{{Name: "count", Run: func(_ context.Context, s *State) ([]Alert, error) {
		note("begin")
		c := s.Section("count")
		v, _ := c.Get("n")
		n, _ := number(v)
		c.Set("n", int64(n)+1)
		time.Sleep(3 * time.Millisecond)
		note("end")
		return nil, nil
	}}}}}
	if o.Take() {
		note("owns")
	} else {
		note("waits")
	}
	o.Run(ctx)
	note("released")
	o.Release()
}

func (c *Section) m(key string) {
	c.store(append(c.items(), yamlrt.Item{Key: key, Value: yamlrt.Map{{Key: "state", Value: "up"}, {Key: "fails", Value: int64(0)}}}))
}

type folder struct {
	t   *testing.T
	dir string
	py  string
}

func (f folder) start(kind string, more ...string) *exec.Cmd {
	f.t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestOwnerProcess$")
	cmd.Env = append(os.Environ(), "TM_OWNER_HELPER="+f.dir+"|"+strings.Join(more, ""))
	if kind == "v1" {
		cmd = exec.Command(f.py, "-I", filepath.Join("testdata", "owner_v1.py"))
		cmd.Env = f.v1Env()
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		f.t.Fatal(err)
	}
	return cmd
}

func (f folder) v1Env(more ...string) []string {
	return append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + f.dir, "SETTINGS_PATH=" + filepath.Join(f.dir, "manager.yml"), "CONFIG_PATHS=" + filepath.Join(f.dir, "dynamic.yml"),
		"BACKUP_DIR=" + filepath.Join(f.dir, "backups"), "ACME_JSON_PATH=" + filepath.Join(f.dir, "data", "acme.json"), "OTP_ENCRYPTION_KEY=" + checkKey, "GIT_CONFIG_GLOBAL=" + filepath.Join(f.dir, "gitconfig"), "NO_PROXY=*"}, more...)
}

func (f folder) lines() []string {
	raw, _ := os.ReadFile(filepath.Join(f.dir, "cycles.log"))
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

func (f folder) wait(cmd *exec.Cmd, kind string, what ...string) string {
	f.t.Helper()
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		for _, w := range what {
			if slices.Contains(f.lines(), fmt.Sprintf("%s %d %s", kind, cmd.Process.Pid, w)) {
				return w
			}
		}
	}
	f.t.Fatalf("%s never says %v:\n%s", kind, what, strings.Join(f.lines(), "\n"))
	return ""
}

func (f folder) end(cmd *exec.Cmd, sig syscall.Signal) {
	if sig == syscall.SIGKILL {
		out, _ := os.OpenFile(filepath.Join(f.dir, "cycles.log"), os.O_WRONLY|os.O_APPEND, 0o644)
		fmt.Fprintf(out, "x %d killing\n", cmd.Process.Pid)
		out.Close()
	}
	cmd.Process.Signal(sig)
	cmd.Wait()
}

func (f folder) count() float64 {
	f.t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.dir, "monitor.json"))
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	var s struct{ Count struct{ N float64 } }
	if err := json.Unmarshal(raw, &s); err != nil {
		f.t.Errorf("the state does not parse: %v\n%.300s", err, raw)
	}
	return s.Count.N
}

func overlap(lines []string) string {
	busy, owner, dying := "", "", ""
	for i, l := range lines {
		part := strings.Fields(l)
		if len(part) != 3 {
			continue
		}
		switch pid := part[1]; part[2] {
		case "begin":
			if owner == dying && pid != dying {
				busy, owner = "", ""
			}
			if busy != "" {
				return fmt.Sprintf("line %d: %s begins while %s is busy", i, l, busy)
			}
			if owner != "" && owner != pid {
				return fmt.Sprintf("line %d: %s begins while %s owns the monitor", i, l, owner)
			}
			busy, owner = pid, pid
		case "end":
			busy = ""
		case "killing":
			dying = pid
		case "released":
			if busy == pid {
				return fmt.Sprintf("line %d: %s while a check runs", i, l)
			}
			if owner == pid {
				owner = ""
			}
		}
	}
	return ""
}

func TestGoAndV1NeverOwnTheMonitorTogether(t *testing.T) {
	const folders, rounds = 10, 10
	py := v1Python(t)
	var wg sync.WaitGroup
	for n := range folders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f := folder{t, t.TempDir(), py}
			stop, reads := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(reads)
				for {
					select {
					case <-stop:
						return
					case <-time.After(time.Millisecond):
						f.count()
					}
				}
			}()
			before := 0.0
			for round := range rounds {
				kinds := []string{"go", "v1"}
				if (n+round)%2 == 1 {
					kinds = []string{"v1", "go"}
				}
				first := f.start(kinds[0])
				if f.wait(first, kinds[0], "owns", "waits") != "owns" {
					t.Errorf("%s does not get a free lock", kinds[0])
				}
				f.wait(first, kinds[0], "end")
				second := f.start(kinds[1])
				if f.wait(second, kinds[1], "owns", "waits") == "owns" {
					t.Errorf("%s takes the lock of a running %s", kinds[1], kinds[0])
				}
				time.Sleep(time.Duration(rand.Intn(20)) * time.Millisecond)
				f.end(first, []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL}[round/2%2])
				if kinds[1] == "go" {
					f.wait(second, "go", "end")
				}
				f.end(second, syscall.SIGTERM)
				if after := f.count(); after <= before {
					t.Errorf("round %d: %v cycles counted after %v", round, after, before)
				} else {
					before = after
				}
			}
			close(stop)
			<-reads
			if bad := overlap(f.lines()); bad != "" {
				t.Errorf("folder %d: %s", n, bad)
			}
		}()
	}
	wg.Wait()
}

func TestAKillDuringAWriteLeavesAWholeState(t *testing.T) {
	f := folder{t: t, dir: t.TempDir()}
	for i := range 25 {
		cmd := exec.Command(os.Args[0], "-test.run=^TestOwnerProcess$")
		cmd.Env = append(os.Environ(), "TM_OWNER_HELPER="+f.dir+"|write")
		out, _ := cmd.StdoutPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		bufio.NewReader(out).ReadString('\n')
		for end := time.Now().Add(time.Duration(15+rand.Intn(40)) * time.Millisecond); time.Now().Before(end); {
			if raw, err := os.ReadFile(filepath.Join(f.dir, "monitor.json")); err != nil || !json.Valid(raw) {
				t.Errorf("read %d bytes that do not parse during a write: %v", len(raw), err)
				break
			}
		}
		cmd.Process.Kill()
		cmd.Wait()
		raw, err := os.ReadFile(filepath.Join(f.dir, "monitor.json"))
		if err != nil {
			t.Fatal(err)
		}
		if !json.Valid(raw) {
			t.Fatalf("kill %d left %d bytes that do not parse", i, len(raw))
		}
	}
}

func heldLock(t *testing.T, dir string) *os.File {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, LockName), os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	return f
}

func newOwner(dir string, ran func()) (*Owner, *bytes.Buffer) {
	var logs bytes.Buffer
	l := log.New(&logs, "", 0)
	return &Owner{Dir: dir, Every: time.Millisecond, Info: l, Warn: l, Monitor: &Monitor{File: &File{Path: filepath.Join(dir, "monitor.json")}, Checks: []Check{{Name: "x", Run: func(context.Context, *State) ([]Alert, error) {
		ran()
		return nil, nil
	}}}}}, &logs
}

func TestAWaitingOwnerWritesNothingAndTakesOver(t *testing.T) {
	dir := t.TempDir()
	other := heldLock(t, dir)
	ran := make(chan struct{}, 1000)
	o, logs := newOwner(dir, func() { ran <- struct{}{} })
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { o.Run(ctx); close(done) }()
	time.Sleep(60 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, "monitor.json")); err == nil || len(ran) > 0 {
		t.Error("wrote or checked without the lock")
	}
	other.Close()
	select {
	case <-ran:
	case <-time.After(10 * time.Second):
		t.Error("never takes over")
	}
	stop()
	<-done
	if n := strings.Count(logs.String(), "Another Traefik Manager"); n != 1 {
		t.Errorf("%d log lines while waiting\n%s", n, logs)
	}
	if again, _ := os.OpenFile(filepath.Join(dir, LockName), os.O_RDWR, 0); syscall.Flock(int(again.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
		t.Error("the lock is free before Release")
	}
	o.Release()
	heldLock(t, dir).Close()
}

func TestALockThatCannotBeMadeIsToldOnce(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, LockName), 0o755)
	o, logs := newOwner(dir, func() { t.Error("checked without a lock") })
	ctx, stop := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer stop()
	o.Run(ctx)
	if strings.Count(logs.String(), "do not run") != 1 || strings.Count(logs.String(), "\n") != 1 {
		t.Errorf("%s", logs)
	}
}

func TestChildrenDoNotKeepTheLock(t *testing.T) {
	dir := t.TempDir()
	o, _ := newOwner(dir, func() {})
	if !o.Take() {
		t.Fatal("no lock")
	}
	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { child.Process.Kill(); child.Wait() }()
	o.Release()
	heldLock(t, dir).Close()
}

type world struct {
	mu   sync.Mutex
	step int
}

func (w *world) at() int { w.mu.Lock(); defer w.mu.Unlock(); return w.step }

func (w *world) set(n int) { w.mu.Lock(); w.step = n; w.mu.Unlock() }

const worldStart = 1797700000

func (w *world) ServeHTTP(out http.ResponseWriter, r *http.Request) {
	step := w.at()
	out.Header().Set("Content-Type", "application/json")
	say := func(v any) { json.NewEncoder(out).Encode(v) }
	traefikDown, agentDown := step >= 2 && step < 5 || step == 9, step >= 3 && step < 7
	agent := strings.HasPrefix(r.URL.Path, "/a1")
	if agent && agentDown || !agent && traefikDown {
		out.WriteHeader(500)
		return
	}
	switch path := strings.TrimPrefix(r.URL.Path, "/a1"); path {
	case "/health":
		say(map[string]any{"ok": true, "version": "1.17.0"})
	case "/api/traefik/version":
		say(map[string]any{"Version": "3.8.3"})
	case "/api/overview", "/api/traefik/overview":
		providers := []any{"File"}
		if step >= 8 {
			providers = append(providers, "Docker")
		}
		say(map[string]any{"providers": providers, "http": map[string]any{}})
	case "/api/traefik/certs":
		say(map[string]any{"certs": []any{map[string]any{"resolver": "le", "main": "a.test", "not_after": time.Unix(worldStart+10*86400, 0).UTC().Format("2006-01-02T15:04:05Z")}}})
	case "/api/crowdsec/alerts":
		list := []any{}
		for id := 1; id <= 1+step/2; id++ {
			list = append(list, map[string]any{"id": id, "scenario": fmt.Sprintf("own/scenario-%d", id), "events_count": 3, "source": map[string]any{"ip": "192.0.2." + strconv.Itoa(id)}, "created_at": "2026-12-19T00:00:00Z", "decisions": []any{map[string]any{"id": 1}}})
		}
		say(list)
	case "/api/events":
		list := []any{}
		since, _ := strconv.Atoi(r.URL.Query().Get("since"))
		for id := since + 1; id <= step/3; id++ {
			list = append(list, map[string]any{"id": id, "kind": "git", "message": fmt.Sprintf("push %d failed", id)})
		}
		say(map[string]any{"events": list, "latest": step / 3, "boot": "b1"})
	default:
		out.WriteHeader(404)
	}
}

type owners struct {
	t     *testing.T
	b     *bench
	in    io.Writer
	out   *bufio.Reader
	world *world
}

var sharedChecks = []string{"agents", "certs", "traefik", "crowdsec_agents", "storage", "agent_events"}

func newOwners(t *testing.T, py string) *owners {
	t.Helper()
	w := &world{}
	srv := httptest.NewServer(w)
	t.Cleanup(srv.Close)
	agents := `{"agents": [{"id": "a1", "name": "edge", "url": "` + srv.URL + `/a1", "api_key": "k"}]}`
	b := newBench(t, "domains: [example.com]\ntraefik_api_url: "+srv.URL+"\n", agents, "")
	b.Checks.Reach = &reach.Client{Getter: &reach.HTTPGetter{Client: reach.NewHTTPClient(func(string) string { return "" })}}
	env := map[string]string{"BACKUP_DIR": filepath.Join(b.dir, "backups"), "ACME_JSON_PATH": filepath.Join(b.dir, "data", "acme.json")}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	b.Settings.Env, b.Storage.Lookup = lookup, lookup
	b.only(sharedChecks...)
	f := folder{t: t, dir: b.dir, py: py}
	cmd := exec.Command(py, "-I", filepath.Join("testdata", "owner_v1.py"))
	cmd.Env = f.v1Env("TM_CHECKS=" + strings.Join(sharedChecks, ","))
	cmd.Stderr = os.Stderr
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); cmd.Wait() })
	o := &owners{t: t, b: b, in: in, out: bufio.NewReader(out), world: w}
	o.line()
	return o
}

func (o *owners) line() string {
	o.t.Helper()
	text, err := o.out.ReadString('\n')
	if err != nil {
		o.t.Fatal(err)
	}
	return text
}

func (o *owners) cycle(kind string, at time.Time) []string {
	o.t.Helper()
	if kind == "go" {
		o.b.now, o.b.raised = at, nil
		o.b.m.RunOnce(context.Background(), false)
		return o.b.texts()
	}
	fmt.Fprintf(o.in, "%d\n", at.Unix())
	var raised []string
	if err := json.Unmarshal([]byte(o.line()), &raised); err != nil {
		o.t.Fatal(err)
	}
	return raised
}

func TestChangingOwnersSendsEverythingOnce(t *testing.T) {
	py := v1Python(t)
	told := map[string][]string{}
	for name, order := range map[string]string{"only v1": "v", "only go": "g", "upgrade": "vvvvvvvvggggggggggggggggggggggggg", "upgrade and back": "vgvg", "rollback": "ggggggggggggvvvvvvvvvvvvvvvvvvvvvvvv", "odd turns": "vvggvggg"} {
		o := newOwners(t, py)
		for i := range 48 {
			o.world.set(i / 4)
			kind := map[byte]string{'v': "v1", 'g': "go"}[order[i%len(order)]]
			if len(order) > 20 && i >= len(order) {
				kind = map[byte]string{'v': "v1", 'g': "go"}[order[len(order)-1]]
			}
			at := time.Unix(worldStart, 0).Add(time.Duration(i) * 61 * time.Second)
			told[name] = append(told[name], o.cycle(kind, at)...)
			if again := o.cycle(map[string]string{"v1": "go", "go": "v1"}[kind], at.Add(time.Second)); len(again) != 0 {
				t.Errorf("%s, cycle %d: the other owner a second later tells %q", name, i, again)
			}
		}
		slices.Sort(told[name])
	}
	want := told["only v1"]
	if len(want) < 12 {
		t.Fatalf("the world says too little: %q", want)
	}
	for name, got := range told {
		if !slices.Equal(got, want) {
			t.Errorf("%s\n got %q\nwant %q", name, got, want)
		}
	}
}

func TestV1ReadsEverythingGoAdds(t *testing.T) {
	o := newOwners(t, v1Python(t))
	o.cycle("go", time.Unix(worldStart, 0))
	extra := `{"certs": {"host|le:x": {"not_after": "2027-01-05T00:00:00Z", "fired": [14], "also": [{"not_after": "2027-01-06T00:00:00Z", "fired": [14]}]}}, "crowdsec": {"host|local": {"last_id": 9}, "a1|lapi": {"up": true, "last_id": 1}}, "own": {"kept": [1, 2]}, "due": {}}`
	os.WriteFile(o.b.m.File.Path, []byte(extra), 0o600)
	o.cycle("v1", time.Unix(worldStart+5, 0))
	if s := o.b.state(); !strings.Contains(s, `"kept": [1, 2]`) || !strings.Contains(s, `"a1|lapi"`) {
		t.Errorf("%s", s)
	}
	if again := o.cycle("go", time.Unix(worldStart+400, 0)); len(again) != 0 {
		t.Errorf("told again after a rollback: %q", again)
	}
}
