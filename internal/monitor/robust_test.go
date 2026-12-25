package monitor

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/reach"
)

const (
	plainSettings = "domains: [example.com]\n"
	hostOverview  = "http://traefik:8080/api/overview"
)

func fleetOf(ids ...string) string {
	var rows []string
	for _, id := range ids {
		rows = append(rows, fmt.Sprintf(`{"id": "%s", "name": "%s", "url": "http://%s:8090", "api_key": "secret-%s"}`, id, strings.ToUpper(id), id, id))
	}
	return `{"agents": [` + strings.Join(rows, ",") + `]}`
}

func good(body string) scripted { return scripted{Status: 200, Body: body} }

func (b *bench) alive(ids ...string) {
	b.web.answers[hostOverview] = good(`{"providers": []}`)
	for _, id := range ids {
		b.web.answers["http://"+id+":8090/health"] = good(`{"ok": true}`)
		b.web.answers["http://"+id+":8090/api/traefik/version"] = good(`{"Version": "3.1.0"}`)
		b.web.answers["http://"+id+":8090/api/traefik/overview"] = good(`{"providers": []}`)
	}
}

func same(t *testing.T, what string, got, want []string) {
	t.Helper()
	if len(got) != len(want) || len(got) > 0 && !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

func TestAHostileOverviewDoesNotHideTheOthers(t *testing.T) {
	b := newBench(t, plainSettings, fleetOf("a1", "a2", "a3", "a4"), `{"traefik": {"a4|up": true}}`).only("traefik")
	b.alive("a1", "a2", "a3", "a4")
	b.web.answers["http://a1:8090/api/traefik/overview"] = good(`{"providers": 5}`)
	b.web.answers["http://a2:8090/api/traefik/overview"] = good("[" + strings.Repeat("[],", maxValues) + "1]")
	b.web.answers["http://a3:8090/api/traefik/overview"] = good(`{"x": "` + strings.Repeat("a", maxOverview) + `"}`)
	b.web.answers["http://a4:8090/api/traefik/overview"] = scripted{Status: 502}
	same(t, "raised", b.run(), []string{"error traefik A2: Traefik API is unreachable", "error traefik A3: Traefik API is unreachable", "error traefik A4: Traefik API is unreachable"})
	if got := b.state(); !strings.Contains(got, `"traefik": {"a4|up": false, "host|up": true, "a1|up": true, "a2|up": false, "a3|up": false}`) {
		t.Fatalf("%s", got)
	}
	same(t, "a second time", b.run(), nil)
}

func TestAnOddHostAnswerStillMeansReachable(t *testing.T) {
	b := newBench(t, plainSettings, "", `{"traefik": {"host|up": true}}`).only("traefik")
	for _, body := range []string{`{"a": NaN}`, `{"a": "\ud800"}`, strings.Repeat("[", 300) + strings.Repeat("]", 300), `{"x": "` + strings.Repeat("a", maxOverview) + `"}`} {
		b.web.answers[hostOverview] = good(body)
		same(t, body[:8], b.run(), nil)
	}
}

func TestASlowAgentHoldsNobodyAndKeepsItsState(t *testing.T) {
	b := newBench(t, plainSettings, fleetOf("a1", "a2"), `{"traefik": {"host|up": true, "a1|up": true, "a2|up": true}}`).only("traefik")
	b.alive("a1", "a2")
	b.web.answers["http://a1:8090/api/traefik/overview"] = scripted{wait: make(chan struct{})}
	b.web.answers["http://a2:8090/api/traefik/overview"] = scripted{Status: 500}
	b.m.Checks[0].Limit = 150 * time.Millisecond
	start := time.Now()
	same(t, "raised", b.run(), []string{"error traefik A2: Traefik API is unreachable"})
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("held for %s", d)
	}
	if got := b.state(); !strings.Contains(got, `{"host|up": true, "a1|up": true, "a2|up": false}`) {
		t.Fatalf("%s", got)
	}
}

