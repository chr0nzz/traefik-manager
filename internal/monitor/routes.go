package monitor

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	routesEvery       = time.Minute
	defaultRouteEvery = int64(300)
	failsToDown       = 2
	routeEvents       = 5
	namesShown        = 3
	routeWorkers      = 6
	maxPool           = 50
	maxAgentRoutes    = 2000
	maxRouteID        = 500
	maxRouteName      = 200
	maxRouteURL       = 2000
)

type routeRow struct {
	id, name string
	url      string
	service  string
	target   string
	servers  []string
}

type poolHealth struct{ up, total int64 }

type routeSource struct {
	id, name string
	rows     []routeRow
	health   map[string]poolHealth
	complete bool
}

type seenRoute struct {
	state  string
	last   yamlrt.Map
	keep   bool
	absent bool
}

func pick(m map[string]any, k string) string {
	text, _ := m[k].(string)
	return text
}

func webURL(text string) bool {
	low := strings.ToLower(text[:min(len(text), 8)])
	return len(text) <= maxRouteURL && (strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://"))
}

func linkOf(overrides yamlrt.Map, id string) string {
	v, _ := overrides.Get(id)
	if settings.Truthy(get(v, "link_disabled")) {
		return ""
	}
	text, _ := get(v, "url").(string)
	if text = settings.PyStrip(text); webURL(text) {
		return text
	}
	return ""
}

func addressOf(app map[string]any) string {
	rule := pick(app, "liveRule")
	if rule == "" {
		rule = pick(app, "rule")
	}
	for _, host := range routes.RuleHosts(rule) {
		if strings.ContainsAny(host, "*{") {
			continue
		}
		if settings.Truthy(routes.Plain(app["tls"])) {
			return "https://" + host
		}
		return "http://" + host
	}
	return ""
}

func rowsOf(apps []any, own string, overrides yamlrt.Map) []routeRow {
	var out []routeRow
	for _, item := range apps {
		app, _ := routes.Plain(item).(map[string]any)
		if app == nil {
			continue
		}
		proto, has := app["protocol"]
		if has && proto != "http" || app["enabled"] == false {
			continue
		}
		id := pick(app, "id")
		if id == "" || len(id) > maxRouteID {
			continue
		}
		address := linkOf(overrides, id)
		if address == "" {
			address = addressOf(app)
		}
		if address == "" || len(address) > maxRouteURL {
			continue
		}
		_, host, _ := strings.Cut(address, "://")
		host, _, _ = strings.Cut(host, "/")
		if own != "" && strings.ToLower(host) == own {
			address = ""
		}
		row := routeRow{id: id, name: tidy(pick(app, "name"), maxRouteName), url: address, service: pick(app, "service_name")}
		if row.name == "" {
			row.name = tidy(id, maxRouteName)
		}
		if target := pick(app, "target"); reach.IsHTTP(target) && len(target) <= maxRouteURL {
			row.target = target
		}
		servers, _ := app["servers"].([]any)
		for _, s := range servers {
			if text, _ := s.(string); reach.IsHTTP(text) && len(text) <= maxRouteURL {
				row.servers = append(row.servers, text)
			}
		}
		out = append(out, row)
	}
	return out
}

func serviceName(name string) string {
	before, _, _ := strings.Cut(name, "@")
	return before
}

func healthOf(services any) map[string]poolHealth {
	rows, isList := services.([]any)
	if !isList {
		rows, _ = get(services, "http").([]any)
	}
	out := map[string]poolHealth{}
	for _, svc := range rows {
		balancer, _ := get(svc, "loadBalancer").(yamlrt.Map)
		status, _ := get(svc, "serverStatus").(yamlrt.Map)
		if !settings.Truthy(get(balancer, "healthCheck")) || len(status) == 0 {
			continue
		}
		h := poolHealth{total: int64(len(status))}
		for _, it := range status {
			if text, _ := it.Value.(string); strings.EqualFold(text, "UP") {
				h.up++
			}
		}
		name, _ := get(svc, "name").(string)
		out[name] = h
		if short := serviceName(name); short != name {
			if _, has := out[short]; !has {
				out[short] = h
			}
		}
	}
	return out
}

func (r routeSource) serviceHealth(name string) (poolHealth, bool) {
	if name == "" {
		return poolHealth{}, false
	}
	if h, ok := r.health[name]; ok {
		return h, true
	}
	h, ok := r.health[serviceName(name)]
	return h, ok
}

func poolState(up, total int64) string {
	switch {
	case up == 0:
		return "down"
	case up < total:
		return "degraded"
	}
	return "up"
}

type prober interface {
	allowed(ctx context.Context, address string) reach.Target
	server(ctx context.Context, address string) string
	route(ctx context.Context, address, fallback string, proxyOnly bool) map[string]any
}

type webProber struct{ client *reach.Client }

func (w webProber) on(ctx context.Context) *reach.Prober {
	return &reach.Prober{Client: w.client, Ctx: ctx, Clock: reach.MonotonicClock(), T: i18n.Null, Alone: true}
}

func (w webProber) allowed(ctx context.Context, address string) reach.Target {
	ctx, cancel := context.WithTimeout(reach.WithFullName(ctx), reach.HealthTimeout)
	defer cancel()
	return reach.CheckTarget(ctx, w.client.Resolver, address)
}

func (w webProber) server(ctx context.Context, address string) string {
	return w.on(ctx).BackendState(address)
}

func (w webProber) route(ctx context.Context, address, fallback string, proxyOnly bool) map[string]any {
	if proxyOnly {
		return w.on(ctx).ProbeProxy(address)
	}
	return w.on(ctx).Probe(address, fallback)
}

func serversHealth(ctx context.Context, probe prober, slots chan struct{}, urls []string) (up int64, down []any, known bool) {
	if len(urls) < 2 || len(urls) > maxPool {
		return 0, nil, false
	}
	verdicts := make([]string, len(urls))
	var wg sync.WaitGroup
	for i, address := range urls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			verdicts[i] = "unknown"
			defer func() { _ = recover() }()
			if !takeSlot(ctx, slots) {
				return
			}
			defer func() { <-slots }()
			verdicts[i] = probe.server(ctx, address)
		}()
	}
	wg.Wait()
	for i, v := range verdicts {
		switch v {
		case "up":
			up++
		case "unknown":
			return 0, nil, false
		default:
			down = append(down, urls[i])
		}
	}
	return up, down, true
}

