package routes

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

var ErrUndecided = errors.New("routes: v1 answers this")

type bail struct {
	why, broken string
	body        bool
	spec        *i18n.Spec
}

func stop(why string) { panic(bail{why: why}) }

func stopBody(why string) { panic(bail{why: why, body: true}) }

func stopBroken(src string) { panic(bail{why: "not one document", broken: syntaxError(src)}) }

func guard(err *error, why *string) {
	if r := recover(); r != nil {
		b, ok := r.(bail)
		if !ok {
			panic(r)
		}
		*err = ErrUndecided
		if why != nil {
			*why = b.why
		}
	}
}

type Dict struct {
	Keys     []string
	M        map[string]any
	node     *yaml.Node
	keyNodes map[string]*yaml.Node
	src      map[string]*yaml.Node
}

func NewDict() *Dict { return &Dict{M: map[string]any{}} }

func (d *Dict) Len() int {
	if d == nil {
		return 0
	}
	return len(d.Keys)
}

func (d *Dict) Get(k string) (any, bool) {
	if d == nil {
		return nil, false
	}
	v, ok := d.M[k]
	return v, ok
}

func (d *Dict) Has(k string) bool {
	_, ok := d.Get(k)
	return ok
}

func (d *Dict) GetOr(k string, def any) any {
	if v, ok := d.Get(k); ok {
		return v
	}
	return def
}

func (d *Dict) Set(k string, v any) {
	if _, ok := d.M[k]; !ok {
		d.Keys = append(d.Keys, k)
	}
	d.M[k] = v
}

func (d *Dict) SetDefault(k string, v any) {
	if _, ok := d.M[k]; !ok {
		d.Set(k, v)
	}
}

func (d *Dict) Copy() *Dict {
	out := &Dict{Keys: append([]string(nil), d.Keys...), M: make(map[string]any, len(d.M))}
	for k, v := range d.M {
		out.M[k] = v
	}
	return out
}

func FromPlain(v any) any {
	switch x := v.(type) {
	case yamlrt.Map:
		d := NewDict()
		for _, it := range x {
			d.Set(it.Key, FromPlain(it.Value))
		}
		return d
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = FromPlain(e)
		}
		return out
	case nil, bool, int64, float64, string, json.Number:
		return v
	case int:
		return int64(x)
	}
	stop("value type")
	return nil
}

func Convert(v any) (out any, err error) {
	defer guard(&err, nil)
	return FromPlain(v), nil
}

func FromJSON(v any) (out any, err error) {
	defer guard(&err, nil)
	return fromJSON(v), nil
}

func fromJSON(v any) any {
	switch x := v.(type) {
	case yamlrt.Map:
		d := NewDict()
		for _, it := range x {
			d.Set(it.Key, fromJSON(it.Value))
		}
		return d
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = fromJSON(e)
		}
		return out
	case json.Number:
		s := string(x)
		if !strings.ContainsAny(s, ".eE") {
			if n, err := strconv.ParseInt(s, 10, 64); err == nil {
				return n
			}
			return x
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsInf(f, 0) {
			stop("json float")
		}
		return f
	case float64:
		if math.IsInf(x, 0) || math.IsNaN(x) {
			stop("json float")
		}
		return x
	case nil, bool, string, int64:
		return v
	}
	stop("json value type")
	return nil
}

func Plain(v any) any {
	switch x := v.(type) {
	case *Dict:
		m := make(map[string]any, len(x.Keys))
		for _, k := range x.Keys {
			m[k] = Plain(x.M[k])
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = Plain(e)
		}
		return out
	case []string:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = e
		}
		return out
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, e := range x {
			m[k] = Plain(e)
		}
		return m
	}
	return v
}

func truthy(v any) bool {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		return err != nil || f != 0
	case *Dict:
		return x.Len() > 0
	case map[string]any:
		return len(x) > 0
	}
	return settings.Truthy(v)
}

