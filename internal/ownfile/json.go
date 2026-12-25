package ownfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const indentStep = "  "

func Marshal(v any) ([]byte, error) {
	var b strings.Builder
	if err := write(&b, v, "\n", 0); err != nil {
		return nil, err
	}
	b.WriteByte('\n')
	return []byte(b.String()), nil
}

func compact(v any) (string, error) {
	var b strings.Builder
	err := write(&b, v, "", 0)
	return b.String(), err
}

func write(b *strings.Builder, v any, nl string, depth int) error {
	if depth > maxDepth {
		return errors.New("nested too deep")
	}
	inner := nl
	if nl != "" {
		inner = nl + indentStep
	}
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case string:
		writeText(b, x)
	case Date:
		writeText(b, x.Text)
	case int:
		b.WriteString(strconv.Itoa(x))
	case int64:
		b.WriteString(strconv.FormatInt(x, 10))
	case json.Number:
		if n, ok := new(big.Int).SetString(string(x), 10); ok && len(x) <= maxDigits {
			b.WriteString(n.String())
			break
		}
		if f, err := x.Float64(); err == nil {
			b.WriteString(floatText(f))
			break
		}
		writeText(b, string(x))
	case float64:
		b.WriteString(floatText(x))
	case yamlrt.Map:
		if len(x) == 0 {
			b.WriteString("{}")
			break
		}
		b.WriteByte('{')
		for i, it := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(inner)
			writeText(b, it.Key)
			b.WriteString(": ")
			if err := write(b, it.Value, inner, depth+1); err != nil {
				return err
			}
		}
		b.WriteString(nl + "}")
	case []any:
		if len(x) == 0 {
			b.WriteString("[]")
			break
		}
		b.WriteByte('[')
		for i, it := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(inner)
			if err := write(b, it, inner, depth+1); err != nil {
				return err
			}
		}
		b.WriteString(nl + "]")
	default:
		return fmt.Errorf("cannot store a %T", v)
	}
	return nil
}

func floatText(f float64) string {
	switch {
	case math.IsNaN(f):
		return "null"
	case math.IsInf(f, 1):
		return "1e999"
	case math.IsInf(f, -1):
		return "-1e999"
	}
	if a := math.Abs(f); a != 0 && (a < 1e-4 || a >= 1e16) {
		return strconv.FormatFloat(f, 'e', -1, 64)
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

func writeText(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\f':
			b.WriteString(`\f`)
		case r == '\b':
			b.WriteString(`\b`)
		case r < 0x20 || r >= 0x7f && r <= 0xffff:
			fmt.Fprintf(b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
}

func parseJSON(text string) (v any, duplicates bool, err error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	d := &decoder{dec: dec}
	v, err = d.decode(0)
	if err != nil {
		return nil, false, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false, errors.New("text after the JSON value")
	}
	return v, d.duplicates, nil
}

type decoder struct {
	dec        *json.Decoder
	duplicates bool
	count      int
}

func (d *decoder) decode(depth int) (any, error) {
	if depth > maxDepth {
		return nil, errors.New("nested too deep")
	}
	if d.count++; d.count > maxNodes {
		return nil, errors.New("too many values")
	}
	dec := d.dec
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Number:
		return number(string(t)), nil
	case json.Delim:
		if t == '{' {
			m := newMapBuilder(0)
			for dec.More() {
				k, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := k.(string)
				if !ok {
					return nil, errors.New("a key is not text")
				}
				v, err := d.decode(depth + 1)
				if err != nil {
					return nil, err
				}
				d.duplicates = m.set(key, v) || d.duplicates
			}
			_, err := dec.Token()
			return m.items, err
		}
		if t != '[' {
			return nil, fmt.Errorf("unexpected %s", t)
		}
		l := []any{}
		for dec.More() {
			v, err := d.decode(depth + 1)
			if err != nil {
				return nil, err
			}
			l = append(l, v)
		}
		_, err := dec.Token()
		return l, err
	}
	return tok, nil
}

func number(s string) any {
	if strings.ContainsAny(s, ".eE") {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return s
		}
		return f
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n
	}
	if len(s) > maxDigits {
		return s
	}
	return json.Number(s)
}

func isJSON(blob []byte) bool {
	return utf8.Valid(blob) && json.Valid(bytes.TrimPrefix(blob, []byte("\ufeff")))
}