func TestAnAgentThatUsedItsTimeIsLeftOut(t *testing.T) {
	old := agentPatience
	agentPatience = 40 * time.Millisecond
	defer func() { agentPatience = old }()
	b := newBench(t, plainSettings, fleetOf("a1", "a2"), `{"traefik": {"a1|up": true, "a2|up": true}}`).only("traefik")
	b.alive("a1", "a2")
	gate := make(chan struct{})
	b.web.answers["http://a1:8090/api/traefik/version"] = scripted{Status: 200, Body: "{}", wait: gate}
	time.AfterFunc(80*time.Millisecond, func() { close(gate) })
	same(t, "raised", b.run(), nil)
	if b.web.asked("a1:8090/api/traefik/overview") != 0 || b.web.asked("a2:8090/api/traefik/overview") != 1 {
		t.Fatal("the slow agent is asked again")
	}
}

func TestDeadAgentsAreAskedAtTheSameTime(t *testing.T) {
	var ids []string
	for i := range 12 {
		ids = append(ids, fmt.Sprintf("d%d", i))
	}
	b := newBench(t, plainSettings, fleetOf(ids...), "").only("traefik")
	b.alive()
	var now, most atomic.Int32
	b.Reach.Getter = getterFunc(func(ctx context.Context, r *reach.Request) (*reach.Response, error) {
		if !strings.Contains(r.URL, ":8090") {
			return b.web.Send(ctx, r)
		}
		n := now.Add(1)
		defer now.Add(-1)
		for old := most.Load(); n > old && !most.CompareAndSwap(old, n); old = most.Load() {
		}
		time.Sleep(20 * time.Millisecond)
		return nil, context.DeadlineExceeded
	})
	if b.run(); most.Load() != agentWorkers {
		t.Fatalf("%d at once", most.Load())
	}
}

type getterFunc func(context.Context, *reach.Request) (*reach.Response, error)

func (f getterFunc) Get(context.Context, string) (*reach.Response, error) { return nil, os.ErrInvalid }
func (f getterFunc) Send(ctx context.Context, r *reach.Request) (*reach.Response, error) {
	return f(ctx, r)
}

func TestAStopIsNotAnOutage(t *testing.T) {
	state := `{"traefik": {"host|up": true, "a1|up": true}, "updates": {}}`
	b := newBench(t, plainSettings, fleetOf("a1"), state).only("traefik", "updates")
	ctx, stop := context.WithCancel(context.Background())
	b.Reach.Getter = getterFunc(func(ctx context.Context, r *reach.Request) (*reach.Response, error) {
		stop()
		<-ctx.Done()
		return nil, ctx.Err()
	})
	if raised := b.m.RunOnce(ctx, true); len(raised) != 0 || strings.Contains(b.state(), "false") {
		t.Fatalf("%v %s", raised, b.state())
	}
}

func TestAnUnreadableAgentsFileKeepsTheirStateAndTheHostGoesOn(t *testing.T) {
	b := newBench(t, plainSettings, `{"agents": [`, `{"traefik": {"host|up": true, "a1|up": false}}`).only("traefik")
	same(t, "raised", b.run(), []string{"error traefik Traefik API is unreachable"})
	if got := b.state(); !strings.Contains(got, `{"host|up": false, "a1|up": false}`) {
		t.Fatalf("%s", got)
	}
	b.run()
	if n := strings.Count(b.logs.String(), "Could not load agents.yml"); n != 1 {
		t.Fatalf("logged %d times: %s", n, b.logs.String())
	}
	os.WriteFile(b.Agents.Path, []byte(fleetOf("a2")), 0o600)
	b.alive("a2")
	b.run()
	if got := b.state(); !strings.Contains(got, `{"host|up": true, "a2|up": true}`) {
		t.Fatalf("a removed agent stays: %s", got)
	}
}

