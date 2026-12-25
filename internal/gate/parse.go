package gate

import (
	"net/netip"
	"strings"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

func parseQSL(qs string) [][2]string {
	var out [][2]string
	for _, field := range strings.Split(qs, "&") {
		if field == "" {
			continue
		}
		name, value, _ := strings.Cut(field, "=")
		out = append(out, [2]string{i18n.QueryText(name), i18n.QueryText(value)})
	}
	return out
}

func formFields(body []byte) (Form, bool) {
	if !utf8.Valid(body) {
		return nil, false
	}
	return parseQSL(string(body)), true
}

func queryFirst(raw, name string) (string, bool) {
	for _, field := range strings.Split(raw, "&") {
		key, value, _ := strings.Cut(field, "=")
		if field != "" && i18n.QueryText(key) == name {
			return i18n.QueryText(value), true
		}
	}
	return "", false
}

type trustedProxies struct {
	all  bool
	nets []netip.Prefix

	ignored []string
}

const (
	TrustedDefaultV1     = "v1"
	TrustedDefaultNarrow = "narrow"
	v1TrustedProxies     = "127.0.0.0/8,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,fc00::/7,fe80::/10,100.64.0.0/10"
	narrowTrustedProxies = "127.0.0.0/8,::1/128,172.16.0.0/12"
)

func DefaultTrustedProxies(mode string) string {
	if strings.TrimSpace(mode) == TrustedDefaultNarrow {
		return narrowTrustedProxies
	}
	return v1TrustedProxies
}

func parseTrusted(raw, mode string) *trustedProxies {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = DefaultTrustedProxies(mode)
	}
	if raw == "*" {
		return &trustedProxies{all: true}
	}
	t := &trustedProxies{}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if p, ok := parseNetwork(part); ok {
			t.nets = append(t.nets, p)
		} else {
			t.ignored = append(t.ignored, part)
		}
	}
	return t
}

func TrustedList(raw, mode string) (list, ignored []string) {
	t := parseTrusted(raw, mode)
	return t.list(), t.ignored
}

func (t *trustedProxies) contains(host string) bool {
	if t.all {
		return true
	}
	host, _, _ = strings.Cut(host, "%")
	a, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, n := range t.nets {
		if n.Contains(a) {
			return true
		}
	}
	return false
}