func takeSlot(ctx context.Context, slots chan struct{}) bool {
	select {
	case slots <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

var probeFields = []string{"latency_ms", "status_code", "error", "via_target", "unverified", "note"}

func (r routeSource) look(ctx context.Context, probe prober, slots chan struct{}, row routeRow) seenRoute {
	if row.url == "" {
		return seenRoute{state: "up", last: yamlrt.Map{{Key: "state", Value: "up"}, {Key: "source", Value: "self"}, {Key: "self", Value: true}}}
	}
	if !takeSlot(ctx, slots) {
		return seenRoute{keep: true}
	}
	target := func() reach.Target {
		defer func() { <-slots }()
		return probe.allowed(ctx, row.url)
	}()
	switch {
	case ctx.Err() != nil:
		return seenRoute{keep: true}
	case target != reach.Allowed:
		return seenRoute{absent: true, keep: target == reach.Unresolved}
	}
	pooled := func(source string, health yamlrt.Map, up, total int64) seenRoute {
		state := poolState(up, total)
		return seenRoute{state: state, last: yamlrt.Map{{Key: "state", Value: state}, {Key: "source", Value: source}, {Key: "servers", Value: health}}}
	}
	if h, ok := r.serviceHealth(row.service); ok {
		return pooled("traefik", yamlrt.Map{{Key: "total", Value: h.total}, {Key: "up", Value: h.up}}, h.up, h.total)
	}
	if up, down, known := serversHealth(ctx, probe, slots, row.servers); known {
		total := int64(len(row.servers))
		out := pooled("servers", yamlrt.Map{{Key: "up", Value: up}, {Key: "total", Value: total}}, up, total)
		if len(down) > 0 {
			out.last = append(out.last, yamlrt.Item{Key: "down_servers", Value: down})
		}
		return out
	}
	if !takeSlot(ctx, slots) {
		return seenRoute{keep: true}
	}
	defer func() { <-slots }()
	inside := strings.HasSuffix(row.service, "@internal")
	fallback := row.target
	if inside {
		fallback = ""
	}
	result := probe.route(ctx, row.url, fallback, inside)
	if ctx.Err() != nil {
		return seenRoute{keep: true}
	}
	out := seenRoute{state: "down"}
	if result["ok"] == true {
		out.state = "up"
	}
	out.last = yamlrt.Map{{Key: "state", Value: out.state}, {Key: "source", Value: "ping"}}
	for _, field := range probeFields {
		if v := result[field]; v != nil {
			out.last = append(out.last, yamlrt.Item{Key: field, Value: v})
		}
	}
	return out
}

func routeText(name, state string, last yamlrt.Map) *i18n.Spec {
	route := p("name", name)
	if state == "up" {
		return say("Route %(name)s is reachable again", route)
	}
	if source := get(last, "source"); source == "traefik" || source == "servers" {
		servers := get(last, "servers")
		up, _ := get(servers, "up").(int64)
		total, _ := get(servers, "total").(int64)
		var down []string
		list, _ := get(last, "down_servers").([]any)
		for _, s := range list {
			down = append(down, s.(string))
		}
		count := func(one, many string, params ...i18n.Param) *i18n.Spec {
			return &i18n.Spec{ID: one, Plural: &many, N: total, Params: append([]i18n.Param{route}, params...)}
		}
		where := p("servers", tidy(strings.Join(down, ", "), maxRouteURL))
		switch {
		case state == "degraded" && len(down) > 0:
			return count("Route %(name)s backend is degraded, %(up)s of %(num)d server up (%(servers)s)",
				"Route %(name)s backend is degraded, %(up)s of %(num)d servers up (%(servers)s)", p("up", up), where)
		case state == "degraded":
			return count("Route %(name)s backend is degraded, %(up)s of %(num)d server up",
				"Route %(name)s backend is degraded, %(up)s of %(num)d servers up", p("up", up))
		case len(down) > 0:
			return count("Route %(name)s backend is down, 0 of %(num)d server up (%(servers)s)",
				"Route %(name)s backend is down, 0 of %(num)d servers up (%(servers)s)", where)
		}
		return count("Route %(name)s backend is down, 0 of %(num)d server up", "Route %(name)s backend is down, 0 of %(num)d servers up")
	}
	reason := get(last, "error")
	if text, isText := reason.(string); isText {
		if reason = tidy(text, maxReason); reason == "" {
			reason = nil
		}
	}
	if reason == nil {
		return say("Route %(name)s is unreachable", route)
	}
	return say("Route %(name)s is unreachable (%(error)s)", route, p("error", reason))
}

type routeEvent struct {
	kind, route string
	text        *i18n.Spec
}

func settleRoute(before any, saw seenRoute, name string, now int64) (yamlrt.Map, *routeEvent) {
	was, _ := get(before, "state").(string)
	fails := whole(get(before, "fails"))
	state := saw.state
	if source := get(saw.last, "source"); state == "down" && (source == "ping" || source == "servers") {
		if fails++; fails < failsToDown {
			state = "pending"
		}
	} else {
		fails = 0
	}
	last := make(yamlrt.Map, 0, len(saw.last)+1)
	for _, it := range saw.last {
		if spec, isSpec := it.Value.(*i18n.Spec); isSpec {
			it.Value = notify.SpecValue(spec)
		}
		last = append(last, it)
	}
	entry := yamlrt.Map{{Key: "state", Value: state}, {Key: "fails", Value: fails}, {Key: "name", Value: name},
		{Key: "last", Value: append(last, yamlrt.Item{Key: "at", Value: now})}}
	kind := ""
	switch {
	case state == "down" && was != "down":
		kind = "error"
	case state == "degraded" && was != "degraded":
		kind = "warning"
	case state == "up" && (was == "down" || was == "degraded"):
		kind = "success"
	default:
		return entry, nil
	}
	return entry, &routeEvent{kind, name, routeText(name, state, saw.last)}
}

func summaryText(one, many string, names any, count int64) *i18n.Spec {
	return &i18n.Spec{ID: one, Plural: &many, N: count, Params: []i18n.Param{p("names", names)}}
}

func groupEvents(server string, events []routeEvent, checked int) []Alert {
	byKind := map[string][]string{}
	for _, e := range events {
		byKind[e.kind] = append(byKind[e.kind], e.route)
	}
	var out []Alert
	done := map[string]bool{}
	for _, e := range events {
		names := byKind[e.kind]
		if len(names) <= routeEvents {
			out = append(out, alert(e.kind, "traefik", server, e.text))
			continue
		}
		if done[e.kind] {
			continue
		}
		done[e.kind] = true
		sorted := append([]string(nil), names...)
		sort.Strings(sorted)
		var shown any = strings.Join(sorted[:namesShown], ", ")
		more := "%(names)s and %(num)d more"
		shown = &i18n.Spec{ID: more, Plural: &more, N: int64(len(names) - namesShown), Params: []i18n.Param{p("names", shown)}}
		n := int64(len(names))
		var text *i18n.Spec
		switch {
		case e.kind == "error" && len(names) == checked:
			text = summaryText("%(num)d route is unreachable: %(names)s, check that Traefik Manager can reach it",
				"%(num)d routes are unreachable: %(names)s, check that Traefik Manager can reach them", shown, n)
		case e.kind == "error":
			text = summaryText("%(num)d route is unreachable: %(names)s",
				"%(num)d routes are unreachable: %(names)s", shown, n)
		case e.kind == "warning":
			text = summaryText("%(num)d route backend is degraded: %(names)s",
				"%(num)d route backends are degraded: %(names)s", shown, n)
		default:
			text = summaryText("%(num)d route is reachable again: %(names)s",
				"%(num)d routes are reachable again: %(names)s", shown, n)
		}
		out = append(out, alert(e.kind, "traefik", server, text))
	}
	return out
}

func routeEvery(s yamlrt.Map) int64 {
	switch n := whole(get(s, "route_check_interval")); n {
	case 60, 300, 900, 1800:
		return n
	}
	return defaultRouteEvery
}

func seenAt(entry any) int64 {
	at, _ := number(get(get(entry, "last"), "at"))
	return int64(at)
}

func (c *Checks) lookAll(ctx context.Context, probe prober, src routeSource, before map[string]any) []seenRoute {
	out := make([]seenRoute, len(src.rows))
	order := make([]int, len(src.rows))
	for i := range out {
		out[i], order[i] = seenRoute{keep: true}, i
	}
	sort.SliceStable(order, func(a, b int) bool {
		return seenAt(before[ServerKey(src.id, src.rows[order[a]].id)]) < seenAt(before[ServerKey(src.id, src.rows[order[b]].id)])
	})
	slots := make(chan struct{}, routeWorkers)
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(routeWorkers, len(order)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				func() {
					defer func() {
						if r := recover(); r != nil {
							c.tell(c.Error, "route "+src.rows[i].name, fmt.Sprintf("Route check failed for %s: %v", src.rows[i].name, r))
						}
					}()
					if ctx.Err() == nil {
						out[i] = src.look(ctx, probe, slots, src.rows[i])
					}
				}()
			}
		}()
	}
	for _, i := range order {
		next <- i
	}
	close(next)
	wg.Wait()
	return out
}

