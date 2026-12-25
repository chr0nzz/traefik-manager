package i18n

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

func LanguageHref(tag, basePath, path, rawQuery string) string {
	var order []string
	values := map[string][]string{}
	for _, field := range strings.Split(rawQuery, "&") {
		if field == "" {
			continue
		}
		name, value, _ := strings.Cut(field, "=")
		if name = QueryText(name); name == "lang" {
			continue
		}
		if _, seen := values[name]; !seen {
			order = append(order, name)
		}
		values[name] = append(values[name], QueryText(value))
	}
	var query []string
	for _, name := range order {
		for _, value := range values[name] {
			query = append(query, quotePlus(name)+"="+quotePlus(value))
		}
	}
	out := basePath
	if tag != "" {
		out += "/" + tag
	}
	out += "/" + strings.TrimLeft(path, "/")
	if len(query) > 0 {
		out += "?" + strings.Join(query, "&")
	}
	return out
}

func QueryText(s string) string {
	s = strings.ReplaceAll(s, "+", " ")
	raw := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
				raw = append(raw, byte(n))
				i += 2
				continue
			}
		}
		raw = append(raw, s[i])
	}
	var b strings.Builder
	for len(raw) > 0 {
		r, n := utf8.DecodeRune(raw)
		if r == utf8.RuneError && n == 1 {
			fmt.Fprintf(&b, "%%%02X", raw[0])
		} else {
			b.Write(raw[:n])
		}
		raw = raw[n:]
	}
	return b.String()
}

func quotePlus(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '_', c == '.', c == '-', c == '~':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
