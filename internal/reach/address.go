package reach

import (
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
)

var (
	nameHost    = regexp.MustCompile(`^[A-Za-z0-9_](?:[A-Za-z0-9_.-]*[A-Za-z0-9_])?\.?$`)
	numberLabel = regexp.MustCompile(`^(?:0[xX][0-9a-fA-F]*|[0-9]+)$`)
)

func usableHost(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	labels := strings.Split(strings.TrimSuffix(host, "."), ".")
	return nameHost.MatchString(host) && !strings.Contains(host, "..") && !numberLabel.MatchString(labels[len(labels)-1])
}

func quoteLogin(login string) string {
	var b strings.Builder
	for i := 0; i < len(login); i++ {
		c := login[i]
		escaped := c == '%' && i+2 < len(login) && isHex(login[i+1]) && isHex(login[i+2])
		if escaped || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~!$&'()*+,;=:", c) >= 0 {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func plainEscapes(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]) {
			n, _ := strconv.ParseUint(s[i+1:i+3], 16, 8)
			if c := byte(n); c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0 {
				b.WriteByte(c)
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func Address(raw string) (*url.URL, bool) {
	raw = strings.TrimLeft(raw, " \t\r\n")
	if !IsHTTP(raw) || strings.ContainsRune(raw, '\\') {
		return nil, false
	}
	scheme, rest, _ := strings.Cut(raw, "://")
	authority, tail := rest, ""
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		authority, tail = rest[:i], rest[i:]
	}
	login, host := "", authority
	if i := strings.LastIndexByte(authority, '@'); i >= 0 {
		login, host = quoteLogin(authority[:i])+"@", authority[i+1:]
	}
	if inner, isIPv6 := strings.CutPrefix(host, "["); isIPv6 {
		addr, port, closed := strings.Cut(inner, "]")
		ip, zone, zoned := strings.Cut(addr, "%")
		if a, err := netip.ParseAddr(ip); err != nil || !a.Is6() || !closed {
			return nil, false
		}
		if zone = strings.TrimPrefix(zone, "25"); zoned {
			if !nameHost.MatchString(zone) {
				return nil, false
			}
			ip += "%25" + zone
		}
		host = "[" + ip + "]" + port
	} else {
		name, port, _ := strings.Cut(host, ":")
		ascii, err := idna.Lookup.ToASCII(name)
		if err != nil {
			ascii = name
		}
		if host = ascii; port != "" {
			host += ":" + port
		}
	}
	u, err := url.Parse(scheme + "://" + login + host + plainEscapes(tail))
	if err != nil || !usableHost(u.Hostname()) {
		return nil, false
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return nil, false
		}
		u.Host = strings.TrimSuffix(u.Host, p) + strconv.Itoa(n)
	}
	return u, true
}

func Usable(raw string) bool {
	_, ok := Address(raw)
	return ok
}

func HostOf(raw string) string {
	u, ok := Address(raw)
	if !ok {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func (r *Request) useLogin() {
	if r.Auth || r.Header["Authorization"] != "" {
		return
	}
	u, ok := Address(r.URL)
	if !ok || u.User == nil {
		return
	}
	if pass, given := u.User.Password(); given {
		r.User, r.Pass, r.Auth = u.User.Username(), pass, true
	}
}

func withoutLogin(u *url.URL) string {
	if u.User == nil {
		return u.String()
	}
	c := *u
	c.User = nil
	return strings.Replace(c.String(), "://", "://***@", 1)
}
