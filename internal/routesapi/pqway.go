package routesapi

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pqlog"
	"github.com/chr0nzz/traefik-manager/internal/readiness"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/version"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	wayOK      = "ok"
	wayFront   = "front"
	wayMoved   = "misdirected"
	wayNo      = "refused"
	wayCert    = "certificate"
	wayUnknown = "unknown"

	wayPath    = "/api/way/"
	wayWait    = 4 * time.Second
	testTime   = 12 * time.Second
	testTries  = 4
	leadWait   = 3 * time.Second
	leadAtOnce = 32
	marksKept  = 100
	marksAge   = 10 * time.Minute
	markLines  = 400
)

var testPause = 2 * time.Second

var wayKey = randomHex()

func randomHex() string {
	raw := make([]byte, 16)
	rand.Read(raw)
	return hex.EncodeToString(raw)
}

func wayAnswer(token string) string {
	h := hmac.New(sha256.New, []byte(wayKey))
	h.Write([]byte(token))
	return hex.EncodeToString(h.Sum(nil))
}

func answerWay(c *gate.Call) (gate.Reply, bool) {
	token := strings.TrimPrefix(c.Path(), wayPath)
	if _, err := hex.DecodeString(token); err != nil || len(token) != 32 {
		return jsonReply(http.StatusNotFound, map[string]any{"ok": false})
	}
	return jsonReply(http.StatusOK, map[string]any{"way": wayAnswer(token)})
}

func isThisTM(body []byte, token string) bool {
	var said struct {
		Way string `json:"way"`
	}
	return json.Unmarshal(body, &said) == nil && hmac.Equal([]byte(said.Way), []byte(wayAnswer(token)))
}

func together(n int, do func(i int)) {
	var all sync.WaitGroup
	slots := make(chan struct{}, leadAtOnce)
	for i := range n {
		slots <- struct{}{}
		all.Go(func() {
			defer func() { <-slots }()
			do(i)
		})
	}
	all.Wait()
}

var wayDial = (&net.Dialer{}).DialContext

func wayRequest(ctx context.Context, scheme, dial, host, base, path string) (result string, status int) {
	ctx, cancel := context.WithTimeout(ctx, wayWait)
	defer cancel()
	var asked atomic.Bool
	tr := &http.Transport{DisableKeepAlives: true, ForceAttemptHTTP2: true, TLSHandshakeTimeout: wayWait,
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return wayDial(ctx, network, dial)
		},
		TLSClientConfig: &tls.Config{ServerName: host, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12, CurvePreferences: []tls.CurveID{tls.X25519, tls.CurveP256, tls.CurveP384},
			GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				asked.Store(true)
				return &tls.Certificate{}, nil
			}}}
	defer tr.CloseIdleConnections()
	token := randomHex()
	if path == "" {
		path = base + wayPath + token
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://"+host+path, nil)
	if err != nil {
		return wayUnknown, 0
	}
	req.Header.Set("User-Agent", version.UserAgent())
	resp, err := tr.RoundTrip(req)
	if err != nil && asked.Load() {
		return wayCert, 0
	}
	if err != nil {
		var alert tls.AlertError
		if errors.As(err, &alert) || strings.Contains(err.Error(), "remote error: tls:") {
			return wayNo, 0
		}
		return wayUnknown, 0
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	switch {
	case resp.StatusCode == http.StatusMisdirectedRequest:
		return wayMoved, resp.StatusCode
	case resp.StatusCode == http.StatusOK && isThisTM(body, token):
		return wayOK, resp.StatusCode
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode >= 500:
		return wayUnknown, resp.StatusCode
	}
	return wayFront, resp.StatusCode
}

type pqFailed struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Host   string `json:"host"`
	Result string `json:"result"`
	Text   string `json:"text"`
}

type wayGoal struct {
	id, name, host, point string
	tm                    bool
	result                string
	status                int
}

func (g *wayGoal) passed() bool {
	return g.result == wayOK || g.result == wayFront || !g.tm && g.status > 0 && g.status != http.StatusMisdirectedRequest
}

