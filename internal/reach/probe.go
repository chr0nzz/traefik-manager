package reach

import (
	"context"
	"errors"
	"math"
	"net/url"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/version"
)

const (
	HealthTimeout = 5 * time.Second
	PoolWorkers   = 6
)

var (
	unreachableCodes = map[int]bool{502: true, 503: true, 504: true}
	noHeadCodes      = map[int]bool{405: true, 501: true}
	downKinds        = map[string]bool{"closed": true, "refused": true, "no_route": true, "network": true, "reset": true}
	headDropped      = map[string]bool{"closed": true, "reset": true}
	unknownKinds     = map[string]bool{"dns": true, "read_timeout": true, "timeout": true}
)

type Prober struct {
	Client *Client
	Ctx    context.Context
	Clock  func() float64
	T      *i18n.Translations
	Alone  bool
	mu     sync.Mutex
}

func MonotonicClock() func() float64 {
	start := time.Now()
	return func() float64 { return time.Since(start).Seconds() }
}

func (p *Prober) now() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.Clock()
}

func (p *Prober) ctx() context.Context {
	if p.Ctx == nil {
		return context.Background()
	}
	return p.Ctx
}

func (p *Prober) SSRFOK(target string) bool { return p.allowed(WithFullName(p.ctx()), target) }

func (p *Prober) allowed(ctx context.Context, target string) bool {
	if p.Alone {
		return CheckTarget(ctx, p.Client.Resolver, target) == Allowed
	}
	return SSRFOK(ctx, p.Client.Resolver, target)
}

type answer struct {
	ms       int64
	code     int
	location string
}

func (p *Prober) send(method, target string, full bool) (*Response, error) {
	return p.Client.Send(p.ctx(), &Request{Method: method, URL: target, Timeout: HealthTimeout, Insecure: true, NoBody: true, FullName: full,
		Header: map[string]string{"User-Agent": version.UserAgent() + " (health check)"}})
}

func (p *Prober) answer(resp *Response, t0 float64) answer {
	ms := int64(math.RoundToEven((p.now() - t0) * 1000))
	return answer{ms: ms, code: resp.Status, location: resp.Location}
}

func (p *Prober) get(target string, full bool) (answer, error) {
	t0 := p.now()
	resp, err := p.send("GET", target, full)
	if err != nil {
		return answer{}, err
	}
	return p.answer(resp, t0), nil
}

func (p *Prober) head(target string, full bool) (answer, error) {
	t0 := p.now()
	resp, err := p.send("HEAD", target, full)
	if err != nil {
		if !headDropped[Kind(err)] {
			return answer{}, err
		}
		return p.get(target, full)
	}
	a := p.answer(resp, t0)
	if !unreachableCodes[a.code] && !noHeadCodes[a.code] {
		return a, nil
	}
	retried, err := p.get(target, full)
	if err != nil {
		return a, nil
	}
	if unreachableCodes[retried.code] || noHeadCodes[retried.code] {
		return a, nil
	}
	return retried, nil
}

func classify(err error) string {
	kind := Kind(err)
	if downKinds[kind] {
		return "down"
	}
	if unknownKinds[kind] {
		return "unknown"
	}
	return "down"
}

func downWhy(err error) string {
	if kind := Kind(err); downKinds[kind] {
		return kind
	}
	return "unreachable"
}

type why struct {
	kind   string
	detail any
}

func (p *Prober) backend(fallback string) (string, map[string]any, why) {
	if fallback == "" || !IsHTTP(fallback) || !p.allowed(p.ctx(), fallback) {
		return "unknown", nil, why{kind: "no_address"}
	}
	a, err := p.head(fallback, false)
	if err != nil {
		verdict := classify(err)
		if verdict == "down" {
			return verdict, nil, why{kind: downWhy(err)}
		}
		return verdict, nil, why{kind: "error", detail: p.failure(err, fallback)}
	}
	if unreachableCodes[a.code] {
		return "down", nil, why{kind: "answered", detail: int64(a.code)}
	}
	return "up", map[string]any{"ok": true, "latency_ms": a.ms, "status_code": int64(a.code), "via_target": true}, why{}
}

func (p *Prober) BackendState(target string) string {
	verdict, _, _ := p.backend(target)
	return verdict
}

type Pool struct {
	Up, Total int
	Down      []string
}

func (p *Prober) PoolHealth(urls []string) *Pool {
	var clean []string
	for _, u := range urls {
		if IsHTTP(u) {
			clean = append(clean, u)
		}
	}
	if len(clean) < 2 {
		return nil
	}
	verdicts := make([]string, len(clean))
	workers := min(PoolWorkers, len(clean))
	next := make(chan int)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				verdicts[i] = p.BackendState(clean[i])
			}
		}()
	}
	for i := range clean {
		next <- i
	}
	close(next)
	wg.Wait()
	out := &Pool{Total: len(clean)}
	for i, v := range verdicts {
		switch v {
		case "unknown":
			return nil
		case "up":
			out.Up++
		default:
			out.Down = append(out.Down, clean[i])
		}
	}
	return out
}

