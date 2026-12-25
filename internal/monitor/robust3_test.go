package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/dashboard"
	"github.com/chr0nzz/traefik-manager/internal/reach"
)

type fakeDNS struct {
	mu    sync.Mutex
	names map[string]string
}

func (f *fakeDNS) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a}, nil
	}
	if a, ok := f.names[host]; ok {
		return []netip.Addr{netip.MustParseAddr(a)}, nil
	}
	return nil, errors.New("no such host")
}

func router(name, host, service, provider string) string {
	return fmt.Sprintf(`{"name": "%s@%s", "provider": "%s", "rule": "Host(`+"`%s`"+`)", "service": "%s", "status": "enabled", "entryPoints": ["web"]}`, name, provider, provider, host, service)
}

func (b *bench) traefik(routers, services []string) {
	for _, proto := range []string{"http", "tcp", "udp"} {
		b.web.answers["http://traefik:8080/api/"+proto+"/routers"] = good("[]")
		b.web.answers["http://traefik:8080/api/"+proto+"/services"] = good("[]")
	}
	b.web.answers["http://traefik:8080/api/http/routers"] = good("[" + strings.Join(routers, ",") + "]")
	b.web.answers["http://traefik:8080/api/http/services"] = good("[" + strings.Join(services, ",") + "]")
}

func routesBench(t *testing.T, manager, agents, dynamic string) (*bench, *fakeDNS) {
	b := newBench(t, manager, agents, "").only("routes")
	dns := &fakeDNS{names: map[string]string{}}
	b.Reach.Resolver = dns
	b.Dashboard = dashboard.Config{Path: filepath.Join(b.dir, "dashboard.yml")}
	path := filepath.Join(b.dir, "dynamic.yml")
	if dynamic != "" {
		os.WriteFile(path, []byte(dynamic), 0o600)
	}
	b.Configs = func() (configpaths.List, bool) { return configpaths.List{Paths: []string{path}}, true }
	b.traefik(nil, nil)
	return b, dns
}

func (b *bench) later() { b.now = b.now.Add(5 * time.Minute) }

const oneRoute = "http:\n  routers:\n    web: {rule: 'Host(`web.test`)', service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://10.0.0.9:80'}]}}\n"

func TestARouteIsToldOnceWhenItFailsTwice(t *testing.T) {
	b, dns := routesBench(t, plainSettings, "", oneRoute)
	dns.names["web.test"] = "10.0.0.1"
	step := func(what string, want ...string) { t.Helper(); b.later(); same(t, what, b.run(), want) }
	b.web.answers["http://web.test"] = good("")
	step("up")
	delete(b.web.answers, "http://web.test")
	step("one failure")
	step("two failures", "error traefik Route web is unreachable (connection refused)")
	step("three failures")
	b.web.answers["http://web.test"] = scripted{Status: 502}
	step("another reason")
	b.web.answers["http://10.0.0.9:80"] = good("")
	step("the backend answers", "success traefik Route web is reachable again")
	if !strings.Contains(b.state(), `"via_target": true`) {
		t.Fatalf("%s", b.state())
	}
	step("still up")
}

func TestARestartOfTraefikForgetsNoRoute(t *testing.T) {
	b, dns := routesBench(t, plainSettings, fleetOf("a1"), "")
	b.alive("a1")
	dns.names["box.test"], dns.names["edge.test"] = "10.0.0.1", "10.0.0.2"
	b.traefik([]string{router("box", "box.test", "box", "docker")}, nil)
	b.web.answers["http://a1:8090/api/configs"] = good(`{"files": []}`)
	live := good(`{"http": [` + router("edge", "edge.test", "edge", "docker") + `], "tcp": [], "udp": [], "complete": true}`)
	b.web.answers["http://a1:8090/api/traefik/routers"], b.web.answers["http://a1:8090/api/traefik/services"] = live, good(`{"http": []}`)
	b.run()
	b.later()
	same(t, "both down", b.run(), []string{"error traefik Route box is unreachable (connection refused)", "error traefik A1: Route edge is unreachable (connection refused)"})
	b.later()
	b.traefik(nil, nil)
	for _, proto := range []string{"http", "tcp", "udp"} {
		delete(b.web.answers, "http://traefik:8080/api/"+proto+"/routers")
	}
	b.web.answers["http://a1:8090/api/traefik/routers"] = good(`{"http": [], "tcp": [], "udp": [], "complete": false}`)
	same(t, "no lists", b.run(), nil)
	b.traefik([]string{router("box", "box.test", "box", "docker")}, nil)
	b.web.answers["http://a1:8090/api/traefik/routers"] = live
	for range 3 {
		b.later()
		same(t, "lists are back", b.run(), nil)
	}
	b.traefik([]string{router("other", "other.test", "x", "docker")}, nil)
	b.later()
	if b.run(); strings.Contains(b.state(), "host|box") || !strings.Contains(b.state(), "a1|edge") {
		t.Fatalf("%s", b.state())
	}
}