func (a *API) testAll(c *gate.Call, ask pqAsk, p *pqSetting, stay []string) []pqFailed {
	var goals []*wayGoal
	if p.own.State == routes.WayOpen {
		for _, point := range p.own.Points {
			for _, host := range p.own.Hosts {
				goals = append(goals, &wayGoal{name: tmName, host: host, point: point, tm: true})
			}
		}
	}
	for _, s := range p.sites {
		if slices.Contains(stay, s.ID) {
			name, _, _ := strings.Cut(s.ID, "@")
			for _, host := range s.Hosts {
				goals = append(goals, &wayGoal{id: s.ID, name: name, host: host, point: p.way.PointOf(host)})
			}
		}
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), testTime)
	defer cancel()
	for try := 0; try < testTries; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(testPause):
			}
		}
		open := slices.DeleteFunc(slices.Clone(goals), (*wayGoal).passed)
		if len(open) == 0 || ctx.Err() != nil {
			break
		}
		together(len(open), func(i int) { a.testOne(ctx, c, ask, p, open[i]) })
	}
	failed := []pqFailed{}
	for _, g := range goals {
		if !g.passed() {
			failed = append(failed, pqFailed{g.id, g.name, g.host, g.result, i18n.Render(g.said(), c.T())})
		}
	}
	return failed
}

func linkTakes(c *gate.Call, p *pqSetting) bool {
	if p.data.ag == nil || !slices.Contains(p.own.Hosts, readiness.CleanHost(hostOfURL(p.data.ag.URL))) {
		return true
	}
	u, err := url.Parse(strings.TrimSpace(p.data.ag.URL))
	if err != nil || u.Scheme != "https" {
		return err == nil
	}
	return quantumHandshake(c.Request().Context(), net.JoinHostPort(u.Hostname(), cmp.Or(u.Port(), "443")), u.Hostname()) == "accepted"
}

func (g *wayGoal) said() *i18n.Spec {
	switch g.result {
	case wayMoved:
		return why("Traefik refuses the request (421)")
	case wayNo:
		return why("An older device is refused")
	case wayCert:
		return why("It cannot be tested, because Traefik asks for a client certificate")
	}
	if g.status > 0 {
		return why("It could not be tested, the answer was HTTP %(status)s", i18n.Param{Key: "status", Value: int64(g.status)})
	}
	return why("It could not be tested, Traefik Manager got no connection to this address")
}

func (a *API) testOne(ctx context.Context, c *gate.Call, ask pqAsk, p *pqSetting, g *wayGoal) {
	ports, name := p.portsOf(g.point, ask.port), g.host+"."
	if p.data.ag != nil {
		if u, err := url.Parse(strings.TrimSpace(p.data.ag.URL)); err == nil && g.host == readiness.CleanHost(hostOfURL(p.data.ag.URL)) {
			ports, name = []string{cmp.Or(u.Port(), "443")}, g.host
		}
	}
	path := "/"
	if g.tm {
		path = ""
	}
	g.result, g.status = wayUnknown, 0
	if address := a.probeAddress(p, g.point); address != "" {
		g.result, g.status = wayRequest(ctx, "https", address, g.host, c.BasePath(), path)
	}
	for _, port := range ports {
		if g.result == wayUnknown && g.status == 0 {
			g.result, g.status = wayRequest(ctx, "https", net.JoinHostPort(name, port), g.host, c.BasePath(), path)
		}
	}
	if g.tm && p.data.ag != nil && g.status == http.StatusNotFound {
		g.result = wayFront
	}
}

func (p *pqSetting) portsOf(point, asked string) (ports []string) {
	add := func(port string) {
		if n, err := strconv.Atoi(port); err == nil && n > 0 && n <= 65535 && !slices.Contains(ports, port) {
			ports = append(ports, port)
		}
	}
	if p.here {
		add(asked)
	}
	for _, m := range p.points {
		if settings.PyStr(inside(m, "name")) == point {
			text, _, _ := strings.Cut(settings.PyStr(inside(m, "address")), "/")
			if _, port, err := net.SplitHostPort(text); err == nil {
				add(port)
			}
		}
	}
	add("443")
	return ports
}

func serviceOf(r readiness.Router) string {
	if strings.Contains(r.Service, "@") {
		return r.Service
	}
	_, provider, _ := strings.Cut(r.Name, "@")
	return r.Service + "@" + provider
}

func (a *API) liveList(c *gate.Call, ag *agentcfg.Agent, kind string) (out []yamlrt.Map) {
	var all []any
	if ag == nil {
		all, _ = a.client(c).GetAll(c.Request().Context(), "/api/http/"+kind, nil).Value.([]any)
	} else {
		body, _ := a.agentAnswer(c, ag, "/api/traefik/"+kind, routes.NewBudget())
		v, _ := body.Get("http")
		all, _ = v.([]any)
	}
	for _, item := range all {
		if m, isMap := item.(yamlrt.Map); isMap {
			out = append(out, m)
		}
	}
	return out
}

