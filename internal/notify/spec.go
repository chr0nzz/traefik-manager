package notify

import (
	"math"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func IsSpec(v any) bool {
	m, ok := v.(yamlrt.Map)
	if !ok {
		return false
	}
	_, isStr := get(m, "id").(string)
	return isStr
}

func StoredSpec(v any) (*i18n.Spec, bool) {
	if !IsSpec(v) {
		return nil, false
	}
	m := v.(yamlrt.Map)
	s := &i18n.Spec{ID: get(m, "id").(string)}
	switch ctx := get(m, "ctx").(type) {
	case nil:
	case string:
		s.Ctx = ctx
	default:
		return nil, false
	}
	switch p := get(m, "plural").(type) {
	case nil:
	case string:
		s.Plural = &p
		switch n := get(m, "n").(type) {
		case nil, bool, int64:
			s.N = n
		default:
			return nil, false
		}
	default:
		return nil, false
	}
	params := get(m, "params")
	if !settings.Truthy(params) {
		return s, true
	}
	pm, ok := params.(yamlrt.Map)
	if !ok {
		return nil, false
	}
	for _, it := range pm {
		value := it.Value
		switch x := value.(type) {
		case nil, string, bool, int64:
		case float64:
			if math.IsInf(x, 0) || math.IsNaN(x) {
				return nil, false
			}
		default:
			sub, ok := StoredSpec(value)
			if !ok {
				return nil, false
			}
			value = sub
		}
		s.Params = append(s.Params, i18n.Param{Key: it.Key, Value: value})
	}
	return s, true
}