func TestAFileThatCannotBeReadIsTakenFromTraefik(t *testing.T) {
	for name, text := range map[string]string{
		"broken": "http:\n  routers: [\n",
		"second": "http: {}\n---\nhttp: {}\n",
	} {
		b, dns := routesBench(t, plainSettings, "", text)
		dns.names["web.test"], dns.names["pool.test"] = "10.0.0.1", "10.0.0.1"
		b.web.answers["http://web.test"] = good("")
		b.web.answers["http://10.0.0.5"], b.web.answers["http://10.0.0.6"] = good(""), scripted{Status: 503}
		b.traefik([]string{router("web", "web.test", "web", "file"), router("pool", "pool.test", "pool", "file")},
			[]string{`{"name": "pool@file", "loadBalancer": {"servers": [{"url": "http://10.0.0.5"}, {"url": "http://10.0.0.6"}]}}`})
		same(t, name, b.run(), []string{"warning traefik Route pool backend is degraded, 1 of 2 servers up (http://10.0.0.6)"})
		if got := b.state(); !strings.Contains(got, `"host|web": {"state": "up"`) {
			t.Errorf("%s: %s", name, got)
		}
		b.run()
		if n := strings.Count(b.logs.String(), "takes its routes from Traefik"); n != 1 {
			t.Errorf("%s: logged %d times: %s", name, n, b.logs.String())
		}
	}
	b, dns := routesBench(t, plainSettings, "", "http:\n  routers: [\n")
	good1, bad := filepath.Join(b.dir, "good.yml"), filepath.Join(b.dir, "bad.yml")
	os.WriteFile(good1, []byte(oneRoute), 0o600)
	os.WriteFile(bad, []byte("http:\n  routers:\n    lost: [\n"), 0o600)
	b.Configs = func() (configpaths.List, bool) {
		return configpaths.List{Paths: []string{good1, bad, filepath.Join(b.dir, "dynamic.yml")}}, true
	}
	dns.names["web.test"], dns.names["lost.test"] = "10.0.0.1", "10.0.0.1"
	b.web.answers["http://web.test"], b.web.answers["http://lost.test"] = good(""), good("")
	b.traefik([]string{router("web", "web.test", "web", "file"), router("lost", "lost.test", "x", "file"), router("nobody", "lost.test", "x", "file")}, nil)
	b.run()
	if got := b.state(); !strings.Contains(got, `"host|good.yml::web"`) || !strings.Contains(got, `"host|bad.yml::lost"`) || strings.Contains(got, "nobody") || strings.Count(got, `"at"`) != 2 {
		t.Fatalf("%s", got)
	}
}

func TestManyRoutersInSkippedFilesAreFoundFast(t *testing.T) {
	text := strings.Repeat("x: y\n", 1<<20)
	skipped := []skippedFile{{"a.yml", text + "\"last\": {}"}, {"b.yml", text + "both: 1"}, {"c.yml", "both:"}}
	start := time.Now()
	files := wordsOf(skipped)
	for range 40000 {
		ownerOf("nowhere", files)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("%s", d)
	}
	if ownerOf("last", files) != "a.yml" || ownerOf("both", files) != "" || ownerOf("las", files) != "" || ownerOf("any", wordsOf(skipped[:1])) != "a.yml" {
		t.Fatal("wrong file")
	}
}

func TestANameThatDoesNotResolveKeepsItsAlert(t *testing.T) {
	b, dns := routesBench(t, plainSettings, "", oneRoute)
	os.WriteFile(b.m.File.Path, []byte(`{"routes": {"host|web": {"state": "down", "fails": 2}}}`), 0o600)
	same(t, "no DNS", b.run(), nil)
	if !strings.Contains(b.state(), `"host|web": {"state": "down", "fails": 2}`) {
		t.Fatalf("%s", b.state())
	}
	dns.names["web.test"] = "10.0.0.1"
	b.later()
	same(t, "DNS is back, the route is not", b.run(), nil)
	dns.names["web.test"] = "169.254.169.254"
	b.later()
	n := b.web.asked("web.test")
	if b.run(); b.web.asked("web.test") != n || strings.Contains(b.state(), "host|web") {
		t.Fatalf("a blocked address: %s", b.state())
	}
}

