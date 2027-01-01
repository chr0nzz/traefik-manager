package reach

import (
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
)

const notStrong = "the address does not offer post-quantum encryption"

type NotStrongError struct{}

func (*NotStrongError) Error() string { return notStrong }

func IsNotStrong(err error) bool {
	var refused *NotStrongError
	return errors.As(err, &refused)
}

var strongCurves = map[tls.CurveID]bool{514: true, 4587: true, 4588: true, 4589: true}

func strong(cs tls.ConnectionState) bool {
	return cs.Version >= tls.VersionTLS13 && strongCurves[cs.CurveID]
}

func (r *Response) Strong() bool { return r.TLS != nil && strong(*r.TLS) }

func (r *Response) Curve() string {
	if r.TLS == nil || r.TLS.CurveID == 0 {
		return ""
	}
	return r.TLS.CurveID.String()
}

func (g *HTTPGetter) tlsProxies() map[string]bool {
	proxy, out := g.Proxy, map[string]bool{}
	if proxy == nil {
		proxy = http.ProxyFromEnvironment
	}
	for _, probe := range []string{"http://reach.invalid/", "https://reach.invalid/"} {
		req, _ := http.NewRequest(http.MethodGet, probe, nil)
		if u, err := proxy(req); err == nil && u != nil && u.Scheme == "https" && net.ParseIP(u.Hostname()) == nil {
			out[strings.ToLower(u.Hostname())] = true
		}
	}
	return out
}

func (g *HTTPGetter) onlyStrong(cfg *tls.Config) *tls.Config {
	cfg, proxies := cfg.Clone(), g.tlsProxies()
	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		if strong(cs) || proxies[strings.ToLower(cs.ServerName)] {
			return nil
		}
		return &NotStrongError{}
	}
	return cfg
}

func (g *HTTPGetter) mayBeStrong(u *url.URL) bool {
	return u.Scheme == "https" && !g.tlsProxies()[strings.ToLower(u.Hostname())]
}
