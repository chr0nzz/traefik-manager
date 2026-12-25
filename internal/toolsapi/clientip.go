package toolsapi

import (
	"net/http"
	"net/netip"
	"strings"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

func prefixes(list ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(list))
	for i, p := range list {
		out[i] = netip.MustParsePrefix(p)
	}
	return out
}

var (
	cgnat     = netip.MustParsePrefix("100.64.0.0/10")
	linkLocal = prefixes("169.254.0.0/16", "fe80::/10")
	private   = prefixes("0.0.0.0/8", "10.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12", "192.0.0.0/24",
		"192.0.0.170/31", "192.0.2.0/24", "192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24",
		"240.0.0.0/4", "255.255.255.255/32", "::1/128", "::/128", "64:ff9b:1::/48", "100::/64", "2001::/23",
		"2001:db8::/32", "2002::/16", "3fff::/20", "fc00::/7", "fe80::/10")
	notPrivate = prefixes("192.0.0.9/32", "192.0.0.10/32", "2001:1::1/128", "2001:1::2/128", "2001:3::/32",
		"2001:4:112::/48", "2001:20::/28", "2001:30::/28")
)

func in(list []netip.Prefix, a netip.Addr) bool {
	for _, p := range list {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func parseIP(raw string) (netip.Addr, bool) {
	if base, zone, has := strings.Cut(raw, "%"); has && (zone == "" || strings.Contains(zone, "%") || !strings.Contains(base, ":")) {
		return netip.Addr{}, false
	}
	a, err := netip.ParseAddr(raw)
	return a, err == nil
}

func classify(raw string) string {
	a, ok := parseIP(settings.PyStrip(raw))
	if !ok {
		return "unknown"
	}
	v4 := a.Is4()
	a = a.WithZone("").Unmap()
	switch {
	case a.IsLoopback():
		return "loopback"
	case in(linkLocal, a):
		return "link-local"
	case v4 && cgnat.Contains(a):
		return "cgnat"
	case in(private, a) && !in(notPrivate, a):
		return "private"
	}
	return "public"
}

var forwarded = []string{"X-Forwarded-For", "X-Real-IP", "CF-Connecting-IP", "X-Forwarded-Proto", "X-Forwarded-Host"}

func latin1(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		b.WriteRune(rune(s[i]))
	}
	return b.String()
}

func (a *API) clientIP(c *gate.Call) (gate.Reply, bool) {
	peer := c.Peer()
	trusted := c.TrustedProxies()
	headers := map[string]any{}
	for _, name := range forwarded {
		v := strings.Join(c.Request().Header[http.CanonicalHeaderKey(name)], ",")
		headers[name] = latin1(v)
	}
	chain := []any{}
	effective := c.Remote()
	classes := map[string]any{effective: classify(effective), peer: classify(peer)}
	for _, p := range strings.Split(headers["X-Forwarded-For"].(string), ",") {
		if p = settings.PyStrip(p); p != "" {
			chain = append(chain, p)
			classes[p] = classify(p)
		}
	}
	list := make([]any, len(trusted))
	for i, n := range trusted {
		list[i] = n
	}
	return gate.JSONReply(200, map[string]any{
		"effective_ip":        effective,
		"effective_class":     classes[effective],
		"socket_peer":         peer,
		"socket_peer_class":   classes[peer],
		"headers":             headers,
		"forwarded_for_chain": chain,
		"proxy_hops":          int64(c.ProxyHops()),
		"proxy_trusted":       c.PeerTrusted(),
		"trusted_proxies":     list,
		"classes":             classes,
	}), true
}