func TestDashboardLinksAreChecked(t *testing.T) {
	b, dns := routesBench(t, "domains: [example.com]\nself_route: {domain: tm.test}\n", "", strings.ReplaceAll(oneRoute, "Host(`web.test`)", "PathPrefix(`/x`)")+"")
	dns.names["my_link.test"] = "10.0.0.1"
	link := func(text string) { os.WriteFile(filepath.Join(b.dir, "dashboard.yml"), []byte(text), 0o600) }
	link(`{"route_overrides": {"web": {"url": "https://my_link.test/app"}}}`)
	b.web.answers["https://my_link.test/app"] = good("")
	if b.run(); !strings.Contains(b.state(), `"host|web": {"state": "up", "fails": 0, "name": "web", "last": {"state": "up", "source": "ping"`) {
		t.Fatalf("%s", b.state())
	}
	link(`{"route_overrides": {"web": {"url": "https://TM.test/"}}}`)
	b.later()
	if b.run(); !strings.Contains(b.state(), `"source": "self", "self": true`) {
		t.Fatalf("%s", b.state())
	}
	link(`{"route_overrides": {"web": {"url": "file:///etc/passwd"}}}`)
	b.later()
	if b.run(); strings.Contains(b.state(), "host|web") {
		t.Fatalf("%s", b.state())
	}
	link(`{"route_overrides": [`)
	for range 2 {
		b.later()
		b.run()
	}
	if n := strings.Count(b.logs.String(), "could not read the dashboard links"); n > 1 {
		t.Fatalf("logged %d times", n)
	}
}

func manyRoutes(n int, prefix string) string {
	var out strings.Builder
	out.WriteString("http:\n  routers:\n")
	for i := range n {
		fmt.Fprintf(&out, "    %s%d: {rule: 'Host(`%s%d.test`)', service: s}\n", prefix, i, prefix, i)
	}
	return out.String()
}

type slowProber struct {
	wait      time.Duration
	now, most atomic.Int32
	mu        sync.Mutex
	asked     []string
}

func (s *slowProber) busy(ctx context.Context, address string) {
	n := s.now.Add(1)
	defer s.now.Add(-1)
	for old := s.most.Load(); n > old && !s.most.CompareAndSwap(old, n); old = s.most.Load() {
	}
	s.mu.Lock()
	s.asked = append(s.asked, address)
	s.mu.Unlock()
	select {
	case <-time.After(s.wait):
	case <-ctx.Done():
	}
}

func (s *slowProber) allowed(context.Context, string) reach.Target { return reach.Allowed }
func (s *slowProber) server(ctx context.Context, address string) string {
	s.busy(ctx, address)
	return "up"
}
func (s *slowProber) route(ctx context.Context, address, _ string, _ bool) map[string]any {
	s.busy(ctx, address)
	return map[string]any{"ok": false, "error": "slow"}
}

func TestSlowRoutesAreSharedOutAndNoneIsForgotten(t *testing.T) {
	b, _ := routesBench(t, plainSettings, fleetOf("a1"), manyRoutes(60, "h"))
	b.alive("a1")
	text, _ := json.Marshal(manyRoutes(3000, "x"))
	b.web.answers["http://a1:8090/api/configs"] = good(`{"files": [{"name": "dynamic.yml", "content": ` + string(text) + `}]}`)
	b.web.answers["http://a1:8090/api/traefik/routers"], b.web.answers["http://a1:8090/api/traefik/services"] = good(`{"http": [], "complete": true}`), good(`{}`)
	slow := &slowProber{wait: 20 * time.Millisecond}
	b.prober = slow
	b.m.Checks[0].Limit = 3 * time.Second
	start := time.Now()
	for range 2 {
		b.run()
		b.later()
	}
	if d := time.Since(start); d > 9*time.Second {
		t.Fatalf("%s", d)
	}
	slow.mu.Lock()
	defer slow.mu.Unlock()
	hosts, agents, twice := map[string]int{}, map[string]int{}, 0
	for _, address := range slow.asked {
		if strings.Contains(address, "//h") {
			hosts[address]++
		} else {
			if agents[address]++; agents[address] > 1 {
				twice++
			}
		}
	}
	if len(hosts) != 60 || len(agents) == 0 || len(agents) < maxAgentRoutes && twice > routeWorkers || slow.most.Load() > routeWorkers {
		t.Fatalf("%d of 60 host routes and %d agent routes checked, %d twice, %d at once", len(hosts), len(agents), twice, slow.most.Load())
	}
	if !strings.Contains(b.logs.String(), "Agent A1 has more than 2000 routes") {
		t.Fatalf("%s", b.logs.String())
	}
}

