package reach

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/net/http/httpproxy"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/version"
)

const (
	MaxRedirectHops = 5
	Timeout         = 5 * time.Second
	MaxBody         = 8 << 20
)

var redirects = map[int]bool{301: true, 302: true, 303: true, 307: true, 308: true}

type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

type Response struct {
	Status   int
	Reason   string
	Location string
	URL      string
	Body     []byte
	Header   http.Header
	TLS      *tls.ConnectionState
}

type Getter interface {
	Get(ctx context.Context, target string) (*Response, error)
}

var ErrTooLarge = errors.New("response too large")

type BlockedError struct{ Spec *i18n.Spec }

func (e *BlockedError) Error() string { return i18n.Render(e.Spec, i18n.Null) }

var (
	dnsLabel  = `[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?`
	hostName  = regexp.MustCompile(`^` + dnsLabel + `(\.` + dnsLabel + `)*$`)
	numericy  = regexp.MustCompile(`(?i)^[0-9a-fx.]+$`)
	pathChars = regexp.MustCompile(`^(/[A-Za-z0-9._~!$&'()*+,;=:@-]*)*$`)
	refChars  = regexp.MustCompile(`^(/([A-Za-z0-9._~!$&'()*+,;=:@-]|%[0-9A-Fa-f]{2})*)*(\?([A-Za-z0-9._~!$&'()*+,;=:@/?-]|%[0-9A-Fa-f]{2})*)?$`)
)

type Parsed struct {
	Scheme string
	Host   string
	Port   string
	Rest   string
}

func (p Parsed) String() string {
	out := p.Scheme + "://" + hostPort(p.Host, p.Port) + p.Rest
	return out
}

func hostPort(host, port string) string {
	h := host
	if strings.Contains(host, ":") {
		h = "[" + host + "]"
	}
	if port != "" {
		h += ":" + port
	}
	return h
}

func parse(raw string, rest *regexp.Regexp) (Parsed, bool) {
	scheme, after, ok := strings.Cut(raw, "://")
	if !ok || (scheme != "http" && scheme != "https") {
		return Parsed{}, false
	}
	authority, tail := after, ""
	if i := strings.IndexAny(after, "/?#"); i >= 0 {
		authority, tail = after[:i], after[i:]
	}
	if !rest.MatchString(tail) {
		return Parsed{}, false
	}
	host, port := authority, ""
	if strings.HasPrefix(authority, "[") {
		end := strings.Index(authority, "]")
		if end < 0 {
			return Parsed{}, false
		}
		host = authority[1:end]
		after := authority[end+1:]
		if after != "" {
			if !strings.HasPrefix(after, ":") {
				return Parsed{}, false
			}
			port = after[1:]
		}
		a, err := netip.ParseAddr(host)
		if err != nil || !a.Is6() || a.Zone() != "" || a.String() != host {
			return Parsed{}, false
		}
	} else {
		if i := strings.LastIndex(authority, ":"); i >= 0 {
			host, port = authority[:i], authority[i+1:]
		}
		if a, err := netip.ParseAddr(host); err == nil {
			if !a.Is4() || a.String() != host {
				return Parsed{}, false
			}
		} else if !hostName.MatchString(host) || numericy.MatchString(host) {
			return Parsed{}, false
		}
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
			return Parsed{}, false
		}
	}
	return Parsed{Scheme: scheme, Host: host, Port: port, Rest: tail}, true
}

func ParseStrict(raw string) (Parsed, bool) { return parse(raw, pathChars) }

func parseRef(raw string) (Parsed, bool) { return parse(raw, refChars) }

func IsHTTP(raw string) bool {
	return strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://")
}

func SSRFOK(ctx context.Context, r Resolver, raw string) bool {
	u, ok := Address(raw)
	if !ok {
		return false
	}
	addrs, err := r.LookupNetIP(ctx, "ip", u.Hostname())
	if err != nil || len(addrs) == 0 {
		return false
	}
	for _, a := range addrs {
		if Blocked(a) {
			return false
		}
	}
	return true
}

type Target int

const (
	Unresolved Target = iota
	Refused
	Allowed
)

func CheckTarget(ctx context.Context, r Resolver, raw string) Target {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" {
		return Refused
	}
	addrs, err := r.LookupNetIP(ctx, "ip", u.Hostname())
	if err != nil || len(addrs) == 0 {
		return Unresolved
	}
	for _, a := range addrs {
		if Blocked(a) {
			return Refused
		}
	}
	return Allowed
}