func asDict(v any) *Dict {
	if d, ok := v.(*Dict); ok {
		return d
	}
	return NewDict()
}

func isDict(v any) bool {
	_, ok := v.(*Dict)
	return ok
}

func hashable(v any) {
	switch v.(type) {
	case *Dict, []any:
		stop("unhashable")
	}
}

func dictGet(d *Dict, k any, def any) any {
	hashable(k)
	s, ok := k.(string)
	if !ok {
		return def
	}
	return d.GetOr(s, def)
}

func pyStr(v any) string {
	switch v.(type) {
	case *Dict, []any:
		stop("str of a container")
	case json.Number:
		stop("str of a big number")
	case float64:
		f := v.(float64)
		if math.IsInf(f, 0) || math.IsNaN(f) {
			stop("str of inf")
		}
	}
	return settings.PyStr(v)
}

func text(v any) string {
	if v == nil {
		return ""
	}
	return pyStr(v)
}

func iterate(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case *Dict:
		out := make([]any, len(x.Keys))
		for i, k := range x.Keys {
			out[i] = k
		}
		return out
	case string:
		out := make([]any, 0, len(x))
		for _, r := range x {
			out = append(out, string(r))
		}
		return out
	}
	stop("iteration of a scalar")
	return nil
}

func index0(v any) any {
	switch x := v.(type) {
	case []any:
		if len(x) == 0 {
			stop("index of empty list")
		}
		return x[0]
	case string:
		for _, r := range x {
			return string(r)
		}
		stop("index of empty string")
	}
	stop("index of a non-sequence")
	return nil
}

func contains(container any, item any) bool {
	switch c := container.(type) {
	case string:
		s, ok := item.(string)
		if !ok {
			stop("in with a non-string")
		}
		return strings.Contains(c, s)
	case *Dict:
		hashable(item)
		s, ok := item.(string)
		return ok && c.Has(s)
	case []any:
		for _, e := range c {
			if pyEq(e, item) {
				return true
			}
		}
		return false
	}
	stop("in on a scalar")
	return false
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int64:
		if x > 1<<53 || x < -(1<<53) {
			stop("wide int compare")
		}
		return float64(x), true
	case float64:
		return x, true
	case json.Number:
		stop("big number compare")
	}
	return 0, false
}

func pyEq(a, b any) bool {
	if fa, ok := number(a); ok {
		fb, ok := number(b)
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
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !pyEq(x[i], y[i]) {
				return false
			}
		}
		return true
	case *Dict:
		y, ok := b.(*Dict)
		if !ok || x.Len() != y.Len() {
			return false
		}
		for _, k := range x.Keys {
			w, ok := y.Get(k)
			if !ok || !pyEq(x.M[k], w) {
				return false
			}
		}
		return true
	}
	if _, ok := number(b); ok {
		return false
	}
	stop("compare of an unknown type")
	return false
}

func isFalse(v any) bool {
	b, ok := v.(bool)
	return ok && !b
}

func svcKey(name any) string {
	s, ok := name.(string)
	if !ok {
		return ""
	}
	if i := strings.IndexByte(s, '@'); i >= 0 {
		return s[:i]
	}
	return s
}

func beforeAt(s string) string {
	if i := strings.IndexByte(s, '@'); i >= 0 {
		return s[:i]
	}
	return s
}

func toList(v any) any {
	switch x := v.(type) {
	case nil:
		return []any{}
	case []any:
		return x
	case string:
		return []any{x}
	case *Dict:
		return showItems(x)
	}
	return []any{}
}

func orList(v any) any {
	if showTrue(v) {
		return v
	}
	return []any{}
}

func orDict(v any) any {
	if showTrue(v) {
		return v
	}
	return NewDict()
}

func mustDict(v any) *Dict {
	d, ok := v.(*Dict)
	if !ok {
		stop("attribute on a non-dict")
	}
	return d
}
