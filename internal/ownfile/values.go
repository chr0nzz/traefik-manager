package ownfile

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	maxDigits  = 4300
	spareNodes = 1 << 20
)

var (
	errTooMany   = errors.New("aliases expand to too many values")
	errRecursive = errors.New("a value holds itself")
)

type builder struct {
	budget     int
	duplicates bool
	pyBytes    bool
	config     bool
	refused    *SyntaxError
	twice      *SyntaxError
}

var typedTags = map[string]bool{"null": true, "bool": true, "int": true, "float": true, "timestamp": true, "binary": true}

func (b *builder) refuse(n *node, format string, args ...any) {
	if b.refused == nil {
		b.refused = &SyntaxError{Line: n.line, Msg: fmt.Sprintf(format, args...)}
	}
}

func (b *builder) value(n *node) (any, error) {
	if n.done {
		return n.value, b.charge(n.size)
	}
	if n.busy {
		return nil, errRecursive
	}
	n.busy = true
	before := b.budget
	v, err := b.build(n)
	n.busy = false
	if err != nil {
		return nil, err
	}
	n.value, n.done, n.size = v, true, before-b.budget
	return v, nil
}

func (b *builder) charge(n int) error {
	if n > b.budget {
		return errTooMany
	}
	b.budget -= n
	return nil
}