type deadHostProber struct{ slowProber }

func (*deadHostProber) route(ctx context.Context, address, _ string, _ bool) map[string]any {
	if strings.Contains(address, "//host.") {
		<-ctx.Done()
	}
	return map[string]any{"ok": true}
}

func TestAServerThatUsesItsTimeLeavesTimeForTheOthers(t *testing.T) {
	b, _ := routesBench(t, plainSettings, fleetOf("a1", "a2"), "")
	b.prober = &deadHostProber{}
	b.sources = func(_ context.Context, a *server) (routeSource, bool) {
		id := HostServer
		if a != nil {
			id = a.id
		}
		return routeSource{id: id, name: id, complete: true, rows: []routeRow{{id: "r", name: "r", url: "http://" + id + ".test"}}}, true
	}
	b.m.Checks[0].Limit = 1500 * time.Millisecond
	same(t, "raised", b.run(), nil)
	if got := b.state(); !strings.Contains(got, `"a1|r": {"state": "up"`) || !strings.Contains(got, `"a2|r": {"state": "up"`) || strings.Contains(got, `"host|r"`) {
		t.Fatalf("%s", got)
	}
}

func TestPoolsCountInTheLimitToo(t *testing.T) {
	b, _ := routesBench(t, plainSettings, "", "")
	slow := &slowProber{wait: 5 * time.Millisecond}
	b.prober = slow
	b.sources = func(context.Context, *server) (routeSource, bool) {
		src := routeSource{id: HostServer, complete: true}
		for i := range 12 {
			row := routeRow{id: fmt.Sprint(i), name: "r", url: "http://x.test"}
			for n := range 10 {
				row.servers = append(row.servers, fmt.Sprintf("http://10.0.%d.%d", i, n))
			}
			src.rows = append(src.rows, row)
		}
		src.rows = append(src.rows, routeRow{id: "huge", name: "huge", url: "http://y.test", servers: make([]string, 100000)})
		return src, true
	}
	b.run()
	if n := slow.most.Load(); n != routeWorkers || len(slow.asked) != 121 {
		t.Fatalf("%d at once, %d probes", n, len(slow.asked))
	}
}

type badProber struct{ slowProber }

func (*badProber) route(_ context.Context, address, _ string, _ bool) map[string]any {
	if strings.Contains(address, "h1.") {
		panic("no")
	}
	return map[string]any{"ok": true}
}

func TestAPanicForOneRouteIsAlone(t *testing.T) {
	b, _ := routesBench(t, plainSettings, "", manyRoutes(3, "h"))
	os.WriteFile(b.m.File.Path, []byte(`{"routes": {"host|h1": {"state": "down"}}}`), 0o600)
	b.prober = &badProber{}
	b.run()
	if got := b.state(); !strings.Contains(got, `"host|h1": {"state": "down"}`) || strings.Count(got, `"state": "up", "fails"`) != 2 {
		t.Fatalf("%s", got)
	}
}

type cutProber struct {
	slowProber
	first bool
}

func (p *cutProber) allowed(ctx context.Context, _ string) reach.Target {
	if p.first {
		<-ctx.Done()
		return reach.Unresolved
	}
	return reach.Allowed
}

func (p *cutProber) route(ctx context.Context, _, _ string, _ bool) map[string]any {
	<-ctx.Done()
	return map[string]any{"ok": false, "error": "cut"}
}

func TestACheckCutByTheLimitIsNoFailure(t *testing.T) {
	for _, first := range []bool{true, false} {
		b, _ := routesBench(t, plainSettings, "", manyRoutes(2, "h"))
		state := `{"host|h0": {"state": "up", "fails": 0}, "host|h1": {"state": "pending", "fails": 1}}`
		os.WriteFile(b.m.File.Path, []byte(`{"routes": `+state+`}`), 0o600)
		b.prober = &cutProber{first: first}
		b.m.Checks[0].Limit = 300 * time.Millisecond
		same(t, "raised", b.run(), nil)
		if got := b.state(); !strings.Contains(got, state) {
			t.Fatalf("%s", got)
		}
	}
}