var schemeName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*$`)

var locationChars = regexp.MustCompile(`^([A-Za-z0-9._~!$&'()*+,;=:@/?-]|%[0-9A-Fa-f]{2})+$`)

func Join(base, loc string) (string, bool) {
	if !locationChars.MatchString(loc) {
		return "", false
	}
	if scheme, rest, ok := strings.Cut(loc, ":"); ok && schemeName.MatchString(scheme) && strings.HasPrefix(strings.ToLower(scheme), "http") {
		if (scheme != "http" && scheme != "https") || !strings.HasPrefix(rest, "//") {
			return "", false
		}
	}
	b, err := url.Parse(base)
	if err != nil {
		return "", false
	}
	l, err := url.Parse(loc)
	if err != nil {
		return "", false
	}
	out := b.ResolveReference(l).String()
	if IsHTTP(out) {
		if _, ok := parseRef(out); !ok {
			return "", false
		}
	}
	return out, true
}

func requestURL(target string) string {
	p, ok := parseRef(target)
	if !ok {
		if u, usable := Address(target); usable {
			if u.Path == "" {
				u.Path = "/"
			}
			return u.String()
		}
		return target
	}
	if p.Rest == "" || strings.HasPrefix(p.Rest, "?") {
		p.Rest = "/" + p.Rest
	}
	p.Rest = plainEscapes(p.Rest)
	return p.String()
}

type Client struct {
	Getter   Getter
	Resolver Resolver
}

func blocked(id, target string) *BlockedError {
	return &BlockedError{Spec: &i18n.Spec{ID: id, Params: []i18n.Param{{Key: "url", Value: pyurl.MaskLogin(target)}}}}
}

func (c *Client) SafeGet(ctx context.Context, raw string) (*Response, error) {
	target := raw
	for hop := 0; hop <= MaxRedirectHops; hop++ {
		if !IsHTTP(target) {
			return nil, blocked("%(url)s is not an http(s) address", target)
		}
		if !SSRFOK(ctx, c.Resolver, target) {
			return nil, blocked("%(url)s is not an allowed address", target)
		}
		resp, err := c.Getter.Get(ctx, requestURL(target))
		if err != nil {
			return nil, err
		}
		if !redirects[resp.Status] || resp.Location == "" {
			return resp, nil
		}
		next, ok := Join(target, resp.Location)
		if !ok {
			return nil, blocked("%(url)s is not an allowed address", resp.Location)
		}
		target = next
	}
	return nil, &BlockedError{Spec: tooManyRedirects(raw)}
}

func notAllowed(target string) *i18n.Spec {
	return &i18n.Spec{ID: "%(url)s is not an allowed address", Params: []i18n.Param{{Key: "url", Value: target}}}
}

func tooManyRedirects(raw string) *i18n.Spec {
	plural := "%(url)s redirected more than %(num)d times"
	return &i18n.Spec{ID: "%(url)s redirected more than %(num)d time", Plural: &plural,
		N: int64(MaxRedirectHops), Params: []i18n.Param{{Key: "url", Value: raw}, {Key: "num", Value: int64(MaxRedirectHops)}}}
}

func HTTPError(r *Response) string {
	switch {
	case r.Status >= 400 && r.Status < 500:
		return strconv.Itoa(r.Status) + " Client Error: " + r.Reason + " for url: " + r.URL
	case r.Status >= 500 && r.Status < 600:
		return strconv.Itoa(r.Status) + " Server Error: " + r.Reason + " for url: " + r.URL
	}
	return ""
}

type ProxyFunc func(*http.Request) (*url.URL, error)

func ProxyFrom(getenv func(string) string) ProxyFunc {
	either := func(upper, lower string) string {
		if v := getenv(upper); v != "" {
			return v
		}
		return getenv(lower)
	}
	pick := (&httpproxy.Config{
		HTTPProxy:  either("HTTP_PROXY", "http_proxy"),
		HTTPSProxy: either("HTTPS_PROXY", "https_proxy"),
		NoProxy:    either("NO_PROXY", "no_proxy"),
	}).ProxyFunc()
	return func(req *http.Request) (*url.URL, error) { return pick(req.URL) }
}

type HTTPGetter struct {
	Client     *http.Client
	UserAgent  string
	Proxy      ProxyFunc
	variantsMu sync.Mutex
	variants   map[variantKey]*http.Client
	customs    []customClient
}

func (g *HTTPGetter) Get(ctx context.Context, target string) (*Response, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	ua := g.UserAgent
	if ua == "" {
		ua = version.UserAgent()
	}
	req.Header.Set("User-Agent", ua)
	req = g.viaProxy(req)
	resp, err := g.Client.Do(req)
	if err == nil && resp.StatusCode == http.StatusMisdirectedRequest {
		resp, err = onceMore(g.Client, g.clientFor(false, false, true, false, false, Timeout), req, resp)
	}
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > MaxBody {
		return nil, ErrTooLarge
	}
	reason := strings.TrimSpace(strings.TrimPrefix(resp.Status, strconv.Itoa(resp.StatusCode)))
	return &Response{Status: resp.StatusCode, Reason: reason, Location: resp.Header.Get("Location"),
		URL: withoutLogin(req.URL), Body: body, Header: resp.Header}, nil
}

func proxyHosts(proxy ProxyFunc) map[string]bool {
	out := map[string]bool{}
	for _, probe := range []string{"http://reach.invalid/", "https://reach.invalid/"} {
		req, _ := http.NewRequest(http.MethodGet, probe, nil)
		if u, err := proxy(req); err == nil && u != nil {
			port := u.Port()
			if port == "" {
				port = map[string]string{"http": "80", "https": "443", "socks5": "1080"}[u.Scheme]
			}
			out[net.JoinHostPort(u.Hostname(), port)] = true
		}
	}
	return out
}

func rootCAs(getenv func(string) string) *x509.CertPool {
	path := strings.TrimSpace(getenv("REQUESTS_CA_BUNDLE"))
	if path == "" || strings.TrimSpace(getenv("SSL_CERT_FILE")) != "" {
		return nil
	}
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil
	}
	return pool
}

type viaProxyKey struct{}

func (g *HTTPGetter) viaProxy(req *http.Request) *http.Request {
	proxy := g.Proxy
	if proxy == nil {
		proxy = http.ProxyFromEnvironment
	}
	u, err := proxy(req)
	if err != nil || u == nil {
		return req
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443", "socks5": "1080"}[u.Scheme]
	}
	return req.WithContext(context.WithValue(req.Context(), viaProxyKey{}, net.JoinHostPort(u.Hostname(), port)))
}

func NewHTTPClient(getenv func(string) string) *http.Client {
	if getenv == nil {
		getenv = os.Getenv
	}
	return newHTTPClient(getenv, proxyHosts(http.ProxyFromEnvironment))
}

func newHTTPClient(getenv func(string) string, proxies map[string]bool) *http.Client {
	return clientVia(getenv, http.ProxyFromEnvironment, proxies)
}

func clientVia(getenv func(string) string, proxy ProxyFunc, proxies map[string]bool) *http.Client {
	dialer := &net.Dialer{Timeout: Timeout}
	dialer.Control = func(network, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		a, err := netip.ParseAddr(host)
		if err != nil || Blocked(a) {
			return &BlockedError{Spec: &i18n.Spec{ID: "%(url)s is not an allowed address", Params: []i18n.Param{{Key: "url", Value: address}}}}
		}
		return nil
	}
	direct := dialer.DialContext
	plain := &net.Dialer{Timeout: Timeout}
	tr := &http.Transport{
		Proxy: proxy,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if via, _ := ctx.Value(viaProxyKey{}).(string); via == address && proxies[address] {
				return withTimeout(ctx, plain).DialContext(ctx, network, address)
			}
			address = fullAddress(ctx, address)
			if t := dialTimeout(ctx); t != dialer.Timeout {
				return withTimeout(ctx, dialer).DialContext(ctx, network, address)
			}
			return direct(ctx, network, address)
		},
		TLSHandshakeTimeout:   Timeout,
		ResponseHeaderTimeout: Timeout,
		TLSClientConfig:       &tls.Config{RootCAs: rootCAs(getenv), MinVersion: tls.VersionTLS12},
	}
	return &http.Client{
		Transport:     tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func withTimeout(ctx context.Context, d *net.Dialer) *net.Dialer {
	c := *d
	c.Timeout = dialTimeout(ctx)
	return &c
}

func Default() *Client {
	return &Client{
		Getter:   &HTTPGetter{Client: NewHTTPClient(nil)},
		Resolver: systemNames{net.DefaultResolver},
	}
}

func NewClient(getenv func(string) string) *Client {
	proxy := ProxyFrom(getenv)
	return &Client{
		Getter:   &HTTPGetter{Client: clientVia(getenv, proxy, proxyHosts(proxy)), Proxy: proxy},
		Resolver: systemNames{net.DefaultResolver},
	}
}