func share(ctx context.Context, left int) (context.Context, context.CancelFunc) {
	end, ok := ctx.Deadline()
	if !ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, time.Until(end)/time.Duration(left))
}

func (c *Checks) checkRoutes(ctx context.Context, s *State) ([]Alert, error) {
	cfg := c.cycle().settings
	meta, now := s.Draft("routes_meta"), c.unix()
	enabled, has := cfg.Get("route_check_enabled")
	on := !has || settings.Truthy(enabled)
	meta.Set("enabled", on)
	last, _ := meta.Get("last_run")
	if at, ran := number(last); !on || ran && !isDue(at, now, float64(routeEvery(cfg))) {
		s.Commit(meta)
		return nil, nil
	}
	meta.Set("last_run", now)
	list, probe := c.sources, c.prober
	if list == nil {
		list = c.routesOf
	}
	if probe == nil {
		probe = webProber{c.Reach}
	}
	before := map[string]any{}
	kept := s.Section("routes").items()
	for _, it := range kept {
		before[it.Key] = it.Value
	}
	servers, known := c.servers()
	var out []Alert
	var state yamlrt.Map
	seen, partly := map[string]bool{}, map[string]bool{}
	for n, a := range append([]*server{nil}, servers...) {
		src, looked, ok := func() (routeSource, []seenRoute, bool) {
			ctx, cancel := share(ctx, len(servers)+1-n)
			defer cancel()
			src, ok := list(ctx, a)
			if !ok {
				return src, nil, false
			}
			return src, c.lookAll(ctx, probe, src, before), true
		}()
		if !ok {
			continue
		}
		partly[src.id] = !src.complete
		var events []routeEvent
		checked := 0
		for i, row := range src.rows {
			key, saw := ServerKey(src.id, row.id), looked[i]
			if seen[key] {
				continue
			}
			old, had := before[key]
			if !saw.absent {
				checked++
			}
			if saw.keep {
				if was := get(old, "state"); had && (!saw.absent || was == "down" || was == "degraded" || was == "pending") {
					seen[key] = true
					state = append(state, yamlrt.Item{Key: key, Value: old})
				}
				seen[key] = true
				continue
			}
			seen[key] = true
			if saw.absent {
				continue
			}
			entry, event := settleRoute(old, saw, row.name, int64(now))
			state = append(state, yamlrt.Item{Key: key, Value: entry})
			if event != nil {
				events = append(events, *event)
			}
		}
		out = append(out, groupEvents(src.name, events, checked)...)
	}
	if stopped(ctx) {
		return nil, ctx.Err()
	}
	ids := knownServers(servers)
	for _, it := range kept {
		id := keyServer(it.Key)
		unfinished, looked := partly[id]
		if !seen[it.Key] && (!looked || unfinished) && (!known || ids[id]) {
			state = append(state, it)
		}
	}
	if state == nil {
		state = yamlrt.Map{}
	}
	routesDraft := s.Draft("routes")
	routesDraft.Replace(state)
	meta.Set("checked_at", int64(now))
	s.Commit(meta)
	s.Commit(routesDraft)
	return out, nil
}
