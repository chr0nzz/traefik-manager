package pyjson

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func Dump(v any) string {
	var b strings.Builder
	dumpJSON(&b, v)
	return b.String()
}

func dumpJSON(b *strings.Builder, v any) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case string:
		b.WriteByte('"')
		for _, r := range x {
			switch r {
			case '"':
				b.WriteString(`\"`)
			case '\\':
				b.WriteString(`\\`)
			case '\n':
				b.WriteString(`\n`)
			case '\r':
				b.WriteString(`\r`)
			case '\t':
				b.WriteString(`\t`)
			case '\b':
				b.WriteString(`\b`)
			case '\f':
				b.WriteString(`\f`)
			default:
				if r >= 0x20 && r < 0x7f {
					b.WriteRune(r)
				} else if r > 0xffff {
					a, c := utf16.EncodeRune(r)
					b.WriteString(uhex(a) + uhex(c))
				} else {
					b.WriteString(uhex(r))
				}
			}
		}
		b.WriteByte('"')
	case int64:
		b.WriteString(strconv.FormatInt(x, 10))
	case json.Number:
		b.WriteString(string(x))
	case float64:
		switch {
		case math.IsNaN(x):
			b.WriteString("NaN")
		case math.IsInf(x, 1):
			b.WriteString("Infinity")
		case math.IsInf(x, -1):
			b.WriteString("-Infinity")
		default:
			b.WriteString(settings.PyStr(x))
		}
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteString(", ")
			}
			dumpJSON(b, e)
		}
		b.WriteByte(']')
	case yamlrt.Map:
		b.WriteByte('{')
		for i, it := range x {
			if i > 0 {
				b.WriteString(", ")
			}
			dumpJSON(b, it.Key)
			b.WriteString(": ")
			dumpJSON(b, it.Value)
		}
		b.WriteByte('}')
	default:
		dumpJSON(b, settings.PyStr(v))
	}
}

func uhex(r rune) string {
	const h = "0123456789abcdef"
	return `\u` + string([]byte{h[r>>12&0xf], h[r>>8&0xf], h[r>>4&0xf], h[r&0xf]})
}