func (a *API) servicesHere(c *gate.Call, ag *agentcfg.Agent) map[string][]string {
	urls := map[string][]string{}
	for _, m := range a.liveList(c, ag, "services") {
		name := settings.PyStr(inside(m, "name"))
		servers, _ := inside(m, "loadBalancer", "servers").([]any)
		for _, s := range servers {
			server, _ := s.(yamlrt.Map)
			if v, _ := server.Get("url"); v != nil {
				urls[name] = append(urls[name], settings.PyStr(v))
			}
		}
	}
	return urls
}

type lead struct {
	url        *url.URL
	hosts      []string
	mine, here bool
}

func (a *API) leadingHere(c *gate.Call, d *readinessData, used []string, services map[string][]string) (here []string) {
	if d.ag != nil {
		return nil
	}
	at, leads := map[string]int{}, []*lead{}
	for _, r := range readiness.RealNames(d.in.Routers) {
		hosts := cleanHosts(readiness.ReachOf(r.Rule).Hosts...)
		if r.Proto != "http" || !r.TLS || len(hosts) == 0 {
			continue
		}
		for _, address := range services[serviceOf(r)] {
			i, known := at[address]
			if !known {
				u, err := url.Parse(address)
				if err != nil || u.Scheme != "http" && u.Scheme != "https" {
					continue
				}
				i = len(leads)
				at[address], leads = i, append(leads, &lead{url: u, mine: strings.Contains(address, "traefik-manager") || u.Port() == "5000"})
			}
			leads[i].hosts = union(leads[i].hosts, hosts)
			leads[i].mine = leads[i].mine || slices.ContainsFunc(hosts, func(h string) bool { return slices.Contains(used, h) })
		}
	}
	own := ownNames()
	ctx, cancel := context.WithTimeout(c.Request().Context(), leadWait)
	defer cancel()
	together(len(leads), func(i int) { leads[i].ask(ctx, own, c.BasePath()) })
	for _, l := range leads {
		if l.here {
			here = union(here, l.hosts)
		}
	}
	return here
}

func (l *lead) ask(ctx context.Context, own map[string]bool, base string) {
	host := l.url.Hostname()
	if !l.mine && !own[host] {
		if net.ParseIP(host) != nil {
			return
		}
		list, _ := net.DefaultResolver.LookupHost(ctx, host)
		if !slices.ContainsFunc(list, func(ip string) bool { return own[ip] }) {
			return
		}
	}
	port := cmp.Or(l.url.Port(), map[string]string{"https": "443", "http": "80"}[l.url.Scheme])
	result, _ := wayRequest(ctx, l.url.Scheme, net.JoinHostPort(host, port), host, base, "")
	l.here = result == wayOK
}

func ownNames() map[string]bool {
	out := map[string]bool{"localhost": true}
	if name, err := os.Hostname(); err == nil {
		out[name] = true
	}
	addresses, _ := net.InterfaceAddrs()
	for _, a := range addresses {
		if n, isNet := a.(*net.IPNet); isNet {
			out[n.IP.String()] = true
		}
	}
	return out
}

func (a *API) liveEntryPoints(c *gate.Call, ag *agentcfg.Agent) (list []yamlrt.Map) {
	var all []any
	if ag == nil {
		all, _ = a.client(c).GetAll(c.Request().Context(), "/api/entrypoints", nil).Value.([]any)
	} else if resp, err := a.agentClient(ag).Reach.Send(c.Request().Context(), ag.Request("GET", "/api/traefik/entrypoints", nil)); err == nil && resp.Status == http.StatusOK && len(resp.Body) <= maxLiveAnswerSize {
		v, _ := agentcfg.DecodeJSON(resp.Body)
		all, _ = v.([]any)
	}
	for _, item := range all {
		if m, isMap := item.(yamlrt.Map); isMap {
			list = append(list, m)
		}
	}
	return list
}

func inside(m yamlrt.Map, keys ...string) (v any) {
	v = m
	for _, k := range keys {
		block, _ := v.(yamlrt.Map)
		v, _ = block.Get(k)
	}
	return v
}

func pointsOf(list []yamlrt.Map) (out []routes.EntryPoint) {
	for _, m := range list {
		tls, has := inside(m, "http", "tls").(yamlrt.Map)
		options, _ := inside(tls, "options").(string)
		out = append(out, routes.EntryPoint{Name: settings.PyStr(inside(m, "name")), TLS: has, Options: options})
	}
	return out
}

