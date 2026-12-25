package acmestore

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/settings"
)

const (
	maxDepth  = 200
	maxDigits = 4300
)

var errDeep = errors.New("the file is nested too deeply")

type Object struct {
	keys []string
	vals map[string]any
}

func newObject() *Object { return &Object{vals: map[string]any{}} }

func (o *Object) Get(k string) (any, bool) {
	v, ok := o.vals[k]
	return v, ok
}

func jsonNumber(n number) json.Number { return json.Number(n) }

func (o *Object) set(k string, v any) {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

type number string

func (n number) isFloat() bool {
	return strings.ContainsAny(string(n), ".eEN") || strings.HasSuffix(string(n), "Infinity")
}

type syntaxError struct {
	msg string
	src string
	pos int
}

func (e *syntaxError) Error() string {
	head := e.src[:min(e.pos, len(e.src))]
	line := strings.Count(head, "\n") + 1
	char := utf8.RuneCountInString(head)
	col := char + 1
	if i := strings.LastIndexByte(head, '\n'); i >= 0 {
		col = utf8.RuneCountInString(head[i+1:]) + 1
	}
	return fmt.Sprintf("%s: line %d column %d (char %d)", e.msg, line, col, char)
}

type parser struct {
	s     string
	depth int
}

func (p *parser) fail(msg string, pos int) error { return &syntaxError{msg, p.s, pos} }

func (p *parser) space(i int) int {
	for i < len(p.s) && (p.s[i] == ' ' || p.s[i] == '\t' || p.s[i] == '\n' || p.s[i] == '\r') {
		i++
	}
	return i
}

func (p *parser) is(i int, c byte) bool { return i < len(p.s) && p.s[i] == c }

func parseJSON(s string) (any, error) {
	p := &parser{s: s}
	if strings.HasPrefix(s, "\ufeff") {
		return nil, p.fail("Unexpected UTF-8 BOM (decode using utf-8-sig)", 0)
	}
	v, i, err := p.value(p.space(0))
	if err != nil {
		return nil, err
	}
	if i = p.space(i); i != len(s) {
		return nil, p.fail("Extra data", i)
	}
	return v, nil
}

func (p *parser) value(i int) (any, int, error) {
	if i >= len(p.s) {
		return nil, i, p.fail("Expecting value", i)
	}
	for _, w := range []struct {
		text string
		val  any
	}{{"null", nil}, {"true", true}, {"false", false}, {"NaN", number("NaN")}, {"Infinity", number("Infinity")}, {"-Infinity", number("-Infinity")}} {
		if strings.HasPrefix(p.s[i:], w.text) {
			return w.val, i + len(w.text), nil
		}
	}
	switch p.s[i] {
	case '"':
		return p.str(i + 1)
	case '{', '[':
		if p.depth++; p.depth > maxDepth {
			return nil, i, errDeep
		}
		defer func() { p.depth-- }()
		if p.s[i] == '{' {
			return p.object(i + 1)
		}
		return p.list(i + 1)
	}
	return p.num(i)
}

func (p *parser) object(i int) (any, int, error) {
	o := newObject()
	i = p.space(i)
	if p.is(i, '}') {
		return o, i + 1, nil
	}
	for {
		if !p.is(i, '"') {
			return nil, i, p.fail("Expecting property name enclosed in double quotes", i)
		}
		k, next, err := p.str(i + 1)
		if err != nil {
			return nil, i, err
		}
		if i = p.space(next); !p.is(i, ':') {
			return nil, i, p.fail("Expecting ':' delimiter", i)
		}
		v, next, err := p.value(p.space(i + 1))
		if err != nil {
			return nil, i, err
		}
		o.set(k.(string), v)
		if i = p.space(next); p.is(i, '}') {
			return o, i + 1, nil
		}
		if !p.is(i, ',') {
			return nil, i, p.fail("Expecting ',' delimiter", i)
		}
		i = p.space(i + 1)
	}
}

func (p *parser) list(i int) (any, int, error) {
	l := []any{}
	i = p.space(i)
	if p.is(i, ']') {
		return l, i + 1, nil
	}
	for {
		v, next, err := p.value(i)
		if err != nil {
			return nil, i, err
		}
		l = append(l, v)
		if i = p.space(next); p.is(i, ']') {
			return l, i + 1, nil
		}
		if !p.is(i, ',') {
			return nil, i, p.fail("Expecting ',' delimiter", i)
		}
		i = p.space(i + 1)
	}
}

func (p *parser) digits(i int) int {
	for i < len(p.s) && p.s[i] >= '0' && p.s[i] <= '9' {
		i++
	}
	return i
}

func (p *parser) num(start int) (any, int, error) {
	i := start
	if p.is(i, '-') {
		i++
	}
	switch {
	case p.is(i, '0'):
		i++
	case p.digits(i) > i:
		i = p.digits(i)
	default:
		return nil, start, p.fail("Expecting value", start)
	}
	whole := i
	if p.is(i, '.') && p.digits(i+1) > i+1 {
		i = p.digits(i + 1)
	}
	if p.is(i, 'e') || p.is(i, 'E') {
		j := i + 1
		if p.is(j, '+') || p.is(j, '-') {
			j++
		}
		if p.digits(j) > j {
			i = p.digits(j)
		}
	}
	if i == whole && whole-start > maxDigits {
		return nil, start, p.fail("The number is too long", start)
	}
	return number(p.s[start:i]), i, nil
}

func (p *parser) hex(i int) (rune, bool) {
	if i+4 > len(p.s) {
		return 0, false
	}
	var n rune
	for _, c := range []byte(p.s[i : i+4]) {
		switch {
		case c >= '0' && c <= '9':
			n = n<<4 | rune(c-'0')
		case c >= 'a' && c <= 'f':
			n = n<<4 | rune(c-'a'+10)
		case c >= 'A' && c <= 'F':
			n = n<<4 | rune(c-'A'+10)
		default:
			return 0, false
		}
	}
	return n, true
}

func putRune(b *strings.Builder, r rune) {
	if r >= 0xd800 && r <= 0xdfff {
		b.Write([]byte{0xe0 | byte(r>>12), 0x80 | byte(r>>6)&0x3f, 0x80 | byte(r)&0x3f})
		return
	}
	b.WriteRune(r)
}

const escapes = "\"\"\\\\//b\bf\fn\nr\rt\t"

func (p *parser) str(i int) (any, int, error) {
	begin := i - 1
	var b strings.Builder
	for {
		start := i
		for i < len(p.s) && p.s[i] != '"' && p.s[i] != '\\' {
			if p.s[i] < 0x20 {
				return nil, i, p.fail("Invalid control character at", i)
			}
			i++
		}
		if i >= len(p.s) {
			return nil, i, p.fail("Unterminated string starting at", begin)
		}
		b.WriteString(p.s[start:i])
		if p.s[i] == '"' {
			return b.String(), i + 1, nil
		}
		if i++; i >= len(p.s) {
			return nil, i, p.fail("Unterminated string starting at", begin)
		}
		if c := p.s[i]; c != 'u' {
			at := -1
			for k := 0; k < len(escapes); k += 2 {
				if escapes[k] == c {
					at = k + 1
				}
			}
			if at < 0 {
				return nil, i, p.fail(`Invalid \escape`, i-1)
			}
			b.WriteByte(escapes[at])
			i++
			continue
		}
		i++
		r, ok := p.hex(i)
		if !ok || i+4 >= len(p.s) {
			return nil, i, p.fail(`Invalid \uXXXX escape`, i-1)
		}
		i += 4
		if r >= 0xd800 && r <= 0xdbff && i+6 < len(p.s) && p.s[i] == '\\' && p.s[i+1] == 'u' {
			low, ok := p.hex(i + 2)
			if !ok {
				return nil, i, p.fail(`Invalid \uXXXX escape`, i+1)
			}
			if low >= 0xdc00 && low <= 0xdfff {
				r = 0x10000 + (r-0xd800)<<10 + (low - 0xdc00)
				i += 6
			}
		}
		putRune(&b, r)
	}
}

func dumpJSON(v any) []byte {
	var b strings.Builder
	dump(&b, v, 0)
	return []byte(b.String())
}

func newline(b *strings.Builder, depth int) {
	b.WriteByte('\n')
	for range depth {
		b.WriteString("  ")
	}
}

func dump(b *strings.Builder, v any, depth int) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case string:
		dumpString(b, x)
	case number:
		b.WriteString(x.text())
	case []any:
		if len(x) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			newline(b, depth+1)
			dump(b, e, depth+1)
		}
		newline(b, depth)
		b.WriteByte(']')
	case *Object:
		if len(x.keys) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		for i, k := range x.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			newline(b, depth+1)
			dumpString(b, k)
			b.WriteString(": ")
			dump(b, x.vals[k], depth+1)
		}
		newline(b, depth)
		b.WriteByte('}')
	}
}

