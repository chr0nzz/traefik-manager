package routes

import (
	"encoding/json"
	"math"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const maxShownText = 1 << 20

func asPlainValue(v any, room *int) any {
	if *room--; *room < 0 {
		stop("a value too large to be shown as text")
	}
	switch x := v.(type) {
	case *Dict:
		out := make(yamlrt.Map, len(x.Keys))
		for i, k := range x.Keys {
			*room -= len(k)
			out[i] = yamlrt.Item{Key: k, Value: asPlainValue(x.M[k], room)}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = asPlainValue(e, room)
		}
		return out
	case string:
		*room -= len(x)
	}
	return v
}

func ShownText(v any) string { return showStr(v) }

func showStr(v any) string {
	switch x := v.(type) {
	case *Dict, []any:
		if text, ok := shownWithin(x, maxShownText); ok {
			return text
		}
		return "..."
	}
	return settings.PyStr(v)
}

func shownWithin(v any, room int) (text string, ok bool) {
	var err error
	func() {
		defer guard(&err, nil)
		text = settings.PyStr(asPlainValue(v, &room))
	}()
	return text, err == nil
}

func showTrue(v any) bool {
	switch x := v.(type) {
	case *Dict:
		return x.Len() > 0
	case map[string]any:
		return len(x) > 0
	}
	return settings.Truthy(v)
}

func showText(v any) string {
	if v == nil {
		return ""
	}
	return showStr(v)
}

func showItems(v any) []any {
	switch v.(type) {
	case []any, *Dict, string:
		return iterate(v)
	}
	return nil
}

func showFirst(v any) any {
	if list, ok := v.([]any); ok && len(list) > 0 {
		return list[0]
	}
	if s, ok := v.(string); ok && s != "" {
		return index0(s)
	}
	return nil
}

func showGet(d *Dict, k any, def any) any {
	if s, ok := k.(string); ok {
		return d.GetOr(s, def)
	}
	return def
}

func showEq(a, b any) bool {
	if fa, ok := showNumber(a); ok {
		fb, ok := showNumber(b)
		return ok && fa == fb
	}
	switch x := a.(type) {
	case nil:
		return b == nil
	case string:
		y, ok := b.(string)
		return ok && x == y
	case []any:
		y, ok := b.([]any)
		return ok && slices.EqualFunc(x, y, showEq)
	case *Dict:
		y, ok := b.(*Dict)
		if !ok || x.Len() != y.Len() {
			return false
		}
		for _, k := range x.Keys {
			if e, has := y.Get(k); !has || !showEq(x.M[k], e) {
				return false
			}
		}
		return true
	}
	return false
}

func showNumber(v any) (float64, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int64:
		return float64(x), true
	case float64:
		return x, true
	case json.Number:
		f, _ := x.Float64()
		return f, true
	}
	return 0, false
}

func showIn(list any, item any) bool {
	switch c := list.(type) {
	case []any:
		for _, e := range c {
			if showEq(e, item) {
				return true
			}
		}
	case *Dict:
		s, ok := item.(string)
		return ok && c.Has(s)
	}
	return false
}

func sendable(v any) (any, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsInf(x, 0) || math.IsNaN(x) {
			return settings.PyStr(x), true
		}
	case *Dict:
		var out *Dict
		for _, k := range x.Keys {
			if e, changed := sendable(x.M[k]); changed {
				if out == nil {
					out = x.Copy()
				}
				out.M[k] = e
			}
		}
		if out != nil {
			return out, true
		}
	case []any:
		var out []any
		for i, e := range x {
			if e, changed := sendable(e); changed {
				if out == nil {
					out = append([]any(nil), x...)
				}
				out[i] = e
			}
		}
		if out != nil {
			return out, true
		}
	}
	return v, false
}

func sendableRow(row map[string]any) map[string]any {
	for k, v := range row {
		if e, changed := sendable(v); changed {
			row[k] = e
		}
	}
	return row
}

func dumpPlain(v any) string {
	room := MaxFileBytes
	plain := asPlainValue(v, &room)
	b, err := yamlrt.Marshal(plain)
	if err != nil {
		return showStr(v)
	}
	text := string(b)
	if _, isDict := v.(*Dict); isDict || text == "" || strings.ContainsRune("'\"|>-[", rune(text[0])) {
		return text
	}
	return text + "...\n"
}
