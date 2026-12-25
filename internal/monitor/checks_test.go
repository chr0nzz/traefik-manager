package monitor

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/crowdsec"
	"github.com/chr0nzz/traefik-manager/internal/dashboard"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/geoip"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/providers"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/version/versiontest"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const checkKey = "H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E="

type scripted struct {
	Status  int
	Body    string
	Headers map[string]string
	fail    error
	wait    chan struct{}
}

func (a *scripted) UnmarshalJSON(b []byte) error {
	var word string
	if json.Unmarshal(b, &word) == nil {
		a.fail = syscall.ECONNREFUSED
		if word == "timeout" {
			a.fail = errors.New("net/http: timeout awaiting response headers")
		}
		return nil
	}
	type plain scripted
	return json.Unmarshal(b, (*plain)(a))
}

type scriptedWeb struct {
	mu      sync.Mutex
	answers map[string]scripted
	sent    []*reach.Request
	stream  func(url string) (int, []byte)
}

func (w *scriptedWeb) Get(context.Context, string) (*reach.Response, error) {
	return nil, errors.New("not used")
}

func (w *scriptedWeb) Send(ctx context.Context, r *reach.Request) (*reach.Response, error) {
	w.mu.Lock()
	w.sent = append(w.sent, r)
	a, ok := w.answers[r.URL]
	if !ok {
		path, _, _ := strings.Cut(r.URL, "?")
		a, ok = w.answers[path]
	}
	w.mu.Unlock()
	if !ok {
		return nil, syscall.ECONNREFUSED
	}
	if a.wait != nil {
		select {
		case <-a.wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if a.fail != nil {
		return nil, a.fail
	}
	h := http.Header{"Content-Type": {"application/json"}}
	for k, v := range a.Headers {
		h.Set(k, v)
	}
	resp := &reach.Response{Status: a.Status, Header: h, Location: h.Get("Location"), URL: r.URL}
	if !r.NoBody {
		resp.Body = []byte(a.Body)
	}
	if r.MaxBody > 0 && int64(len(resp.Body)) > r.MaxBody {
		return nil, reach.ErrTooLarge
	}
	return resp, nil
}

func (w *scriptedWeb) Stream(_ context.Context, r *reach.Request, read func(*reach.Response, io.Reader) error) error {
	status, body := w.stream(r.URL)
	return read(&reach.Response{Status: status}, bytes.NewReader(body))
}

func (w *scriptedWeb) asked(part string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, r := range w.sent {
		if strings.Contains(r.URL, part) {
			n++
		}
	}
	return n
}

type bench struct {
	*Checks
	m      *Monitor
	web    *scriptedWeb
	dir    string
	raised []Alert
	logs   bytes.Buffer
	now    time.Time
}

func newBench(t *testing.T, manager, agents, state string) *bench {
	t.Helper()
	b := &bench{dir: t.TempDir(), web: &scriptedWeb{answers: map[string]scripted{}}, now: time.UnixMicro(1797700000123457)}
	path := filepath.Join(b.dir, "manager.yml")
	for name, text := range map[string]string{"manager.yml": manager, "agents.yml": agents, "monitor.json": state} {
		if text != "" {
			if err := os.WriteFile(filepath.Join(b.dir, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	logger := log.New(&b.logs, "", 0)
	secrets := &auth.Secrets{ConfigDir: b.dir, Getenv: func(k string) string {
		if k == "OTP_ENCRYPTION_KEY" {
			return checkKey
		}
		return ""
	}}
	none := func(k string) (string, bool) {
		if k == "ACME_JSON_PATH" {
			return filepath.Join(b.dir, "data", "acme.json"), true
		}
		return "", false
	}
	os.Mkdir(filepath.Join(b.dir, "data"), 0o700)
	store := &settings.Store{Path: path, Env: none, Secrets: secrets}
	fleet := agentstore.Open(path, secrets, nil, logger)
	client := &reach.Client{Getter: b.web}
	now := func() time.Time { return b.now }
	db := filepath.Join(b.dir, "geo.mmdb")
	b.Checks = &Checks{Settings: store, Agents: fleet, Reach: client, Now: now, Info: logger, Warn: logger, Error: logger,
		Storage:  &Storage{Paths: &settings.Paths{Store: store, AppDir: b.dir}, Lookup: none},
		Configs:  func() (configpaths.List, bool) { return configpaths.List{}, true },
		GeoIP:    &geoip.Updater{Reach: client, Path: func() (string, bool) { return db, true }, Now: now},
		Notify:   &notify.Store{Path: filepath.Join(b.dir, "notifications.yml"), Settings: store, Now: now, Warn: logger, Async: func(f func()) { f() }},
		Releases: &dashboard.Releases{Reach: client, Now: now},
		LAPI:     &crowdsec.Client{Reach: client, Store: crowdsec.Files{Dir: b.dir}, Now: now},
		Tabs:     &providers.Tabs{Settings: store, Agents: fleet},
	}
	b.m = &Monitor{File: &File{Path: filepath.Join(b.dir, "monitor.json"), Warn: logger, Now: now}, Checks: b.List(), Ready: b.Ready,
		Raise: func(a Alert) { b.raised = append(b.raised, a) }, Now: now, Warn: logger, Error: logger}
	return b
}

func (b *bench) only(names ...string) *bench {
	var keep []Check
	for _, name := range names {
		for _, c := range b.List() {
			if c.Name == name {
				keep = append(keep, c)
			}
		}
	}
	if b.m.Checks = keep; len(keep) != len(names) {
		panic("no such check")
	}
	return b
}

func (b *bench) run() []string {
	b.raised = nil
	b.m.RunOnce(context.Background(), true)
	return b.texts()
}

func (b *bench) texts() []string {
	out := []string{}
	for _, a := range b.raised {
		out = append(out, a.Type+" "+a.Category+" "+a.Message.Text)
	}
	return out
}

func (b *bench) state() string {
	raw, _ := os.ReadFile(b.m.File.Path)
	return string(raw)
}

func plainSender(client *http.Client) *notify.Sender { return &notify.Sender{Client: client} }

type scriptedRoutes struct {
	Sources []struct {
		ID, Name              string
		Apps, Services, Links json.RawMessage
	}
	Probes  map[string]json.RawMessage
	Servers map[string]string
	Refused []string
	t       *testing.T
}

func (r *scriptedRoutes) source(_ context.Context, a *server, own string) (routeSource, bool) {
	id := HostServer
	if a != nil {
		id = a.id
	}
	for _, s := range r.Sources {
		if s.ID != id {
			continue
		}
		apps, err := routes.FromJSON(rawValue(r.t, s.Apps))
		if err != nil {
			r.t.Fatal(err)
		}
		links, _ := rawValue(r.t, s.Links).(yamlrt.Map)
		if a != nil {
			own = ""
		}
		return routeSource{id: s.ID, name: s.Name, rows: rowsOf(apps.([]any), own, links), health: healthOf(rawValue(r.t, s.Services)), complete: true}, true
	}
	return routeSource{}, false
}

func (r *scriptedRoutes) allowed(_ context.Context, address string) reach.Target {
	if slices.Contains(r.Refused, address) {
		return reach.Refused
	}
	return reach.Allowed
}

func (r *scriptedRoutes) server(_ context.Context, address string) string { return r.Servers[address] }

func (r *scriptedRoutes) route(_ context.Context, address, fallback string, proxyOnly bool) map[string]any {
	key := address + "|" + fallback + "|" + map[bool]string{true: "False", false: "True"}[proxyOnly]
	raw, ok := r.Probes[key]
	if !ok {
		r.t.Errorf("v1 does not probe %s", key)
		return map[string]any{}
	}
	out := map[string]any{}
	for _, it := range rawValue(r.t, raw).(yamlrt.Map) {
		out[it.Key] = it.Value
		if spec, isSpec := notify.StoredSpec(it.Value); isSpec {
			out[it.Key] = spec
		}
	}
	return out
}

type checkCase struct {
	Name, Check, Settings, State, After string
	Agents                              []map[string]any
	Answers                             map[string]scripted
	Files                               map[string]string
	Raised                              [][3]json.RawMessage
	Storage                             [][3]string
	Routes                              *scriptedRoutes
	Age                                 *float64
	Download                            *int
}

func rawValue(t *testing.T, raw []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	v, err := flaskjson.DecodeValue(dec)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func usableDatabase(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "geoip", "testdata", "databases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]struct{ File []byte }
	if err := json.Unmarshal(raw, &all); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	zw.Write(all["tiny"].File)
	zw.Close()
	return out.Bytes()
}

func TestChecksMatchV1(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "checks.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Now   float64
		Cases []checkCase
	}
	recorded, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	recorded = bytes.ReplaceAll(versiontest.Ours(recorded), []byte("3.4.0-rc.2"), []byte("3.4.0"))
	if err := json.Unmarshal(recorded, &v); err != nil {
		t.Fatal(err)
	}
	db := usableDatabase(t)
	counts, raised := map[string]int{}, 0
	for _, c := range v.Cases {
		counts[c.Check]++
		agents := ""
		if len(c.Agents) > 0 {
			raw, _ := json.Marshal(map[string]any{"agents": c.Agents})
			agents = string(raw)
		}
		b := newBench(t, c.Settings, agents, c.State).only(c.Check)
		b.now = time.UnixMicro(int64(v.Now * 1e6))
		b.web.answers = c.Answers
		for name, text := range c.Files {
			os.WriteFile(filepath.Join(b.dir, name), []byte(strings.ReplaceAll(text, "DIR", b.dir)), 0o600)
		}
		if c.Check == "certs" {
			b.Configs = func() (configpaths.List, bool) {
				return configpaths.List{Paths: []string{filepath.Join(b.dir, "dynamic.yml")}}, true
			}
		}
		b.probe = func() ([]Problem, error) {
			var out []Problem
			for _, s := range c.Storage {
				out = append(out, Problem{s[0], s[1], s[2]})
			}
			return out, nil
		}
		if c.Routes != nil {
			c.Routes.t = t
			b.prober = c.Routes
			b.sources = func(ctx context.Context, a *server) (routeSource, bool) {
				return c.Routes.source(ctx, a, ownHost(b.Checks.cycle().settings))
			}
		}
		if c.Check == "geoip" {
			path, _ := b.GeoIP.Path()
			if c.Age != nil {
				os.WriteFile(path, []byte("old"), 0o600)
				at := b.now.Add(-time.Duration(*c.Age * 1e9))
				os.Chtimes(path, at, at)
			}
			b.web.stream = func(string) (int, []byte) {
				if c.Download != nil {
					return *c.Download, nil
				}
				return 200, db
			}
		}
		b.run()
		if got := b.state(); got != c.After {
			t.Errorf("%s: state\n got %s\nwant %s\nfrom %s", c.Name, got, c.After, c.State)
			continue
		}
		got, want := []string{}, []string{}
		for _, a := range b.raised {
			got = append(got, a.Type+" "+a.Category+" "+notify.PyJSONDump(notify.SpecValue(a.Message.Spec)))
		}
		for _, r := range c.Raised {
			spec := strings.ReplaceAll(notify.PyJSONDump(rawValue(t, r[1])), `"MONTH"`, strconv.Quote("2026-12"))
			var kind, category string
			json.Unmarshal(r[0], &kind)
			json.Unmarshal(r[2], &category)
			want = append(want, kind+" "+category+" "+spec)
		}
		raised += len(got)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: raised\n got %s\nwant %s", c.Name, strings.Join(got, "\n     "), strings.Join(want, "\n     "))
		}
	}
	if counts["traefik"] != 500 || counts["updates"] != 500 || counts["storage"] != 200 || counts["geoip"] != 120 || counts["agents"] != 300 || counts["certs"] != 400 || counts["crowdsec_agents"] != 400 || counts["agent_events"] != 600 || counts["routes"] != 900 || raised < 4800 {
		t.Fatalf("vectors missing: %v, %d raised", counts, raised)
	}
}