func (n number) text() string {
	if !n.isFloat() {
		if n == "-0" {
			return "0"
		}
		return string(n)
	}
	if n == "NaN" || strings.HasSuffix(string(n), "Infinity") {
		return string(n)
	}
	f, _ := strconv.ParseFloat(string(n), 64)
	switch a := math.Abs(f); {
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case a != 0 && (a < 1e-4 || a >= 1e16):
		return strconv.FormatFloat(f, 'e', -1, 64)
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

func dumpString(b *strings.Builder, s string) {
	const hexDigits = "0123456789abcdef"
	unit := func(r rune) {
		b.WriteString(`\u`)
		for shift := 12; shift >= 0; shift -= 4 {
			b.WriteByte(hexDigits[r>>shift&15])
		}
	}
	b.WriteByte('"')
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			i++
			switch {
			case c == '"' || c == '\\':
				b.WriteByte('\\')
				b.WriteByte(c)
			case c >= 0x20 && c < 0x7f:
				b.WriteByte(c)
			case c == '\n':
				b.WriteString(`\n`)
			case c == '\r':
				b.WriteString(`\r`)
			case c == '\t':
				b.WriteString(`\t`)
			case c == '\f':
				b.WriteString(`\f`)
			case c == '\b':
				b.WriteString(`\b`)
			default:
				unit(rune(c))
			}
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 && i+3 <= len(s) {
			r, size = rune(s[i]&0x0f)<<12|rune(s[i+1]&0x3f)<<6|rune(s[i+2]&0x3f), 3
		}
		i += size
		if r > 0xffff {
			r -= 0x10000
			unit(0xd800 + r>>10)
			unit(0xdc00 + r&0x3ff)
			continue
		}
		unit(r)
	}
	b.WriteByte('"')
}

func plain(v any) any {
	switch x := v.(type) {
	case string:
		return strings.ToValidUTF8(x, "\ufffd")
	case number:
		if x == "NaN" || strings.HasSuffix(string(x), "Infinity") {
			return string(x)
		}
		return settings.FromJSON(json.Number(x))
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = plain(e)
		}
		return out
	case *Object:
		out := make(map[string]any, len(x.keys))
		for _, k := range x.keys {
			out[strings.ToValidUTF8(k, "\ufffd")] = plain(x.vals[k])
		}
		return out
	}
	return v
}