func idleSeconds(list []yamlrt.Map, points []string) int {
	most := 0
	for _, m := range list {
		if len(points) > 0 && !slices.Contains(points, settings.PyStr(inside(m, "name"))) {
			continue
		}
		if d, err := time.ParseDuration(settings.PyStr(inside(m, "transport", "respondingTimeouts", "idleTimeout"))); err == nil {
			most = max(most, int(d.Seconds()))
		}
	}
	return cmp.Or(most, idleDefault)
}

type wayMark struct {
	made  time.Time
	used  bool
	proxy bool
}

type wayMarks struct {
	mu   sync.Mutex
	list map[string]*wayMark
}

func (m *wayMarks) make(now time.Time) string {
	mark := randomHex()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.list == nil {
		m.list = map[string]*wayMark{}
	}
	for k, v := range m.list {
		if now.Sub(v.made) > marksAge || len(m.list) >= marksKept && len(m.list) > 0 && now.Sub(v.made) > time.Minute {
			delete(m.list, k)
		}
	}
	if len(m.list) < marksKept {
		m.list[mark] = &wayMark{made: now}
	}
	return mark
}

func (m *wayMarks) use(mark string, proxy bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	found := m.list[mark]
	if found == nil {
		return false
	}
	found.used, found.proxy = true, proxy
	return true
}

func (m *wayMarks) take(mark string) *wayMark {
	m.mu.Lock()
	defer m.mu.Unlock()
	found := m.list[mark]
	if found == nil || !found.used {
		return nil
	}
	copied := *found
	return &copied
}

var frontHeaders = []string{"CF-Ray", "CF-Connecting-IP", "CDN-Loop", "Via", "True-Client-IP", "Fastly-Client-IP", "X-Azure-FDID", "X-Amz-Cf-Id"}

func behindProxy(h http.Header) bool {
	return slices.ContainsFunc(frontHeaders, func(k string) bool { return h.Get(k) != "" }) || strings.Contains(strings.Join(h.Values("X-Forwarded-For"), ","), ",")
}

func (a *API) pqMark(c *gate.Call, mark string) (gate.Reply, bool) {
	if mark == "new" {
		return jsonReply(200, map[string]any{"ok": true, "mark": a.marks.make(a.now())})
	}
	if !a.marks.use(mark, behindProxy(c.Request().Header)) {
		return jsonReply(404, map[string]any{"ok": false, "error": "unknown mark"})
	}
	return jsonReply(200, map[string]any{"ok": true})
}

func (a *API) markedCurve(c *gate.Call, ask pqAsk, after int64) string {
	found := a.marks.take(ask.mark)
	if found == nil || found.proxy || found.made.Unix() < after {
		return probeUnknown
	}
	for try := 0; try < testTries; try++ {
		if try > 0 {
			time.Sleep(time.Second)
		}
		if lines, ok := a.markedLines(c, ask.server); ok {
			if curve, reason := curveOfMark(lines, ask.mark); reason != "not_in_log" {
				return curve
			}
		}
	}
	return probeUnknown
}

func (a *API) markedLines(c *gate.Call, server string) ([]string, bool) {
	if server == "" {
		if a.LogLines == nil {
			return nil, false
		}
		return a.LogLines(c, markLines)
	}
	ag, ok := a.agentByID(c, server)
	if !ok || ag == nil {
		return nil, false
	}
	body, status := a.agentAnswer(c, ag, "/api/traefik/logs?lines="+strconv.Itoa(markLines), routes.NewBudget())
	v, _ := body.Get("lines")
	list, isList := v.([]any)
	if status != http.StatusOK || !isList {
		return nil, false
	}
	var out []string
	for _, l := range list {
		out = append(out, settings.PyStr(l))
	}
	return out, true
}

func curveOfMark(lines []string, mark string) (browser, reason string) {
	for i := len(lines) - 1; i >= 0; i-- {
		if !strings.Contains(lines[i], mark) {
			continue
		}
		var line struct{ TLSCurve, TLSVersion, RequestPath string }
		if json.Unmarshal([]byte(lines[i]), &line) != nil {
			return probeUnknown, "not_json"
		}
		if !strings.Contains(line.RequestPath, mark) {
			continue
		}
		switch pqlog.KindName(line.TLSCurve) {
		case "pq":
			return "pq", ""
		case "classic":
			return "classic", ""
		}
		if line.TLSVersion == "1.0" || line.TLSVersion == "1.1" || line.TLSVersion == "1.2" {
			return "classic", ""
		}
		return probeUnknown, "no_field"
	}
	return probeUnknown, "not_in_log"
}
