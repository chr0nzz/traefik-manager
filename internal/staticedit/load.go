package staticedit

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

const (
	maxDepth  = 100
	maxValues = 400_000
)

var (
	ErrUndecided = errors.New("staticedit: v1 answers this")

	intForm   = regexp.MustCompile(`^[-+]?[0-9_]*[0-9][0-9_]*$`)
	floatForm = regexp.MustCompile(`^[-+]?(?:[0-9][0-9_]*\.[0-9_]*(?:[eE][-+]?[0-9]+)?|[0-9][0-9_]*[eE][-+]?[0-9]+|\.[0-9_]+(?:[eE][-+][0-9]+)?)$`)
	dayForm   = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
)

type bail struct{ err error }

func stop() { panic(bail{ErrUndecided}) }

func badInput() { refuse(400, "A value in this request has the wrong type, so nothing was saved") }

var Unsafe = &Refusal{Status: 409, Spec: &i18n.Spec{ID: "%(file)s cannot be edited here without a loss, so nothing was saved. Edit the file itself.",
	Params: []i18n.Param{param("file", FileName)}}}

func guard(err *error) {
	if r := recover(); r != nil {
		b, ok := r.(bail)
		if !ok {
			panic(r)
		}
		*err = b.err
	}
}

func printable(r rune) bool {
	return r == 0x09 || r == 0x0A || (r >= 0x20 && r <= 0x7E) || r == 0x85 ||
		(r >= 0xA0 && r <= 0xD7FF) || (r >= 0xE000 && r <= 0xFFFD) || (r >= 0x10000 && r <= 0x10FFFF)
}

func NewBudget() *routes.Budget { return routes.NewBudgetOf(96 << 20) }

func parse(budget *routes.Budget, src string) (*yaml.Node, error) {
	if !utf8.ValidString(src) || strings.HasPrefix(src, "\ufeff") {
		return nil, ErrUndecided
	}
	for _, r := range src {
		if !printable(r) {
			return nil, ErrUndecided
		}
	}
	if settings.UnusualText(src) != "" {
		return nil, ErrUndecided
	}
	if _, ok := routes.ChargeYAML(budget, src); !ok {
		return nil, ErrUndecided
	}
	dec := yaml.NewDecoder(strings.NewReader(src))
	var first, next yaml.Node
	if err := dec.Decode(&first); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, ErrUndecided
	}
	if err := dec.Decode(&next); !errors.Is(err, io.EOF) {
		return nil, ErrUndecided
	}
	if len(first.Content) == 0 {
		return nil, nil
	}
	if settings.UnusualYAML(src, &first) != "" {
		return nil, ErrUndecided
	}
	return first.Content[0], nil
}

func Parsed(budget *routes.Budget, src string) (v any, err error) {
	defer guard(&err)
	root, err := parse(budget, src)
	if err != nil || root == nil {
		return nil, err
	}
	return value(root), nil
}

func Truthy(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		return len(x) > 0
	case nil, bool, string, int64, float64, json.Number, []any:
		return settings.Truthy(x)
	}
	return true
}

func OrEmpty(v any) any {
	if !Truthy(v) {
		return map[string]any{}
	}
	return v
}

type UnreadableError struct{ Reason string }

func (e *UnreadableError) Error() string { return e.Reason }

func Shown(budget *routes.Budget, src string) (any, error) {
	before := *budget
	if v, err := Parsed(budget, src); err == nil {
		return v, nil
	}
	*budget = before
	if !routes.ChargeText(budget, 7*len(src)) {
		return nil, &UnreadableError{TooLarge}
	}
	v, err := ownfile.NewV1Reader(len(src)).Limit(routes.ValueRoom(budget)).Parse(src)
	if err != nil {
		return nil, &UnreadableError{err.Error()}
	}
	return shown(v), nil
}

const TooLarge = "it is too large to be shown"

func shown(v any) any {
	switch x := v.(type) {
	case yamlrt.Map:
		out := make(map[string]any, len(x))
		for _, it := range x {
			out[it.Key] = shown(it.Value)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = shown(e)
		}
		return out
	case ownfile.Date:
		if day, err := time.Parse("2006-01-02", x.Text); err == nil {
			return day.Format("Mon, 02 Jan 2006 15:04:05 GMT")
		}
		return x.Text
	case float64:
		if math.IsInf(x, 0) || math.IsNaN(x) {
			return settings.PyStr(x)
		}
	}
	return v
}

type reader struct {
	left  int
	plain bool
}

func value(n *yaml.Node) any {
	r := &reader{left: maxValues}
	return r.value(n, 0)
}

func quoted(n *yaml.Node) bool {
	return n.Style&(yaml.SingleQuotedStyle|yaml.DoubleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) != 0
}

func keyText(k *yaml.Node) string {
	if k.Kind != yaml.ScalarNode || (!quoted(k) && yamlrt.ResolvePlain(k.Value) != "!!str") {
		stop()
	}
	return k.Value
}

func (r *reader) value(n *yaml.Node, depth int) any {
	if r.left--; r.left < 0 || depth > maxDepth {
		stop()
	}
	switch n.Kind {
	case yaml.AliasNode:
		if n.Alias == nil {
			stop()
		}
		return r.value(n.Alias, depth+1)
	case yaml.MappingNode:
		out := make(map[string]any, len(n.Content)/2)
		ordered := make(yamlrt.Map, 0, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := keyText(n.Content[i])
			if _, twice := out[k]; twice {
				stop()
			}
			out[k] = r.value(n.Content[i+1], depth+1)
			if r.plain {
				ordered = append(ordered, yamlrt.Item{Key: k, Value: out[k]})
			}
		}
		if r.plain {
			return ordered
		}
		return out
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			out = append(out, r.value(c, depth+1))
		}
		return out
	case yaml.ScalarNode:
		if quoted(n) {
			return n.Value
		}
		return r.scalar(n.Value)
	}
	stop()
	return nil
}

func (r *reader) scalar(v string) any {
	switch yamlrt.ResolvePlain(v) {
	case "!!str":
		return v
	case "!!null":
		return nil
	case "!!bool":
		return strings.EqualFold(v, "true")
	case "!!int":
		return integer(v)
	case "!!float":
		if !floatForm.MatchString(v) {
			stop()
		}
		f, err := strconv.ParseFloat(strings.ReplaceAll(v, "_", ""), 64)
		if err != nil {
			stop()
		}
		return f
	case "!!timestamp":
		if day, err := time.Parse("2006-01-02", v); err == nil && dayForm.MatchString(v) && !r.plain {
			return day.Format("Mon, 02 Jan 2006 15:04:05 GMT")
		}
	}
	stop()
	return nil
}

func integer(v string) any {
	s := strings.ReplaceAll(v, "_", "")
	sign := ""
	if s != "" && (s[0] == '-' || s[0] == '+') {
		sign, s = strings.Trim(s[:1], "+"), s[1:]
	}
	base := 10
	switch {
	case strings.HasPrefix(s, "0b"):
		base, s = 2, s[2:]
	case strings.HasPrefix(s, "0x"):
		base, s = 16, s[2:]
	case strings.HasPrefix(s, "0o"):
		base, s = 8, s[2:]
	default:
		if !intForm.MatchString(v) {
			stop()
		}
	}
	n, ok := new(big.Int).SetString(sign+s, base)
	if !ok || len(s) > maxDigits {
		stop()
	}
	if !n.IsInt64() {
		return json.Number(n.String())
	}
	return n.Int64()
}
