package routesapi

import (
	"context"
	"crypto/rand"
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
	pqOnlyPath = "/api/post-quantum-only"

	wayOK      = "ok"
	wayFront   = "front"
	wayMoved   = "misdirected"
	wayNo      = "refused"
	wayUnknown = "unknown"

	wayWait    = 4 * time.Second
	wayTests   = 6
	leadTests  = 12
	wayLookups = 40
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

func isTM(status int, body []byte) bool {
	var said struct {
		OK   *bool `json:"ok"`
		Auth bool  `json:"auth_required"`
	}
	return json.Unmarshal(body, &said) == nil && said.OK != nil && (status == http.StatusUnauthorized && said.Auth || status == http.StatusOK && *said.OK)
}

func wayRequest(ctx context.Context, scheme, dial, host, base string) (result string, status int) {
	ctx, cancel := context.WithTimeout(ctx, wayWait)
	defer cancel()
	tr := &http.Transport{DisableKeepAlives: true, ForceAttemptHTTP2: true, TLSHandshakeTimeout: wayWait,
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, dial)
		},
		TLSClientConfig: &tls.Config{ServerName: host, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12, CurvePreferences: []tls.CurveID{tls.X25519, tls.CurveP256, tls.CurveP384}}}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://"+host+base+pqOnlyPath+"?way=1", nil)
	if err != nil {
		return wayUnknown, 0
	}
	req.Header.Set("User-Agent", version.UserAgent())
	resp, err := tr.RoundTrip(req)
	if err != nil {
		var alert tls.AlertError
		if errors.As(err, &alert) || strings.Contains(err.Error(), "remote error: tls:") {
			return wayNo, 0
		}
		return wayUnknown, 0
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	switch {
	case resp.StatusCode == http.StatusMisdirectedRequest:
		return wayMoved, resp.StatusCode
	case isTM(resp.StatusCode, body):
		return wayOK, resp.StatusCode
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode >= 500:
		return wayUnknown, resp.StatusCode
	}
	return wayFront, resp.StatusCode
}

func (a *API) testWay(c *gate.Call, ask pqAsk, p *pqSetting) []wayTest {
	out := []wayTest{}
	if p.own.State != ownOpen {
		return out
	}
	port := ask.port
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		port = "443"
	}
	agentHost := ""
	if p.data.ag != nil {
		agentHost = readiness.CleanHost(hostOfURL(p.data.ag.URL))
	}
	for _, point := range p.own.Points {
		address := a.probeAddress(c, p.settings, p.data.ag, point)
		for _, host := range p.own.Hosts {
			if len(out) >= wayTests {
				return out
			}
			t := wayTest{Host: host, Point: point, Result: wayUnknown}
			if address != "" {
				t.Result, t.Status = wayRequest(c.Request().Context(), "https", address, host, c.BasePath())
			}
			if t.Result == wayUnknown && t.Status == 0 {
				at := port
				if host == agentHost {
					if u, err := url.Parse(strings.TrimSpace(p.data.ag.URL)); err == nil {
						at = "443"
						if u.Port() != "" {
							at = u.Port()
						}
					}
				}
				t.Result, t.Status = wayRequest(c.Request().Context(), "https", net.JoinHostPort(host, at), host, c.BasePath())
				if host == agentHost && t.Status == http.StatusNotFound || host == agentHost && t.Result == wayFront {
					t.Result = wayFront
				}
			}
			out = append(out, t)
		}
	}
	return out
}

func (a *API) leadingHere(c *gate.Call, d *readinessData, used []string) []string {
	if d.ag != nil {
		return nil
	}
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
	serviceOf := func(r readiness.Router) []string {
		name := r.Service
		if !strings.Contains(name, "@") {
			_, provider, _ := strings.Cut(r.Name, "@")
			name += "@" + provider
		}
		return urls[name]
	}
	mine := map[string]bool{}
	for _, r := range d.in.Routers {
		if slices.ContainsFunc(cleanHosts(readiness.ReachOf(r.Rule).Hosts...), func(h string) bool { return slices.Contains(used, h) }) {
			for _, u := range serviceOf(r) {
				mine[u] = true
			}
		}
	}
	own := ownNames()
	answers, looked := map[string]bool{}, map[string]bool{}
	var hosts []string
	for _, r := range readiness.RealNames(d.in.Routers) {
		if r.Proto != "http" || !r.TLS {
			continue
		}
		for _, u := range serviceOf(r) {
			parsed, err := url.Parse(u)
			if err != nil || !mine[u] && !strings.Contains(u, "traefik-manager") && parsed.Port() != "5000" && !isOwn(c.Request().Context(), parsed.Hostname(), own, looked) {
				continue
			}
			yes, asked := answers[u]
			if !asked && len(answers) < leadTests {
				yes = answersAsTM(c.Request().Context(), parsed, c.BasePath())
				answers[u] = yes
			}
			if yes {
				hosts = union(hosts, readiness.ReachOf(r.Rule).Hosts)
			}
		}
	}
	return cleanHosts(hosts...)
}

func isOwn(ctx context.Context, host string, own, looked map[string]bool) bool {
	if own[host] {
		return true
	}
	if known, done := looked[host]; done || len(looked) >= wayLookups || net.ParseIP(host) != nil {
		return known
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	list, _ := net.DefaultResolver.LookupHost(ctx, host)
	looked[host] = slices.ContainsFunc(list, func(ip string) bool { return own[ip] })
	return looked[host]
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

func answersAsTM(ctx context.Context, u *url.URL, base string) bool {
	port := u.Port()
	if port == "" {
		port = map[string]string{"https": "443"}[u.Scheme]
		if port == "" {
			port = "80"
		}
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	result, _ := wayRequest(ctx, u.Scheme, net.JoinHostPort(u.Hostname(), port), u.Hostname(), base)
	return result == wayOK
}

func (a *API) idleSeconds(c *gate.Call, ag *agentcfg.Agent, points []string) int {
	var list []any
	if ag != nil {
		if body, status := a.agentRaw(c, ag, "/api/traefik/entrypoints"); status == http.StatusOK {
			list, _ = body.([]any)
		}
	} else {
		list, _ = a.client(c).GetAll(c.Request().Context(), "/api/entrypoints", nil).Value.([]any)
	}
	most := 0
	for _, item := range list {
		m, _ := item.(yamlrt.Map)
		if name, _ := m.Get("name"); len(points) > 0 && !slices.Contains(points, settings.PyStr(name)) {
			continue
		}
		for _, k := range []string{"transport", "respondingTimeouts"} {
			v, _ := m.Get(k)
			m, _ = v.(yamlrt.Map)
		}
		v, _ := m.Get("idleTimeout")
		if d, err := time.ParseDuration(settings.PyStr(v)); err == nil {
			most = max(most, int(d.Seconds()))
		}
	}
	if most == 0 {
		return idleDefault
	}
	return most
}

func (a *API) agentRaw(c *gate.Call, ag *agentcfg.Agent, path string) (any, int) {
	resp, err := a.agentClient(ag).Reach.Send(c.Request().Context(), ag.Request("GET", path, nil))
	if err != nil || len(resp.Body) > maxLiveAnswerSize {
		return nil, 0
	}
	v, _ := agentcfg.DecodeJSON(resp.Body)
	return v, resp.Status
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
	raw := make([]byte, 16)
	rand.Read(raw)
	mark := hex.EncodeToString(raw)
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
