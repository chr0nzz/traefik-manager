package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

type pyDate = ownfile.Date

func pyIsSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

func pyStrip(s string) string {
	return strings.TrimFunc(s, pyIsSpace)
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case int64:
		return x != 0
	case json.Number:
		return strings.TrimLeft(string(x), "+-0") != ""
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case yamlrt.Map:
		return len(x) > 0
	}
	return true
}

func pyStr(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case string:
		return x
	case bool:
		if x {
			return "True"
		}
		return "False"
	case int64:
		return strconv.FormatInt(x, 10)
	case json.Number:
		return string(x)
	case float64:
		return pyFloatRepr(x)
	case pyDate:
		return x.Text
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = pyRepr(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case yamlrt.Map:
		parts := make([]string, len(x))
		for i, it := range x {
			parts[i] = pyRepr(it.Key) + ": " + pyRepr(it.Value)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return fmt.Sprint(v)
}

func pyRepr(v any) string {
	if s, ok := v.(string); ok {
		q := "'"
		if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
			q = "\""
		}
		var b strings.Builder
		b.WriteString(q)
		for _, r := range s {
			switch {
			case r == '\\':
				b.WriteString(`\\`)
			case string(r) == q:
				b.WriteString(`\` + q)
			case r == '\n':
				b.WriteString(`\n`)
			case r == '\r':
				b.WriteString(`\r`)
			case r == '\t':
				b.WriteString(`\t`)
			case r < 0x20 || r == 0x7f:
				fmt.Fprintf(&b, `\x%02x`, r)
			case r >= 0x80 && pyUnprintable(r):
				switch {
				case r <= 0xff:
					fmt.Fprintf(&b, `\x%02x`, r)
				case r <= 0xffff:
					fmt.Fprintf(&b, `\u%04x`, r)
				default:
					fmt.Fprintf(&b, `\U%08x`, r)
				}
			default:
				b.WriteRune(r)
			}
		}
		b.WriteString(q)
		return b.String()
	}
	if d, ok := v.(pyDate); ok {
		return d.Text
	}
	return pyStr(v)
}

func pyUnprintable(r rune) bool {
	lo, hi := 0, len(pyNonPrintable)
	for lo < hi {
		m := (lo + hi) / 2
		switch {
		case r < pyNonPrintable[m][0]:
			hi = m
		case r > pyNonPrintable[m][1]:
			lo = m + 1
		default:
			return true
		}
	}
	return false
}

func pyFloatRepr(f float64) string {
	switch {
	case math.IsNaN(f):
		return "nan"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	a := math.Abs(f)
	if a != 0 && (a < 1e-4 || a >= 1e16) {
		s := strconv.FormatFloat(f, 'e', -1, 64)
		mant, exp, _ := strings.Cut(s, "e")
		if len(exp) == 2 {
			exp = exp[:1] + "0" + exp[1:]
		}
		return mant + "e" + exp
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.ContainsAny(s, ".e") {
		s += ".0"
	}
	return s
}

var pyIntText = regexp.MustCompile(`^[+-]?[0-9](_?[0-9])*$`)

func pyInt(v any) (any, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return int64(1), true
		}
		return int64(0), true
	case int64, json.Number:
		return x, true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, false
		}
		t := math.Trunc(x)
		if t >= -9.2e18 && t <= 9.2e18 {
			return int64(t), true
		}
		bf := new(big.Float).SetFloat64(t)
		bi, _ := bf.Int(nil)
		return json.Number(bi.String()), true
	case string:
		t := IntText(x)
		if !pyIntText.MatchString(t) {
			return nil, false
		}
		digits := strings.ReplaceAll(t, "_", "")
		if len(strings.TrimLeft(digits, "+-")) > pyMaxStrDigits {
			return nil, false
		}
		return bigInt(digits, 10)
	}
	return nil, false
}

func IntText(s string) string {
	return asciiDigits(strings.TrimFunc(s, func(r rune) bool {
		if r < 0x80 {
			return strings.ContainsRune(" \t\n\v\f\r", r)
		}
		return pyIsSpace(r)
	}))
}

func asciiDigits(s string) string {
	var b strings.Builder
	changed := false
	for _, r := range s {
		if r > 0x7f && unicode.Is(unicode.Nd, r) {
			start := r
			for start > 0 && unicode.Is(unicode.Nd, start-1) {
				start--
			}
			b.WriteByte(byte('0' + (r-start)%10))
			changed = true
			continue
		}
		b.WriteRune(r)
	}
	if !changed {
		return s
	}
	return b.String()
}

var ErrPyOverflow = errors.New("cannot convert float infinity to integer")

var errPyValue = errors.New("invalid literal for int()")

func PyIntCall(v any) (any, error) {
	if f, ok := v.(float64); ok && math.IsInf(f, 0) {
		return nil, ErrPyOverflow
	}
	n, ok := pyInt(v)
	if !ok {
		return nil, errPyValue
	}
	return n, nil
}

func PyMaxZero(n any) any {
	if intCmp(n, 0) < 0 {
		return int64(0)
	}
	return n
}

const hugeBits = 14400

var hugeMod = big.NewInt(2305843009213693951)

func bigInt(text string, base int) (any, bool) {
	bi, ok := new(big.Int).SetString(text, base)
	if !ok {
		return nil, false
	}
	if bi.IsInt64() {
		return bi.Int64(), true
	}
	if base != 10 && bi.BitLen() > hugeBits {
		return hugeNumber(bi), true
	}
	return json.Number(bi.String()), true
}

func hugeNumber(bi *big.Int) json.Number {
	sign := ""
	if bi.Sign() < 0 {
		sign = "-"
	}
	r := new(big.Int).Mod(new(big.Int).Abs(bi), hugeMod)
	return json.Number(sign + "1" + strings.Repeat("0", pyMaxStrDigits) + r.String())
}

func intCmp(v any, n int64) int {
	switch x := v.(type) {
	case int64:
		switch {
		case x < n:
			return -1
		case x > n:
			return 1
		}
		return 0
	case json.Number:
		if strings.HasPrefix(string(x), "-") {
			return -1
		}
		return 1
	}
	return 0
}

var (
	reInt10 = regexp.MustCompile(`^[-+]?[0-9_]+$`)
	reInt8  = regexp.MustCompile(`^[-+]?0o[0-7_]+$`)
	reInt16 = regexp.MustCompile(`^[-+]?0x[0-9a-fA-F_]+$`)
	reInt2  = regexp.MustCompile(`^[-+]?0b[01_]+$`)
)

var reFloat12 = regexp.MustCompile(`^[-+]?(?:[0-9][0-9_]*\.[0-9_]*(?:[eE][-+]?[0-9]+)?|[0-9][0-9_]*[eE][-+]?[0-9]+|\.[0-9_]+(?:[eE][-+][0-9]+)?)$`)

func wideNumber(text string) (any, bool, error) {
	if reInt2.MatchString(text) || reInt8.MatchString(text) || reInt16.MatchString(text) {
		v, ok := resolveNumber(text)
		if !ok {
			return nil, false, errEmptyInt
		}
		return v, true, nil
	}
	if reInt10.MatchString(text) && text[0] != '_' {
		digits := strings.ReplaceAll(strings.TrimLeft(text[:1], "+-")+text[1:], "_", "")
		if digits == "" {
			return nil, false, errEmptyInt
		}
		if len(digits) > pyMaxStrDigits {
			return nil, false, errStrDigits
		}
		v, ok := resolveNumber(text)
		return v, ok, nil
	}
	if reFloat12.MatchString(text) {
		f, err := strconv.ParseFloat(strings.ReplaceAll(text, "_", ""), 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return nil, false, err
		}
		return f, true, nil
	}
	return nil, false, nil
}

func prefixedInt(text string, base int) (any, bool) {
	sign := ""
	if text[0] == '-' || text[0] == '+' {
		sign, text = text[:1], text[1:]
	}
	return bigInt(sign+strings.ReplaceAll(text[2:], "_", ""), base)
}

func resolveNumber(text string) (any, bool) {
	switch {
	case reInt2.MatchString(text):
		return prefixedInt(text, 2)
	case reInt8.MatchString(text):
		return prefixedInt(text, 8)
	case reInt16.MatchString(text):
		return prefixedInt(text, 16)
	case reInt10.MatchString(text):
		return bigInt(strings.ReplaceAll(text, "_", ""), 10)
	}
	return nil, false
}

var errDepth = errors.New("settings nest too deep")

var errEmptyInt = errors.New("string index out of range")

var errExpansion = errors.New("settings expand to too many values")

type reader struct {
	budget *int
	limit  *valueLimit
}

type valueLimit struct{ most, used int }

func nodeValue(n *yaml.Node, depth int) (any, error) { return reader{}.value(n, depth) }

func (r reader) value(n *yaml.Node, depth int) (any, error) {
	if depth > 100 {
		return nil, errDepth
	}
	if r.budget != nil {
		if *r.budget <= 0 {
			return nil, errExpansion
		}
		*r.budget--
	}
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil, nil
		}
		return r.value(n.Content[0], depth+1)
	case yaml.AliasNode:
		return r.value(n.Alias, depth+1)
	case yaml.MappingNode:
		var explicit yamlrt.Map
		seen := map[string]bool{}
		var merged yamlrt.Map
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.Kind == yaml.ScalarNode && k.ShortTag() == "!!merge" {
				val, err := r.value(v, depth+1)
				if err != nil {
					return nil, err
				}
				sources := []any{val}
				if list, ok := val.([]any); ok {
					sources = list
				}
				for j := len(sources) - 1; j >= 0; j-- {
					m, ok := sources[j].(yamlrt.Map)
					if !ok {
						return nil, errors.New("merge value is not a mapping")
					}
					for _, it := range m {
						merged = setKey(merged, it.Key, it.Value, nil)
					}
				}
				continue
			}
			kv, err := r.value(k, depth+1)
			if err != nil {
				return nil, err
			}
			key, ok := jsonKey(kv)
			if !ok {
				return nil, errors.New("unhashable key")
			}
			raw := keyIdentity(kv)
			if seen[raw] {
				return nil, errors.New("duplicate key " + raw)
			}
			seen[raw] = true
			val, err := r.value(v, depth+1)
			if err != nil {
				return nil, err
			}
			explicit = append(explicit, yamlrt.Item{Key: key, Value: val})
		}
		out := yamlrt.Map{}
		index := map[string]int{}
		for _, it := range merged {
			out = setKey(out, it.Key, it.Value, index)
		}
		for _, it := range explicit {
			out = setKey(out, it.Key, it.Value, index)
		}
		return out, nil
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			val, err := r.value(c, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, val)
		}
		return out, nil
	}
	return scalarValue(n)
}

func setKey(m yamlrt.Map, key string, v any, index map[string]int) yamlrt.Map {
	if index == nil {
		for i := range m {
			if m[i].Key == key {
				m[i].Value = v
				return m
			}
		}
		return append(m, yamlrt.Item{Key: key, Value: v})
	}
	if i, ok := index[key]; ok {
		m[i].Value = v
		return m
	}
	index[key] = len(m)
	return append(m, yamlrt.Item{Key: key, Value: v})
}

func jsonKey(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case nil:
		return "null", true
	case bool:
		if x {
			return "true", true
		}
		return "false", true
	case int64:
		return strconv.FormatInt(x, 10), true
	case json.Number:
		return string(x), true
	case float64:
		switch {
		case math.IsNaN(x):
			return "NaN", true
		case math.IsInf(x, 1):
			return "Infinity", true
		case math.IsInf(x, -1):
			return "-Infinity", true
		}
		return pyFloatRepr(x), true
	case pyDate:
		return x.Text, true
	}
	return "", false
}

func scalarValue(n *yaml.Node) (any, error) {
	tag := n.ShortTag()
	plain := n.Style&(yaml.SingleQuotedStyle|yaml.DoubleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) == 0
	switch tag {
	case "!!str":
		if plain {
			v, ok, err := wideNumber(n.Value)
			if err != nil {
				return nil, err
			}
			if ok {
				return v, nil
			}
		}
		return n.Value, nil
	case "!!null":
		return nil, nil
	case "!!bool":
		return strings.EqualFold(n.Value, "true"), nil
	case "!!int", "!!float":
		if plain {
			if v, ok := resolveNumber(n.Value); ok {
				return v, nil
			}
		}
		var f float64
		if err := n.Decode(&f); err != nil {
			if v, ok := resolveNumber(n.Value); ok {
				return v, nil
			}
			return nil, err
		}
		if tag == "!!int" {
			if v, ok := resolveNumber(n.Value); ok {
				return v, nil
			}
		}
		return f, nil
	case "!!timestamp":
		if !plainStamp.MatchString(n.Value) {
			return n.Value, nil
		}
		var t time.Time
		if err := n.Decode(&t); err != nil {
			return n.Value, nil
		}
		return pyDate{Text: pyTimestamp(n.Value, t)}, nil
	case "!!binary":
		return nil, errors.New("binary values are not supported")
	}
	return n.Value, nil
}

var dateOnly = regexp.MustCompile(`^[0-9]{4}-[0-9]{1,2}-[0-9]{1,2}$`)

func pyTimestamp(raw string, t time.Time) string {
	if dateOnly.MatchString(raw) {
		return t.Format("2006-01-02")
	}
	s := t.Format("2006-01-02 15:04:05")
	if us := t.Nanosecond() / 1000; us != 0 {
		s += fmt.Sprintf(".%06d", us)
	}
	lower := strings.ToLower(raw)
	if strings.HasSuffix(lower, "z") || strings.ContainsAny(raw[min(len(raw), 19):], "+-") {
		_, off := t.Zone()
		sign := "+"
		if off < 0 {
			sign, off = "-", -off
		}
		s += fmt.Sprintf("%s%02d:%02d", sign, off/3600, off%3600/60)
	}
	return s
}

func loadOne(raw string) (any, error) { return reader{}.loadOne(raw) }

func (r reader) loadOne(raw string) (any, error) {
	dec := yaml.NewDecoder(strings.NewReader(raw))
	var first yaml.Node
	if err := dec.Decode(&first); err != nil {
		if err == io.EOF {
			return nil, nil
		}
		return nil, err
	}
	var next yaml.Node
	if err := dec.Decode(&next); err != io.EOF {
		if err != nil {
			return nil, err
		}
		return nil, errors.New("more than one document")
	}
	budget := 2*len(raw) + 1<<20
	if r.limit != nil && r.limit.most < budget {
		budget = r.limit.most
	}
	start := budget
	r.budget = &budget
	v, err := r.value(&first, 0)
	if r.limit != nil {
		r.limit.used = start - budget
	}
	return v, err
}

var (
	docMarkers = regexp.MustCompile(`(?m)^[-.]{3}[ \t\r\f\v]*$\n?`)
	docSplit   = regexp.MustCompile(`(?m)^---[ \t\r\f\v]*$`)
)

func FromJSON(v any) any {
	switch x := v.(type) {
	case json.Number:
		s := string(x)
		if strings.ContainsAny(s, ".eE") {
			f, err := x.Float64()
			if err != nil {
				return math.Inf(1)
			}
			return f
		}
		if n, ok := bigInt(s, 10); ok {
			return n
		}
		return x
	case yamlrt.Map:
		out := make(yamlrt.Map, len(x))
		for i, it := range x {
			out[i] = yamlrt.Item{Key: it.Key, Value: FromJSON(it.Value)}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = FromJSON(e)
		}
		return out
	}
	return v
}

func keyIdentity(v any) string {
	switch x := v.(type) {
	case bool:
		if x {
			return "n:1"
		}
		return "n:0"
	case int64:
		return "n:" + strconv.FormatInt(x, 10)
	case json.Number:
		return "n:" + string(x)
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 9e18 {
			return "n:" + strconv.FormatInt(int64(x), 10)
		}
		return "f:" + pyFloatRepr(x)
	case string:
		return "s:" + x
	case nil:
		return "none"
	}
	return "o:" + pyRepr(v)
}

func ParseYAML(blob []byte) (any, error) {
	if !utf8.Valid(blob) {
		return nil, errors.New("not UTF-8")
	}
	return loadOne(string(blob))
}

func ParseYAMLMax(blob []byte, most int) (v any, used int, err error) {
	if !utf8.Valid(blob) {
		return nil, 0, errors.New("not UTF-8")
	}
	if most < 0 {
		most = 0
	}
	l := &valueLimit{most: most}
	v, err = reader{limit: l}.loadOne(string(blob))
	return v, l.used, err
}

func Truthy(v any) bool         { return truthy(v) }
func IntCmp(v any, n int64) int { return intCmp(v, n) }
func PyStr(v any) string        { return pyStr(v) }
func PyStrip(s string) string   { return pyStrip(s) }
func PyIsSpace(r rune) bool     { return pyIsSpace(r) }
func PyRepr(v any) string       { return pyRepr(v) }
