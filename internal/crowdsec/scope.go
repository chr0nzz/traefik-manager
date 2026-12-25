package crowdsec

import (
	"net/netip"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	ScopeIP    = "Ip"
	ScopeRange = "Range"
)

func BanTarget(value string) (target, scope string, ok bool) {
	if !strings.Contains(value, "/") {
		at, err := netip.ParseAddr(value)
		return value, ScopeIP, err == nil && at.Zone() == ""
	}
	p, err := netip.ParsePrefix(value)
	switch {
	case err != nil:
		return value, ScopeIP, false
	case p.IsSingleIP():
		return value[:strings.IndexByte(value, '/')], ScopeIP, true
	}
	return value, ScopeRange, true
}

func scoped(v any) any {
	m, ok := v.(yamlrt.Map)
	if !ok || get(m, "scope") != ScopeIP {
		return v
	}
	value, _ := get(m, "value").(string)
	if !strings.Contains(value, "/") {
		return v
	}
	if _, scope, ok := BanTarget(value); !ok || scope != ScopeRange {
		return v
	}
	return with(m, "scope", ScopeRange)
}

func with(m yamlrt.Map, key string, v any) yamlrt.Map {
	out := append(yamlrt.Map(nil), m...)
	for i := range out {
		if out[i].Key == key {
			out[i].Value = v
		}
	}
	return out
}

func scopedRows(rows []any) []any {
	for i := range rows {
		rows[i] = scoped(rows[i])
	}
	return rows
}

func scopedAlerts(rows []any) []any {
	for i, a := range rows {
		m, ok := a.(yamlrt.Map)
		if !ok {
			continue
		}
		if source, ok := get(m, "source").(yamlrt.Map); ok {
			m = with(m, "source", scoped(source))
		}
		if held, ok := get(m, "decisions").([]any); ok {
			m = with(m, "decisions", scopedRows(append([]any(nil), held...)))
		}
		rows[i] = m
	}
	return rows
}
