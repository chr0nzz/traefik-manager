package reach

import "net/netip"

var (
	v4LinkLocal = netip.MustParsePrefix("169.254.0.0/16")
	v4Multicast = netip.MustParsePrefix("224.0.0.0/4")
	v4Reserved  = netip.MustParsePrefix("240.0.0.0/4")
	v6LinkLocal = netip.MustParsePrefix("fe80::/10")
	v6Multicast = netip.MustParsePrefix("ff00::/8")
	v6Reserved  = []netip.Prefix{
		netip.MustParsePrefix("::/8"), netip.MustParsePrefix("100::/8"), netip.MustParsePrefix("200::/7"),
		netip.MustParsePrefix("400::/6"), netip.MustParsePrefix("800::/5"), netip.MustParsePrefix("1000::/4"),
		netip.MustParsePrefix("4000::/3"), netip.MustParsePrefix("6000::/3"), netip.MustParsePrefix("8000::/3"),
		netip.MustParsePrefix("a000::/3"), netip.MustParsePrefix("c000::/3"), netip.MustParsePrefix("e000::/4"),
		netip.MustParsePrefix("f000::/5"), netip.MustParsePrefix("f800::/6"), netip.MustParsePrefix("fe00::/9"),
	}
)

func Blocked(a netip.Addr) bool {
	a = a.WithZone("")
	if a.Is4In6() {
		a = a.Unmap()
	}
	if a.Is4() {
		return v4LinkLocal.Contains(a) || v4Multicast.Contains(a) || v4Reserved.Contains(a) || a == netip.IPv4Unspecified()
	}
	if v6LinkLocal.Contains(a) || v6Multicast.Contains(a) || a == netip.IPv6Unspecified() {
		return true
	}
	for _, p := range v6Reserved {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
