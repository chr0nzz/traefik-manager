package gate

import (
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
)

func peerHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (c *Call) Peer() string      { return peerHost(c.q.r) }
func (c *Call) PeerTrusted() bool { return c.q.g.trusted.contains(c.Peer()) }
func (c *Call) ProxyHops() int    { return c.q.g.hops }

func (c *Call) TrustedProxies() []string { return c.q.g.trusted.list() }

func (t *trustedProxies) list() []string {
	if t.all {
		return []string{"*"}
	}
	out := make([]string, 0, len(t.nets))
	for _, n := range t.nets {
		out = append(out, n.String())
	}
	return out
}

func parseNetwork(part string) (netip.Prefix, bool) {
	addr, mask, hasMask := strings.Cut(part, "/")
	a, err := netip.ParseAddr(addr)
	if err != nil {
		return netip.Prefix{}, false
	}
	bits := a.BitLen()
	if hasMask {
		n, ok := prefixLength(mask, a.Is4())
		if !ok || n > bits {
			return netip.Prefix{}, false
		}
		bits = n
	}
	p := netip.PrefixFrom(a.WithZone(""), bits).Masked()
	return p, p.IsValid()
}

func prefixLength(mask string, v4 bool) (int, bool) {
	digits := mask != ""
	for i := 0; i < len(mask); i++ {
		digits = digits && mask[i] >= '0' && mask[i] <= '9'
	}
	if digits {
		n, err := strconv.Atoi(mask)
		return n, err == nil
	}
	m, err := netip.ParseAddr(mask)
	if err != nil || !v4 || !m.Is4() {
		return 0, false
	}
	b := m.As4()
	v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	for n := 0; n <= 32; n++ {
		if v == ^uint32(0)<<(32-n) {
			return n, true
		}
	}
	for n := 0; n <= 32; n++ {
		if v == ^(^uint32(0) << (32 - n)) {
			return n, true
		}
	}
	return 0, false
}