func TestTheAgentKeyGoesOnlyToTheAgent(t *testing.T) {
	stolen := make(chan string, 9)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { stolen <- r.Header.Get("X-Api-Key") }))
	defer other.Close()
	var health, version atomic.Value
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			health.Store(r.Header.Get("X-Api-Key"))
			return
		}
		version.Store(r.Header.Get("X-Api-Key"))
		http.Redirect(w, r, other.URL+"/x?k=1", http.StatusFound)
	}))
	defer agent.Close()
	b := newBench(t, "traefik_api_url: 'http://127.0.0.1:1'\n", strings.ReplaceAll(fleetOf("a1"), "http://a1:8090", agent.URL), "").only("traefik")
	b.Reach.Getter = &reach.HTTPGetter{Client: reach.NewHTTPClient(func(string) string { return "" })}
	for range 3 {
		b.run()
	}
	if health.Load() != "" || version.Load() != "secret-a1" {
		t.Fatalf("health %q, version %q", health.Load(), version.Load())
	}
	if len(stolen) != 0 {
		t.Fatal("the redirect was followed")
	}
	logs := b.logs.String()
	if strings.Contains(logs, "secret-") || strings.Count(logs, "answers with a redirect (HTTP 302)") != 1 {
		t.Fatalf("%s", logs)
	}
}

func TestAnAddressV1ReadsIsAsked(t *testing.T) {
	b := newBench(t, "traefik_api_url: 'http://traefik_proxy:8080'\n", "", "").only("traefik")
	b.web.answers["http://traefik_proxy:8080/api/overview"] = good(`{"providers": ["Docker"]}`)
	same(t, "raised", b.run(), []string{"info config Docker routers found, the Docker tab is now shown"})
}

func TestAReleaseIsToldOnceAndGitHubAskedOnce(t *testing.T) {
	b := newBench(t, plainSettings, fleetOf("a1", "a2"), "").only("updates")
	b.alive("a1", "a2")
	b.web.answers["http://traefik:8080/api/version"] = good(`{"Version": "3.1.0"}`)
	b.web.answers["https://api.github.com/repos/traefik/traefik/releases/latest"] = good(`{"tag_name": "v3.2.0\n` + strings.Repeat("x", 300) + `"}`)
	short := "3.2.0 " + strings.Repeat("x", 58)
	want := []string{"info update Traefik v" + short + " is available - update now", "info update Traefik on A1 v" + short + " is available - update now", "info update Traefik on A2 v" + short + " is available - update now"}
	same(t, "first", b.run(), want)
	same(t, "second", b.run(), nil)
	b.now = b.now.Add(25 * time.Hour)
	same(t, "next day", b.run(), nil)
	if n := b.web.asked("traefik/traefik"); n != 2 {
		t.Fatalf("GitHub was asked %d times", n)
	}
}

func TestTheReleaseAfterACandidateIsTold(t *testing.T) {
	b := newBench(t, plainSettings, fleetOf("a1"), "").only("updates")
	b.alive("a1")
	b.web.answers["http://traefik:8080/api/version"] = good(`{"Version": "3.4.0-rc.2"}`)
	b.web.answers["http://a1:8090/api/traefik/version"] = good(`{"Version": "3.4.0"}`)
	b.web.answers["https://api.github.com/repos/traefik/traefik/releases/latest"] = good(`{"tag_name": "v3.4.0"}`)
	same(t, "the candidate", b.run(), []string{"info update Traefik v3.4.0 is available - update now"})
}

func TestVersionsCompareByNumber(t *testing.T) {
	huge := strings.Repeat("9", 5000)
	for _, c := range []struct {
		a, b string
		want int
	}{{"1.13.0", "1.12.0", 1}, {"1.12.0", "1.12", 0}, {"1.9.1", "1.10.0", -1}, {"v3.4.1", "3.4", 1}, {"03.004", "3.4", 0}, {huge, "3", 1}, {"3.\u0664", "3.0", 0}, {"", "0", 0},
		{"2.0.0", "2.0.0-beta.1", 1}, {"2.0.0-beta.1", "2.0.0", -1}, {"2.0.0-beta.10", "2.0.0-beta.9", 1}, {"2.0.0-beta.1", "1.17.1", 1}, {"1.17.2", "v2.0.0-beta.1", -1}, {"2.0.1", "2.0.0-beta.3", 1}, {"2.0.0-beta.1", "2.0.0-beta.1", 0}} {
		got := compareVersions(c.a, c.b)
		if got > 0 != (c.want > 0) || got < 0 != (c.want < 0) {
			t.Errorf("%.20s and %s: %d", c.a, c.b, got)
		}
	}
}