func (b *builder) build(n *node) (any, error) {
	if err := b.charge(1); err != nil {
		return nil, err
	}
	switch n.kind {
	case listNode:
		switch t := shortTag(n.tag); t {
		case "omap":
			return b.orderedMap(n)
		case "pairs":
			b.pairs(n)
		case "", "seq":
		default:
			if !b.config {
				b.refuse(n, "a list with the tag %s", n.tag)
			}
		}
		out := make([]any, 0, len(n.items))
		for _, c := range n.items {
			v, err := b.value(c)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case mapNode:
		switch t := shortTag(n.tag); t {
		case "", "map", "set":
		default:
			if !b.config {
				b.refuse(n, "a map with the tag %s", n.tag)
			}
		}
		v, err := b.mapping(n)
		if m, isMap := v.(yamlrt.Map); isMap && b.pyBytes && shortTag(n.tag) == "set" {
			keys := make([]any, len(m))
			for i, it := range m {
				keys[i] = it.Key
			}
			return keys, err
		}
		return v, err
	}
	return b.scalar(n), nil
}

func (b *builder) pairs(n *node) {
	for _, c := range n.items {
		if c.kind != mapNode || len(c.items) != 2 {
			b.refuse(c, "a list of pairs with something else in it")
		}
	}
}

func hashable(k *node, depth int) bool {
	switch {
	case k.kind == scalarNode:
		return true
	case k.kind == mapNode || depth > 2:
		return false
	}
	switch shortTag(k.tag) {
	case "", "seq":
		for _, c := range k.items {
			if depth > 0 || !hashable(c, depth+1) {
				return false
			}
		}
		return true
	case "pairs":
		for _, c := range k.items {
			for _, v := range c.items {
				if !hashable(v, depth+1) {
					return false
				}
			}
		}
		return true
	}
	return false
}

func (b *builder) orderedMap(n *node) (any, error) {
	b.pairs(n)
	m := newMapBuilder(len(n.items))
	for _, c := range n.items {
		v, err := b.value(c)
		if err != nil {
			return nil, err
		}
		if pair, ok := v.(yamlrt.Map); ok {
			for _, it := range pair {
				if m.set(it.Key, it.Value) {
					b.duplicates = true
					b.refuse(c, "the key %s is given twice", keyShown(it.Key))
				}
			}
		}
	}
	return m.items, nil
}

type mapBuilder struct {
	items yamlrt.Map
	index map[string]int
}

func newMapBuilder(n int) *mapBuilder {
	return &mapBuilder{items: make(yamlrt.Map, 0, n), index: make(map[string]int, n)}
}

func (m *mapBuilder) set(key string, v any) bool {
	if i, ok := m.index[key]; ok {
		m.items[i].Value = v
		return true
	}
	m.index[key] = len(m.items)
	m.items = append(m.items, yamlrt.Item{Key: key, Value: v})
	return false
}

func isMerge(k *node) bool {
	return k.kind == scalarNode && (k.plain && string(k.text) == "<<" || shortTag(k.tag) == "merge")
}

func (b *builder) mapping(n *node) (any, error) {
	if b.config {
		return b.configMap(n)
	}
	m := newMapBuilder(len(n.items) / 2)
	merges := 0
	for i := 0; i < len(n.items); i += 2 {
		if !isMerge(n.items[i]) {
			continue
		}
		v, err := b.value(n.items[i+1])
		if err != nil {
			return nil, err
		}
		sources, isList := v.([]any)
		if !isList {
			sources = []any{v}
		}
		merges++
		for j := len(sources) - 1; j >= 0; j-- {
			src, ok := sources[j].(yamlrt.Map)
			if !ok {
				return nil, &SyntaxError{Line: n.items[i].line, Msg: "a merge (<<) of something that is not a map"}
			}
			for _, it := range src {
				m.set(it.Key, it.Value)
			}
		}
	}
	if merges > 1 {
		b.duplicates = true
		b.refuse(n, "more than one merge key (<<) in a map")
	}
	seen := map[string]bool{}
	identities := map[string]bool{}
	for i := 0; i < len(n.items); i += 2 {
		k := n.items[i]
		if isMerge(k) {
			continue
		}
		if k.kind == scalarNode && (k.plain && string(k.text) == "=" || shortTag(k.tag) == "value") {
			k.plain, k.tag = false, ""
		}
		kv, err := b.value(k)
		if err != nil {
			return nil, err
		}
		key := KeyText(kv)
		if b.pyBytes && hugeNumber(kv) {
			key = HugeKey + key
		}
		id := identity(kv)
		switch {
		case !hashable(k, 0):
			b.refuse(k, "a list or a map as a key")
		case merges == 0 && identities[id]:
			b.refuse(k, "the key %s is given twice", keyShown(key))
		}
		identities[id] = true
		v, err := b.value(n.items[i+1])
		if err != nil {
			return nil, err
		}
		if merges > 0 {
			b.duplicates = b.duplicates || seen[key]
			seen[key] = true
			m.set(key, v)
			continue
		}
		b.duplicates = m.set(key, v) || b.duplicates
	}
	return m.items, nil
}

func (b *builder) configMap(n *node) (any, error) {
	m := newMapBuilder(len(n.items) / 2)
	var merged []yamlrt.Map
	merge := (*node)(nil)
	for i := 0; i < len(n.items); i += 2 {
		k := n.items[i]
		if isMerge(k) {
			if merge != nil {
				return nil, &SyntaxError{Line: k.line, Msg: "a second merge key (<<) in a map"}
			}
			merge = k
			v, err := b.value(n.items[i+1])
			if err != nil {
				return nil, err
			}
			sources, isList := v.([]any)
			if !isList {
				sources = []any{v}
			}
			for _, s := range sources {
				src, ok := s.(yamlrt.Map)
				if !ok {
					return nil, &SyntaxError{Line: k.line, Msg: "a merge (<<) of something that is not a map"}
				}
				merged = append(merged, src)
			}
			continue
		}
		if k.kind == scalarNode && (k.plain && string(k.text) == "=" || shortTag(k.tag) == "value") {
			k.plain, k.tag = false, ""
		}
		kv, err := b.value(k)
		if err != nil {
			return nil, err
		}
		v, err := b.value(n.items[i+1])
		if err != nil {
			return nil, err
		}
		key := KeyText(kv)
		if _, seen := m.index[key]; seen {
			if b.twice == nil {
				b.twice = &SyntaxError{Line: k.line, Msg: key}
			}
			continue
		}
		m.set(key, v)
	}
	for _, src := range merged {
		for _, it := range src {
			if _, seen := m.index[it.Key]; !seen {
				m.set(it.Key, it.Value)
			}
		}
	}
	return m.items, nil
}

const HugeKey = "\x00huge "

func hugeNumber(v any) bool {
	switch x := v.(type) {
	case json.Number:
		return len(strings.TrimPrefix(string(x), "-")) > maxDigits
	case []any:
		return slices.ContainsFunc(x, hugeNumber)
	}
	return false
}

func KeyText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case Date:
		return x.Text
	case float64:
		return strings.Trim(floatText(x), "\x00")
	}
	b, err := compact(v)
	if err != nil {
		return ""
	}
	return b
}

