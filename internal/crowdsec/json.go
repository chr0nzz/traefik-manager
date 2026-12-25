package crowdsec

import (
	"encoding/json"
	"math"
	"math/big"
	"sort"
	"strconv"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func plainASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c > 0x7e || c == '"' || c == '\\' {
			return false
		}
	}
	return true
}

func AppendJSON(b []byte, v any, sorted bool) ([]byte, error) {
	switch x := v.(type) {
	case string:
		if plainASCII(x) {
			return append(append(append(b, '"'), x...), '"'), nil
		}
	case int64:
		return strconv.AppendInt(b, x, 10), nil
	case []any:
		b = append(b, '[')
		for i, e := range x {
			if i > 0 {
				b = append(b, ',')
			}
			var err error
			if b, err = AppendJSON(b, e, sorted); err != nil {
				return nil, err
			}
		}
		return append(b, ']'), nil
	case yamlrt.Map:
		if sorted && !sort.SliceIsSorted(x, func(i, j int) bool { return x[i].Key < x[j].Key }) {
			x = append(yamlrt.Map(nil), x...)
			sort.SliceStable(x, func(i, j int) bool { return x[i].Key < x[j].Key })
		}
		b = append(b, '{')
		for i, it := range x {
			if i > 0 {
				b = append(b, ',')
			}
			var err error
			if b, err = AppendJSON(b, it.Key, sorted); err != nil {
				return nil, err
			}
			if b, err = AppendJSON(append(b, ':'), it.Value, sorted); err != nil {
				return nil, err
			}
		}
		return append(b, '}'), nil
	}
	out, err := auth.PyJSON(v)
	if err != nil {
		return nil, err
	}
	return append(b, out...), nil
}

func get(v any, k string) any {
	m, ok := v.(yamlrt.Map)
	if !ok {
		return nil
	}
	x, _ := m.Get(k)
	return x
}

func isMap(v any) bool { _, ok := v.(yamlrt.Map); return ok }

func Field(v any, k string) any { return get(v, k) }

func text(v any) string {
	if !settings.Truthy(v) {
		return ""
	}
	return settings.PyStr(v)
}

func Text(v any) string { return text(v) }

func number(v any) (float64, bool) {
	var f float64
	switch x := v.(type) {
	case int64:
		return float64(x), true
	case float64:
		f = x
	case json.Number:
		var err error
		if f, err = strconv.ParseFloat(string(x), 64); err != nil {
			return 0, false
		}
	default:
		return 0, false
	}
	return f, !math.IsNaN(f) && !math.IsInf(f, 0)
}

func newer(a, b any) bool {
	x, xi := a.(int64)
	y, yi := b.(int64)
	if xi && yi {
		return x > y
	}
	f, _ := number(a)
	g, _ := number(b)
	return f > g
}

func ByNewest(rows []any) {
	sort.SliceStable(rows, func(i, j int) bool { return newer(get(rows[i], "id"), get(rows[j], "id")) })
}

func Integer(v any) (*big.Int, bool) {
	switch x := v.(type) {
	case int64:
		return big.NewInt(x), true
	case json.Number:
		return new(big.Int).SetString(string(x), 10)
	}
	return nil, false
}