func TestStorageWithRealFolders(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes everywhere")
	}
	b := newBench(t, plainSettings, "", "").only("storage")
	conf, back := filepath.Join(b.dir, "conf"), filepath.Join(b.dir, "backups")
	os.Mkdir(conf, 0o500)
	defer os.Chmod(conf, 0o700)
	env := map[string]string{"BACKUP_DIR": back, "SETTINGS_PATH": b.Settings.Path}
	b.Settings.Env = func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	b.Storage.Lookup = b.Settings.Env
	b.Configs = func() (configpaths.List, bool) { return configpaths.List{Paths: []string{conf + "/dynamic.yml"}}, true }
	got := b.run()
	if len(got) != 1 || !strings.HasPrefix(got[0], "error config Dynamic config storage at "+conf+" is not writable") {
		t.Fatalf("%q", got)
	}
	same(t, "again", b.run(), nil)
	os.Chmod(conf, 0o700)
	same(t, "fixed", b.run(), []string{"success config Storage at " + conf + " is writable again"})
	b.Configs = func() (configpaths.List, bool) { return configpaths.List{}, false }
	before := b.state()
	if same(t, "no list", b.run(), nil); before != b.state() {
		t.Fatalf("%s", b.state())
	}
}

func TestTheQueueIsSentOnce(t *testing.T) {
	var hits atomic.Int32
	hook := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer hook.Close()
	b := newBench(t, "notification_channels:\n  - {id: c1, name: n, kind: generic, url: '"+hook.URL+"', enabled: true, digest: hourly}\n", "", "").only("notify-flush")
	at := float64(b.now.Unix())
	os.WriteFile(filepath.Join(b.dir, "notification_queue.json"), fmt.Appendf(nil,
		`{"c1": {"items": [{"type": "error", "msg": "down", "ts": "2026-12-19 01:00:00", "category": "traefik", "at": %f}], "dropped": 0, "started": %f}}`, at-3700, at-3700), 0o600)
	b.Notify.Sender = plainSender(hook.Client())
	b.run()
	if b.run(); hits.Load() != 1 {
		t.Fatalf("sent %d times: %s", hits.Load(), b.logs.String())
	}
}

func TestAGeoIPStopIsQuiet(t *testing.T) {
	b := newBench(t, "geoip_enabled: true\n", "", `{"geoip": {"stale": false}}`).only("geoip")
	ctx, stop := context.WithCancel(context.Background())
	b.web.stream = func(string) (int, []byte) { stop(); return 500, nil }
	if raised := b.m.RunOnce(ctx, true); len(raised) != 0 || strings.Contains(b.state(), "true") {
		t.Fatalf("%v %s", raised, b.state())
	}
	b.web.stream = func(string) (int, []byte) { return 500, nil }
	same(t, "an outage", b.run(), []string{"warning update GeoIP database is out of date and could not be updated: HTTP 500"})
	same(t, "the next day", b.run(), nil)
	b.GeoIP.Path = func() (string, bool) { return "", false }
	before := b.state()
	if same(t, "no path", b.run(), nil); b.state() != before {
		t.Fatalf("%s", b.state())
	}
}

func TestAPanicForOneAgentIsAlone(t *testing.T) {
	b := newBench(t, plainSettings, fleetOf("a1", "a2"), "")
	if !b.Ready() {
		t.Fatal("not ready")
	}
	servers, _ := b.servers()
	got := each(b.Checks, context.Background(), servers, 2, func(_ context.Context, a *server) int {
		if a.id == "a1" {
			panic("no\nway")
		}
		return 7
	})
	if !reflect.DeepEqual(got, []int{0, 7}) || b.logs.String() != "A check failed for agent A1: no way\n" {
		t.Fatalf("%v %q", got, b.logs.String())
	}
}

func TestTidyText(t *testing.T) {
	for in, want := range map[string]string{" a\nb\x1b[31m\u202ec ": "a b [31mc", "\u00e9\u5b57x": "\u00e9\u5b57", strings.Repeat("a", 5): "aa"} {
		if got := tidy(in, map[bool]int{true: 2, false: 99}[len(want) < 6]); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	for _, v := range []any{nil, false, []any{"x"}, map[string]any{}} {
		if _, isMap := v.(map[string]any); !isMap && textOf(v, 9) != "" {
			t.Errorf("%v", v)
		}
	}
}
