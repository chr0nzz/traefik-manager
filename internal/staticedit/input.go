package staticedit

import (
	"encoding/json"
	"math/big"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

const maxDigits = 4300

var (
	durationForm = regexp.MustCompile(`^(\d+(\.\d+)?(ns|us|µs|ms|s|m|h))+$`)
	addressForm  = regexp.MustCompile(`^(?:(\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9._-]*):)?(\d{1,5})(?:/([tT][cC][pP]|[uU][dD][pP]))?$`)
	codeForm     = regexp.MustCompile(`^\d{3}(-\d{3})?$`)
	rateForm     = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)
)

type payload struct{ m yamlrt.Map }

func (p payload) get(key string, def any) any {
	if v, ok := p.m.Get(key); ok {
		return v
	}
	return def
}

func (p payload) has(key string) bool {
	_, ok := p.m.Get(key)
	return ok
}

func (p payload) on(key string, def bool) bool { return settings.Truthy(p.get(key, def)) }

func (p payload) text(key string) string { return settings.PyStrip(settings.PyStr(p.get(key, ""))) }

func (p payload) orText(key string) string {
	v := p.get(key, "")
	if !settings.Truthy(v) {
		return ""
	}
	return settings.PyStrip(settings.PyStr(v))
}

func (p payload) words(key string) []string { return words(settings.PyStr(p.get(key, ""))) }

func words(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || settings.PyIsSpace(r) })
}

func digits(s string) bool {
	if s == "" || len(s) > maxDigits {
		return false
	}
	return strings.Trim(s, "0123456789") == ""
}

func whole(s string) any {
	n, _ := new(big.Int).SetString(s, 10)
	if n.IsInt64() {
		return n.Int64()
	}
	return json.Number(n.String())
}

func duration(s string) bool { return digits(s) || durationForm.MatchString(s) }

func durationValue(s string) any {
	if digits(s) {
		return whole(s)
	}
	return s
}

func strs(list []string) []any {
	out := make([]any, len(list))
	for i, s := range list {
		out[i] = s
	}
	return out
}

func doubleQuoted(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s, Style: yaml.DoubleQuotedStyle}
}

type listener struct {
	host  string
	port  int
	proto string
}

func parseAddress(s string) (*listener, bool) {
	m := addressForm.FindStringSubmatch(s)
	if m == nil {
		return nil, false
	}
	port, _ := strconv.Atoi(m[2])
	return &listener{host: m[1], port: port, proto: strings.ToLower(m[3])}, true
}

func normalAddress(s string) (string, bool) {
	l, ok := parseAddress(s)
	if !ok || l.port < 1 || l.port > 65535 {
		return "", false
	}
	if l.proto != "" {
		l.proto = "/" + l.proto
	}
	return l.host + ":" + strconv.Itoa(l.port) + l.proto, true
}

func network(s string) (netip.Prefix, bool) {
	s = settings.PyStrip(s)
	if strings.Contains(s, "%") {
		return netip.Prefix{}, false
	}
	host, mask, cut := strings.Cut(s, "/")
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Prefix{}, false
	}
	bits := addr.BitLen()
	if cut {
		n, ok := prefixLength(mask, addr)
		if !ok {
			return netip.Prefix{}, false
		}
		bits = n
	}
	return netip.PrefixFrom(addr, bits).Masked(), true
}

func prefixLength(mask string, addr netip.Addr) (int, bool) {
	if mask != "" && strings.Trim(mask, "0123456789") == "" {
		n, err := strconv.Atoi(mask)
		return n, err == nil && n <= addr.BitLen()
	}
	m, err := netip.ParseAddr(mask)
	if !addr.Is4() || err != nil || !m.Is4() {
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

func cidrList(raw any) []string {
	var parts []string
	if l, ok := raw.([]any); ok {
		for _, x := range l {
			parts = append(parts, settings.PyStr(x))
		}
	} else if settings.Truthy(raw) {
		parts = words(settings.PyStr(raw))
	}
	out := []string{}
	for _, p := range parts {
		if p = settings.PyStrip(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func badCIDRs(list []string) []string {
	bad := []string{}
	for _, c := range list {
		if _, ok := network(c); !ok {
			bad = append(bad, c)
		}
	}
	return bad
}