func TestOnlyTheOddFileIsTakenFromTraefik(t *testing.T) {
	b, _ := routesBench(t, plainSettings, fleetOf("a1"), "")
	b.alive("a1")
	odd := "http:\n  routers:\n    lost: {rule: 'Host(`lost.test`)', service: s, middlewares: [m]}\n---\nhttp: {}\n"
	files, _ := json.Marshal(map[string]any{"files": []any{map[string]any{"name": "good.yml", "content": oneRoute}, map[string]any{"name": "odd.yml", "content": odd}}})
	b.web.answers["http://a1:8090/api/configs"] = good(string(files))
	b.web.answers["http://a1:8090/api/traefik/routers"] = good(`{"http": [` + router("web", "web.test", "web", "file") + "," + router("lost", "lost.test", "s", "file") + "," + router("box", "box.test", "s", "docker") + `], "complete": true}`)
	b.web.answers["http://a1:8090/api/traefik/services"] = good(`{"http": []}`)
	b.Ready()
	servers, _ := b.servers()
	src, err := b.agentRoutes(context.Background(), servers[0])
	var ids []string
	for _, row := range src.rows {
		ids = append(ids, row.id)
	}
	if err != nil || src.complete || !strings.Contains(b.logs.String(), "cannot read odd.yml and takes") {
		t.Fatalf("%v %v %s", err, ids, b.logs.String())
	}
	same(t, "routes", ids, []string{"web", "box@docker", "lost"})
}

func TestAStopDuringTheRoutesChangesNothing(t *testing.T) {
	b, _ := routesBench(t, plainSettings, "", manyRoutes(30, "h"))
	state := `{"routes": {"host|h0": {"state": "pending", "fails": 1}}, "routes_meta": {"last_run": 5}}`
	os.WriteFile(b.m.File.Path, []byte(state), 0o600)
	b.prober = &slowProber{wait: time.Minute}
	ctx, stop := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, stop)
	if raised := b.m.RunOnce(ctx, true); len(raised) != 0 || b.state() != state {
		t.Fatalf("%v %s", raised, b.state())
	}
}

func TestRealRoutes(t *testing.T) {
	var agent atomic.Value
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		agent.Store(r.UserAgent())
		if strings.HasPrefix(r.Host, "login") {
			http.Redirect(w, r, "https://auth.test/", http.StatusFound)
		}
	}))
	defer site.Close()
	_, port, _ := strings.Cut(strings.TrimPrefix(site.URL, "http://"), ":")
	b, _ := routesBench(t, plainSettings, "", "")
	os.WriteFile(filepath.Join(b.dir, "dashboard.yml"), []byte(`{"route_overrides": {"web@docker": {"url": "`+site.URL+`"}, "dead@docker": {"url": "http://127.0.0.1:1"}, "meta@docker": {"url": "http://169.254.169.254/latest"}}}`), 0o600)
	b.traefik([]string{router("web", "x.test", "a", "docker"), router("dead", "x.test", "a", "docker"), router("meta", "x.test", "a", "docker")}, nil)
	web, real := b.web, &reach.HTTPGetter{Client: reach.NewHTTPClient(func(string) string { return "" })}
	b.Reach.Getter = getterFunc(func(ctx context.Context, r *reach.Request) (*reach.Response, error) {
		if strings.HasPrefix(r.URL, "http://traefik:") {
			return web.Send(ctx, r)
		}
		return real.Send(ctx, r)
	})
	b.run()
	got := b.state()
	if !strings.Contains(got, `"host|web@docker": {"state": "up"`) || !strings.Contains(got, `"host|dead@docker": {"state": "pending"`) || !strings.Contains(got, "connection refused") || strings.Contains(got, "meta@docker") {
		t.Fatalf("port %s: %s", port, got)
	}
	if !strings.HasSuffix(fmt.Sprint(agent.Load()), "(health check)") {
		t.Fatalf("%v", agent.Load())
	}
}

func TestLargeListsStayBounded(t *testing.T) {
	b, _ := routesBench(t, plainSettings, "", manyRoutes(3000, "h"))
	b.prober = &slowProber{}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start := time.Now()
	for range 3 {
		b.run()
		b.later()
	}
	took := time.Since(start)
	runtime.GC()
	runtime.ReadMemStats(&after)
	if kept := int64(after.HeapAlloc) - int64(before.HeapAlloc); kept > 64<<20 || took > 20*time.Second {
		t.Fatalf("%d MiB kept, %s for 3 runs of 3,000 routes", kept>>20, took)
	}
}
