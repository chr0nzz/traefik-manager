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
	wayTests   = 6
	leadWait   = 3 * time.Second
	leadAtOnce = 32
	marksKept  = 100
	marksAge   = 10 * time.Minute
	markLines  = 400
)

type wayTest struct {
	Host   string `json:"host"`
	Point  string `json:"entryPoint"`
	Result string `json:"result"`
	Status int    `json:"status"`
}

func wayPassed(tests []wayTest) bool {
	return len(tests) > 0 && !slices.ContainsFunc(tests, func(t wayTest) bool { return t.Result != wayOK && t.Result != wayFront })
}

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

func wayRequest(ctx context.Context, scheme, dial, host, base string) (result string, status int) {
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://"+host+base+wayPath+token, nil)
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

func (a *API) testWay(c *gate.Call, ask pqAsk, p *pqSetting) []wayTest {
	out := []wayTest{}
	if p.own.State != routes.WayOpen {
		return out
	}
	for _, point := range p.own.Points {
		for _, host := range p.own.Hosts {
			if len(out) < wayTests {
				out = append(out, wayTest{Host: host, Point: point, Result: wayUnknown})
			}
		}
	}
	port := ask.port
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		port = "443"
	}
	agentHost, agentPort := "", "443"
	if p.data.ag != nil {
		if u, err := url.Parse(strings.TrimSpace(p.data.ag.URL)); err == nil {
			agentHost, agentPort = readiness.CleanHost(hostOfURL(p.data.ag.URL)), cmp.Or(u.Port(), agentPort)
		}
	}
	ctx := c.Request().Context()
	together(len(out), func(i int) {
		t, at, name := &out[i], port, out[i].Host+"."
		if t.Host == agentHost {
			at, name = agentPort, t.Host
		}
		if address := a.probeAddress(p, t.Point); address != "" {
			t.Result, t.Status = wayRequest(ctx, "https", address, t.Host, c.BasePath())
		}
		if t.Result == wayUnknown && t.Status == 0 {
			t.Result, t.Status = wayRequest(ctx, "https", net.JoinHostPort(name, at), t.Host, c.BasePath())
		}
		if t.Host == agentHost && t.Status == http.StatusNotFound {
			t.Result = wayFront
		}
	})
	return out
}

func (a *API) servicesHere(c *gate.Call) map[string][]string {
	list, _ := a.client(c).GetAll(c.Request().Context(), "/api/http/services", nil).Value.([]any)
	urls := map[string][]string{}
	for _, item := range list {
		m, _ := item.(yamlrt.Map)
		name, _ := m.Get("name")
		lb, _ := m.Get("loadBalancer")
		block, _ := lb.(yamlrt.Map)
		servers, _ := block.Get("servers")
		each, _ := servers.([]any)
		for _, s := range each {
			server, _ := s.(yamlrt.Map)
			if v, _ := server.Get("url"); v != nil {
				urls[settings.PyStr(name)] = append(urls[settings.PyStr(name)], settings.PyStr(v))
			}
		}
	}
	return urls
}

type lead struct {
	url          *url.URL
	hosts        []string
	mine         bool
	here, silent bool
}

func (a *API) leadingHere(c *gate.Call, d *readinessData, used []string) (here, silent []string) {
	if d.ag != nil {
		return nil, nil
	}
	services, at, leads := a.servicesHere(c), map[string]int{}, []*lead{}
	for _, r := range readiness.RealNames(d.in.Routers) {
		name := r.Service
		if _, provider, _ := strings.Cut(r.Name, "@"); !strings.Contains(name, "@") {
			name += "@" + provider
		}
		hosts := cleanHosts(readiness.ReachOf(r.Rule).Hosts...)
		if r.Proto != "http" || !r.TLS || len(hosts) == 0 {
			continue
		}
		for _, address := range services[name] {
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
		} else if l.silent {
			silent = union(silent, l.hosts)
		}
	}
	return here, slices.DeleteFunc(silent, func(h string) bool { return slices.Contains(here, h) || slices.Contains(used, h) })
}

func (l *lead) ask(ctx context.Context, own map[string]bool, base string) {
	host := l.url.Hostname()
	if !l.mine && !own[host] {
		if net.ParseIP(host) != nil {
			return
		}
		list, err := net.DefaultResolver.LookupHost(ctx, host)
		if !slices.ContainsFunc(list, func(ip string) bool { return own[ip] }) {
			l.silent = err != nil && ctx.Err() != nil
			return
		}
	}
	port := cmp.Or(l.url.Port(), map[string]string{"https": "443", "http": "80"}[l.url.Scheme])
	result, status := wayRequest(ctx, l.url.Scheme, net.JoinHostPort(host, port), host, base)
	l.here, l.silent = result == wayOK, result == wayUnknown && status == 0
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
		return jsonReply(200, map[string]any{"ok": true, "mark": a.marks.make(time.Now())})
	}
	if !a.marks.use(mark, behindProxy(c.Request().Header)) {
		return jsonReply(404, map[string]any{"ok": false, "error": "unknown mark"})
	}
	return jsonReply(200, map[string]any{"ok": true})
}

func (a *API) pqCurve(c *gate.Call, ask pqAsk, mark string) (gate.Reply, bool) {
	browser, reason := probeUnknown, "not_seen"
	if found := a.marks.take(mark); found != nil {
		if found.proxy {
			reason = "proxy"
		} else if lines, ok := a.markedLines(c, ask.server); !ok {
			reason = "no_log"
		} else {
			browser, reason = curveOfMark(lines, mark)
		}
	}
	return jsonReply(200, map[string]any{"ok": true, "browser": browser, "reason": reason})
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