func joinText(text []rune) string {
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); i++ {
		r := text[i]
		if utf16.IsSurrogate(r) {
			if i+1 < len(text) {
				if full := utf16.DecodeRune(r, text[i+1]); full != utf8.RuneError {
					b.WriteRune(full)
					i++
					continue
				}
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}

var (
	bool12  = regexp.MustCompile(`^(?:true|True|TRUE|false|False|FALSE)$`)
	bool11  = regexp.MustCompile(`^(?:y|Y|yes|Yes|YES|n|N|no|No|NO|true|True|TRUE|false|False|FALSE|on|On|ON|off|Off|OFF)$`)
	float12 = regexp.MustCompile(`^(?:[-+]?[0-9][0-9_]*\.[0-9_]*(?:[eE][-+]?[0-9]+)?|[-+]?[0-9][0-9_]*[eE][-+]?[0-9]+|[-+]?\.[0-9_]+(?:[eE][-+][0-9]+)?|[-+]?\.(?:inf|Inf|INF)|\.(?:nan|NaN|NAN))$`)
	float11 = regexp.MustCompile(`^(?:[-+]?[0-9][0-9_]*\.[0-9_]*(?:[eE][-+]?[0-9]+)?|[-+]?[0-9][0-9_]*[eE][-+]?[0-9]+|\.[0-9_]+(?:[eE][-+][0-9]+)?|[-+]?[0-9][0-9_]*(?::[0-5]?[0-9])+\.[0-9_]*|[-+]?\.(?:inf|Inf|INF)|\.(?:nan|NaN|NAN))$`)
	int12   = regexp.MustCompile(`^(?:[-+]?0b[01_]+|[-+]?0o?[0-7_]+|[-+]?[0-9_]+|[-+]?0x[0-9a-fA-F_]+)$`)
	int11   = regexp.MustCompile(`^(?:[-+]?0b[01_]+|[-+]?0?[0-7_]+|[-+]?(?:0|[1-9][0-9_]*)|[-+]?0x[0-9a-fA-F_]+|[-+]?[1-9][0-9_]*(?::[0-5]?[0-9])+)$`)
	nullRe  = regexp.MustCompile(`^(?:~|null|Null|NULL|)$`)
	stampRe = regexp.MustCompile(`^(?:[0-9]{4}-[0-9]{2}-[0-9]{2}|[0-9]{4}-[0-9]{1,2}-[0-9]{1,2}(?:[Tt]|[ \t]+)[0-9]{1,2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]*)?(?:[ \t]*(?:Z|[-+][0-9]{1,2}(?::[0-9]{2})?))?)$`)
	stampAt = regexp.MustCompile(`^([0-9]{4})-([0-9]{1,2})-([0-9]{1,2})(?:(?:[Tt]|[ \t]+)([0-9]{1,2}):([0-9]{2}):([0-9]{2})(?:\.([0-9]*))?(?:[ \t]*(Z|([-+])([0-9]{1,2})(?::([0-9]{2}))?))?)?$`)
)

func keyShown(key string) string {
	if r := []rune(key); len(r) > 60 {
		return strconv.Quote(string(r[:60]) + "...")
	}
	return strconv.Quote(key)
}

type Date struct{ Text string }

func identity(v any) string {
	switch x := v.(type) {
	case Date:
		return "d:" + x.Text
	case nil:
		return "null"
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
		if x == math.Trunc(x) && !math.IsInf(x, 0) {
			n, _ := new(big.Float).SetFloat64(x).Int(nil)
			return "n:" + n.String()
		}
		return "f:" + strconv.FormatFloat(x, 'g', -1, 64)
	case string:
		return "s:" + x
	case []any:
		var b strings.Builder
		b.WriteString("l:")
		for _, e := range x {
			b.WriteString(strconv.Quote(identity(e)))
		}
		return b.String()
	}
	return "o:" + KeyText(v)
}

func (b *builder) scalar(n *node) any {
	text := joinText(n.text)
	tag := shortTag(n.tag)
	for _, r := range n.text {
		if r < 0 || r > utf8.MaxRune {
			b.refuse(n, "a character that does not exist")
		} else if tag == "binary" && r >= utf8.RuneSelf {
			b.refuse(n, "a binary value with other characters")
		}
	}
	if tag == "binary" && !wholeBase64(text) {
		b.refuse(n, "a binary value that is cut off")
	}
	if tag == "" {
		if !n.plain {
			return text
		}
		if !b.config && (text == "<<" || text == "=") {
			b.refuse(n, "%s as a value", text)
		}
		tag = implicitTag(text, n.minor)
	}
	if v, ok := b.wide(tag, text); ok {
		return v
	}
	if v, ok := typed(tag, text, n.minor); ok {
		raw, isText := v.(string)
		switch {
		case isText && tag == "binary" && b.pyBytes:
			return "b'" + raw + "'"
		case isText && tag == "timestamp" && b.pyBytes:
			return Date{raw}
		}
		return v
	}
	if tag != "str" && (!b.config || typedTags[tag]) {
		b.refuse(n, "a value that is not a valid %s", tag)
	}
	return text
}

const (
	wideDigits = 3600
	wideBits   = 14400
)

var wideMod = big.NewInt(2305843009213693951)

func (b *builder) wide(tag, text string) (any, bool) {
	if !b.pyBytes || tag != "int" || len(text) < wideDigits {
		return nil, false
	}
	t := strings.ReplaceAll(text, "_", "")
	sign := ""
	if t != "" && (t[0] == '-' || t[0] == '+') {
		sign, t = strings.Trim(t[:1], "+"), t[1:]
	}
	base := map[string]int{"0b": 2, "0x": 16, "0o": 8}[t[:min(2, len(t))]]
	if base == 0 {
		return nil, false
	}
	n, ok := new(big.Int).SetString(t[2:], base)
	if !ok {
		return nil, false
	}
	if n.BitLen() <= wideBits {
		return json.Number(sign + n.String()), true
	}
	return json.Number(sign + "1" + strings.Repeat("0", maxDigits) + new(big.Int).Mod(n, wideMod).String()), true
}

func implicitTag(text string, minor int) string {
	b, f, i := bool12, float12, int12
	if minor == 1 {
		b, f, i = bool11, float11, int11
	}
	if text != "" && !strings.ContainsRune("-+0123456789.~nNtTfFyYoO", rune(text[0])) {
		return "str"
	}
	switch {
	case b.MatchString(text):
		return "bool"
	case f.MatchString(text):
		return "float"
	case i.MatchString(text):
		return "int"
	case nullRe.MatchString(text):
		return "null"
	case stampRe.MatchString(text):
		return "timestamp"
	}
	return "str"
}

func typed(tag, text string, minor int) (any, bool) {
	switch tag {
	case "null":
		return nil, true
	case "bool":
		switch strings.ToLower(text) {
		case "yes", "y", "true", "on":
			return true, true
		case "no", "n", "false", "off":
			return false, true
		}
	case "int":
		return integer(text, minor)
	case "float":
		return float(text, minor)
	case "timestamp":
		return timestamp(text)
	case "binary":
		return binary(text)
	}
	return nil, false
}

func integer(text string, minor int) (any, bool) {
	t := strings.ReplaceAll(text, "_", "")
	sign := ""
	if t != "" && (t[0] == '-' || t[0] == '+') {
		sign, t = t[:1], t[1:]
	}
	base := 10
	switch {
	case strings.HasPrefix(t, "0b"):
		base, t = 2, t[2:]
	case strings.HasPrefix(t, "0x"):
		base, t = 16, t[2:]
	case strings.HasPrefix(t, "0o"):
		base, t = 8, t[2:]
	case minor == 1 && len(t) > 1 && t[0] == '0':
		base = 8
	case minor == 1 && strings.Contains(t, ":"):
		return sexagesimal(sign, t)
	}
	if t == "" || t[0] == '-' || t[0] == '+' || len(t) > maxDigits {
		return nil, false
	}
	n, ok := new(big.Int).SetString(t, base)
	if !ok {
		return nil, false
	}
	return bigValue(n, sign)
}

func bigValue(n *big.Int, sign string) (any, bool) {
	if sign == "-" {
		n.Neg(n)
	}
	if n.IsInt64() {
		return n.Int64(), true
	}
	return json.Number(n.String()), true
}

func sexagesimal(sign, t string) (any, bool) {
	total := new(big.Int)
	if len(t) > maxDigits {
		return nil, false
	}
	for part := range strings.SplitSeq(t, ":") {
		d, ok := new(big.Int).SetString(part, 10)
		if !ok {
			return nil, false
		}
		total.Add(total.Mul(total, big.NewInt(60)), d)
	}
	return bigValue(total, sign)
}

func float(text string, minor int) (any, bool) {
	t := strings.ToLower(strings.ReplaceAll(text, "_", ""))
	sign := 1.0
	if t != "" && (t[0] == '-' || t[0] == '+') {
		if t[0] == '-' {
			sign = -1
		}
		t = t[1:]
	}
	switch {
	case t == ".inf":
		return math.Inf(int(sign)), true
	case t == ".nan":
		return math.NaN(), true
	case t == "" || strings.ContainsAny(t, "xpin+-") && !strings.Contains(t, "e"):
		return nil, false
	case minor == 1 && strings.Contains(t, ":"):
		total := 0.0
		for part := range strings.SplitSeq(t, ":") {
			f, err := strconv.ParseFloat(part, 64)
			if err != nil {
				return nil, false
			}
			total = float64(total*60) + f
		}
		return sign * total, true
	}
	f, err := strconv.ParseFloat(t, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return nil, false
	}
	return sign * f, true
}

func timestamp(text string) (any, bool) {
	m := stampAt.FindStringSubmatch(text)
	if m == nil {
		return nil, false
	}
	num := func(s string) int {
		n, _ := strconv.Atoi(s)
		return n
	}
	year, month, day := num(m[1]), num(m[2]), num(m[3])
	if year < 1 || month < 1 || month > 12 || day < 1 || day > time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day() {
		return nil, false
	}
	if m[4] == "" {
		return fmt.Sprintf("%04d-%02d-%02d", year, month, day), true
	}
	hour, minute, second := num(m[4]), num(m[5]), num(m[6])
	if hour > 23 || minute > 59 || second > 59 {
		return nil, false
	}
	micro := 0
	if m[7] != "" {
		micro = num((m[7] + "000000")[:6])
		if len(m[7]) > 6 && m[7][6] > '4' {
			micro++
		}
	}
	zone := ""
	if m[9] != "" {
		h, mm := num(m[10]), num(m[11])
		if h*60+mm >= 24*60 {
			return nil, false
		}
		if h == 0 && mm == 0 {
			m[9] = "+"
		}
		zone = fmt.Sprintf("%s%02d:%02d", m[9], h, mm)
		if mm > 59 {
			zone = fmt.Sprintf("%s%02d:%02d", m[9], h+mm/60, mm%60)
		}
	} else if m[8] == "Z" {
		zone = "+00:00"
	}
	at := time.Date(year, time.Month(month), day, hour, minute, second, micro*1000, time.UTC)
	if at.Year() > 9999 {
		return nil, false
	}
	out := fmt.Sprintf("%04d-", at.Year()) + at.Format("01-02 15:04:05")
	if us := at.Nanosecond() / 1000; us != 0 {
		out += fmt.Sprintf(".%06d", us)
	}
	return out + zone, true
}

func base64Char(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '+' || r == '/'
}

func wholeBase64(text string) bool {
	quad, pads := 0, 0
	for _, r := range text {
		switch {
		case r == '=':
			if pads++; quad >= 2 && quad+pads >= 4 {
				return true
			}
		case base64Char(r):
			quad, pads = (quad+1)%4, 0
		}
	}
	return quad == 0
}

func binary(text string) (any, bool) {
	clean := strings.Map(func(r rune) rune {
		if base64Char(r) {
			return r
		}
		return -1
	}, text)
	raw, err := base64.RawStdEncoding.DecodeString(clean)
	if err != nil {
		return nil, false
	}
	return strings.ToValidUTF8(string(raw), "\ufffd"), true
}