func PoolResult(pool *Pool) map[string]any {
	state := "up"
	if pool.Up == 0 {
		state = "down"
	} else if pool.Up < pool.Total {
		state = "degraded"
	}
	out := map[string]any{"ok": pool.Up > 0, "state": state, "source": "servers",
		"servers": map[string]any{"up": int64(pool.Up), "total": int64(pool.Total)}}
	if len(pool.Down) > 0 {
		down := make([]any, len(pool.Down))
		for i, d := range pool.Down {
			down[i] = d
		}
		out["down_servers"] = down
	}
	return out
}

func RedirectTargetHost(base string, code int, location string) string {
	if !redirects[code] || location == "" {
		return ""
	}
	b, err := pyurl.Parse(base)
	if err != nil {
		return ""
	}
	here, _ := b.Hostname()
	l, err := pyurl.Parse(location)
	if err != nil {
		return ""
	}
	scheme := l.Scheme
	if scheme == "" {
		scheme = b.Scheme
	}
	var to string
	switch {
	case scheme != b.Scheme || (scheme != "http" && scheme != "https"):
		to, _ = l.Hostname()
	case l.Netloc != "":
		joined, err := pyurl.Parse(pyurl.Unsplit(pyurl.Split{Scheme: scheme, Netloc: l.Netloc, Path: l.Path, Query: l.Query, Fragment: l.Fragment}))
		if err != nil {
			return ""
		}
		to, _ = joined.Hostname()
	default:
		to = here
	}
	if to != "" && to != here {
		return to
	}
	return ""
}

func (p *Prober) msg(id string, params ...i18n.Param) any {
	if spec := (&i18n.Spec{ID: id, Params: params}); !p.Alone {
		return i18n.Render(spec, p.T)
	} else {
		return spec
	}
}

func (p *Prober) failure(err error, target string) any {
	if !p.Alone {
		return FailureText(err, target, p.T)
	}
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		err = wrapped.Err
	}
	if spec := FailureReason(err, target); spec != nil {
		return spec
	}
	return FailureText(err, target, p.T)
}

func (p *Prober) redirectReason(host string, w why) any {
	h := i18n.Param{Key: "host", Value: host}
	const lead = "The proxy redirected to %(host)s before reaching the backend, "
	switch w.kind {
	case "refused":
		return p.msg(lead+"and the backend refused the connection", h)
	case "no_route":
		return p.msg(lead+"and the backend is unreachable (no route to host)", h)
	case "network":
		return p.msg(lead+"and the backend is unreachable (network unreachable)", h)
	case "reset":
		return p.msg(lead+"and the backend reset the connection", h)
	case "closed":
		return p.msg(lead+"and the backend closed the connection without answering", h)
	case "no_address":
		return p.msg(lead+"and the backend has no address to check", h)
	case "error":
		return p.msg(lead+"and the backend could not be reached from Traefik Manager (%(error)s)", h, i18n.Param{Key: "error", Value: w.detail})
	case "answered":
		return p.msg(lead+"and the backend answered %(code)s", h, i18n.Param{Key: "code", Value: w.detail})
	}
	return p.msg(lead+"and the backend is unreachable", h)
}

func (p *Prober) Probe(target, fallback string) map[string]any {
	return p.probe(target, fallback, true)
}

func (p *Prober) ProbeProxy(target string) map[string]any { return p.probe(target, "", false) }

func (p *Prober) probe(target, fallback string, backend bool) map[string]any {
	a, err := p.head(target, true)
	if err != nil {
		if _, alt, _ := p.backend(fallback); alt != nil {
			return alt
		}
		return map[string]any{"ok": false, "error": p.failure(err, target), "latency_ms": nil}
	}
	code := int64(a.code)
	if unreachableCodes[a.code] {
		if _, alt, _ := p.backend(fallback); alt != nil {
			return alt
		}
		return map[string]any{"ok": false, "latency_ms": a.ms, "status_code": code,
			"error": p.msg("The proxy answered %(code)s, the backend is not reachable", i18n.Param{Key: "code", Value: code})}
	}
	if authHost := RedirectTargetHost(target, a.code, a.location); backend && authHost != "" {
		verdict, alt, w := p.backend(fallback)
		if alt != nil {
			return alt
		}
		if verdict == "down" {
			return map[string]any{"ok": false, "latency_ms": a.ms, "status_code": code, "error": p.redirectReason(authHost, w)}
		}
		return map[string]any{"ok": true, "latency_ms": a.ms, "status_code": code, "unverified": true, "note": p.redirectReason(authHost, w)}
	}
	return map[string]any{"ok": true, "latency_ms": a.ms, "status_code": code}
}
