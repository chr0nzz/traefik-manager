package crowdsec

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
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

type v1 struct {
	in  io.WriteCloser
	out *bufio.Reader
}

type v1Answer struct {
	IDs   []int  `json:"ids"`
	Mode  string `json:"mode"`
	Error string `json:"error"`
}

func startV1(t *testing.T, dir, address string) *v1 {
	t.Helper()
	cmd := exec.Command(v1Python(t), "-I", filepath.Join("testdata", "share_v1.py"))
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "SETTINGS_PATH=" + filepath.Join(dir, "manager.yml"),
		"CONFIG_PATHS=" + filepath.Join(dir, "dynamic.yml"), "BACKUP_DIR=" + filepath.Join(dir, "backups"), "STATIC_CONFIG_PATH=",
		"GIT_CONFIG_GLOBAL=" + filepath.Join(dir, "gitconfig"), "CROWDSEC_LAPI_URL=" + address, "CROWDSEC_API_KEY=k", "NO_PROXY=*"}
	in, _ := cmd.StdinPipe()
	pipe, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); cmd.Wait() })
	p := &v1{in: in, out: bufio.NewReader(pipe)}
	for {
		line, err := p.out.ReadString('\n')
		if err != nil {
			t.Fatal("v1 did not start")
		}
		if strings.HasPrefix(line, "ready ") {
			return p
		}
	}
}

func (p *v1) ask(t *testing.T, what string) v1Answer {
	t.Helper()
	fmt.Fprintln(p.in, what)
	for {
		line, err := p.out.ReadString('\n')
		if err != nil {
			t.Error("v1 stopped")
			return v1Answer{}
		}
		var a v1Answer
		if strings.HasPrefix(line, "{") && json.Unmarshal([]byte(line), &a) == nil {
			return a
		}
	}
}

type streamLAPI struct {
	mu      sync.Mutex
	all     map[int]bool
	pending []int
	gone    []int
	polls   []string
	next    int
}

func (s *streamLAPI) serve(w http.ResponseWriter, r *http.Request, _ int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	uri := r.URL.RequestURI()
	s.polls = append(s.polls, uri)
	row := func(id int) map[string]any {
		return map[string]any{"id": id, "value": fmt.Sprintf("192.0.2.%d", id), "duration": "4h", "type": "ban"}
	}
	news := []any{}
	if strings.HasPrefix(uri, "/v1/alerts") {
		for id := range s.all {
			news = append(news, row(id))
		}
		json.NewEncoder(w).Encode(news)
		return
	}
	deleted := []any{}
	if strings.Contains(uri, "startup=true") {
		for id := range s.all {
			news = append(news, row(id))
		}
	} else {
		for _, id := range s.pending {
			news = append(news, row(id))
		}
		for _, id := range s.gone {
			deleted = append(deleted, row(id))
		}
	}
	s.pending, s.gone = nil, nil
	json.NewEncoder(w).Encode(map[string]any{"new": news, "deleted": deleted})
}

func (s *streamLAPI) add() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	s.all[s.next] = true
	s.pending = append(s.pending, s.next)
}

func (s *streamLAPI) drop(id int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.all, id)
	s.gone = append(s.gone, id)
}

func (s *streamLAPI) want() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sortedIDs(s.all)
}

func (s *streamLAPI) polled() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.polls)
}

func sortedIDs(m map[int]bool) string {
	var out []int
	for id := range m {
		out = append(out, id)
	}
	sort.Ints(out)
	return fmt.Sprint(out)
}

func goIDs(rows []any) string {
	m := map[int]bool{}
	for _, d := range rows {
		m[int(get(d, "id").(int64))] = true
	}
	return sortedIDs(m)
}

func TestGoAndV1ShareTheCaches(t *testing.T) {
	s := &streamLAPI{all: map[int]bool{}}
	for range 3 {
		s.add()
	}
	l := newLAPI(t, s.serve)
	r := newRig(t)
	py := startV1(t, r.dir, l.URL)
	cfg := Config{URL: l.URL, Key: "k", AlertLimit: 500, Fresh: 5 * time.Second}
	fromGo := func(what string) string {
		t.Helper()
		q := r.ask(cfg)
		rows, _, err := q.Decisions(false)
		if what == "alerts" {
			rows, _, err = q.Alerts(false)
		}
		if err != nil {
			t.Fatal(err)
		}
		return goIDs(rows)
	}
	for _, what := range []string{"decisions", "alerts"} {
		if got := fromGo(what); got != s.want() {
			t.Fatalf("Go %s: %s, want %s", what, got, s.want())
		}
		before := s.polled()
		a := py.ask(t, what)
		if a.Mode != "cache" || fmt.Sprint(a.IDs) != s.want() || s.polled() != before {
			t.Errorf("v1 does not use Go's %s: %+v, %d polls", what, a, s.polled()-before)
		}
	}
	py.ask(t, "reset")
	if left := names(t, r.dir, ".json"); len(left) != 0 {
		t.Errorf("v1 reset left %v", left)
	}
	s.add()
	for _, what := range []string{"decisions", "alerts"} {
		if a := py.ask(t, what); a.Mode != "full" || fmt.Sprint(a.IDs) != s.want() {
			t.Fatalf("v1 %s: %+v", what, a)
		}
		before := s.polled()
		q := r.ask(cfg)
		rows, _, err := q.Decisions(false)
		if what == "alerts" {
			rows, _, err = q.Alerts(false)
		}
		if err != nil || goIDs(rows) != s.want() || s.polled() != before {
			t.Errorf("Go does not use v1's %s: %s %v, %d polls", what, goIDs(rows), err, s.polled()-before)
		}
	}
}

func TestGoAndV1NeverLoseADelta(t *testing.T) {
	s := &streamLAPI{all: map[int]bool{}}
	s.add()
	l := newLAPI(t, s.serve)
	r := newRig(t)
	py := startV1(t, r.dir, l.URL)
	cfg := Config{URL: l.URL, Key: "k"}
	r.ask(cfg).Decisions(false)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	loop := func(f func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					f()
				}
			}
		}()
	}
	loop(func() { py.ask(t, "decisions") })
	for range 3 {
		q := r.ask(cfg)
		loop(func() { q.Decisions(false) })
	}
	for i := range 80 {
		s.add()
		if i%3 == 0 {
			s.drop(i/3 + 1)
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(stop)
	wg.Wait()
	rows, _, err := r.ask(cfg).Decisions(false)
	if err != nil || goIDs(rows) != s.want() {
		t.Errorf("Go %s\nLAPI %s (%v)", goIDs(rows), s.want(), err)
	}
	full := 0
	for _, p := range s.polls {
		if strings.Contains(p, "startup") {
			full++
		}
	}
	if full != 1 {
		t.Errorf("%d full syncs of %d polls, want 1", full, len(s.polls))
	}
}
