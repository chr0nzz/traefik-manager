package jsonin

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

var (
	ErrNotJSON   = errors.New("not valid JSON")
	ErrNotFinite = errors.New("JSON with NaN or Infinity")
	ErrSurrogate = errors.New("JSON text that is not valid Unicode")
	ErrTooDeep   = errors.New("JSON nested too deeply")
)

const MaxDigits = 4300

func Text(raw []byte) ([]byte, error) {
	text, err := decode(raw)
	if err != nil {
		return nil, err
	}
	if loneSurrogate(text) {
		return nil, ErrSurrogate
	}
	return text, nil
}

func decode(raw []byte) ([]byte, error) {
	has := func(p string) bool { return bytes.HasPrefix(raw, []byte(p)) }
	nul := func(i int) bool { return raw[i] == 0 }
	switch {
	case has("\x00\x00\xfe\xff"):
		return wide(raw[4:], binary.BigEndian)
	case has("\xff\xfe\x00\x00"):
		return wide(raw[4:], binary.LittleEndian)
	case has("\xfe\xff"):
		return pairs(raw[2:], binary.BigEndian)
	case has("\xff\xfe"):
		return pairs(raw[2:], binary.LittleEndian)
	case has("\xef\xbb\xbf"):
		return narrow(raw[3:])
	case len(raw) >= 4 && nul(0) && nul(1):
		return wide(raw, binary.BigEndian)
	case len(raw) >= 4 && nul(0):
		return pairs(raw, binary.BigEndian)
	case len(raw) >= 4 && nul(1) && nul(2) && nul(3):
		return wide(raw, binary.LittleEndian)
	case len(raw) >= 4 && nul(1):
		return pairs(raw, binary.LittleEndian)
	case len(raw) == 2 && nul(0):
		return pairs(raw, binary.BigEndian)
	case len(raw) == 2 && nul(1):
		return pairs(raw, binary.LittleEndian)
	}
	return narrow(raw)
}

func narrow(raw []byte) ([]byte, error) {
	if utf8.Valid(raw) {
		return raw, nil
	}
	half := false
	for i := 0; i < len(raw); {
		r, n := utf8.DecodeRune(raw[i:])
		if r == utf8.RuneError && n == 1 {
			if i+2 >= len(raw) || raw[i] != 0xed || raw[i+1] < 0xa0 || raw[i+1] > 0xbf || raw[i+2] < 0x80 || raw[i+2] > 0xbf {
				return nil, ErrNotJSON
			}
			half, n = true, 3
		}
		i += n
	}
	if half {
		return nil, ErrSurrogate
	}
	return raw, nil
}

func wide(raw []byte, order binary.ByteOrder) ([]byte, error) {
	if len(raw)%4 != 0 {
		return nil, ErrNotJSON
	}
	out := make([]byte, 0, len(raw)/2)
	for ; len(raw) > 0; raw = raw[4:] {
		v := order.Uint32(raw)
		if v >= 0xd800 && v <= 0xdfff {
			return nil, ErrSurrogate
		}
		if v > utf8.MaxRune {
			return nil, ErrNotJSON
		}
		out = utf8.AppendRune(out, rune(v))
	}
	return out, nil
}

func pairs(raw []byte, order binary.ByteOrder) ([]byte, error) {
	if len(raw)%2 != 0 {
		return nil, ErrNotJSON
	}
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i += 2 {
		r := rune(order.Uint16(raw[i:]))
		if utf16.IsSurrogate(r) {
			if i+3 >= len(raw) {
				return nil, ErrSurrogate
			}
			r = utf16.DecodeRune(r, rune(order.Uint16(raw[i+2:])))
			if r == utf8.RuneError {
				return nil, ErrSurrogate
			}
			i += 2
		}
		out = utf8.AppendRune(out, r)
	}
	return out, nil
}

func hex4(b []byte) (rune, bool) {
	if len(b) < 4 {
		return 0, false
	}
	var r rune
	for _, c := range b[:4] {
		switch {
		case c >= '0' && c <= '9':
			r = r<<4 | rune(c-'0')
		case c >= 'a' && c <= 'f':
			r = r<<4 | rune(c-'a'+10)
		case c >= 'A' && c <= 'F':
			r = r<<4 | rune(c-'A'+10)
		default:
			return 0, false
		}
	}
	return r, true
}

func loneSurrogate(text []byte) bool {
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' {
			continue
		}
		i++
		if i >= len(text) || text[i] != 'u' {
			continue
		}
		r, ok := hex4(text[i+1:])
		if !ok || !utf16.IsSurrogate(r) {
			continue
		}
		if r >= 0xdc00 || i+6 >= len(text) || text[i+5] != '\\' || text[i+6] != 'u' {
			return true
		}
		low, ok := hex4(text[i+7:])
		if !ok || low < 0xdc00 || low > 0xdfff {
			return true
		}
		i += 10
	}
	return false
}

func Why(text []byte) error {
	var out bytes.Buffer
	inString, found := false, false
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case inString && c == '\\' && i+1 < len(text):
			out.WriteByte(c)
			i++
			c = text[i]
		case c == '"':
			inString = !inString
		case !inString:
			word := ""
			for _, w := range []string{"NaN", "-Infinity", "Infinity"} {
				if bytes.HasPrefix(text[i:], []byte(w)) {
					word = w
					break
				}
			}
			if word != "" {
				found = true
				out.WriteByte('0')
				i += len(word) - 1
				continue
			}
		}
		out.WriteByte(c)
	}
	if found && json.Valid(out.Bytes()) {
		return ErrNotFinite
	}
	return ErrNotJSON
}

func LongNumber(n json.Number) bool {
	s := string(n)
	return len(s) > MaxDigits && !strings.ContainsAny(s, ".eE")
}

func Top(raw []byte, key string) (string, bool) {
	text, err := Text(raw)
	if err != nil {
		return "", false
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(text, &m) != nil {
		return "", false
	}
	var s any
	if json.Unmarshal(m[key], &s) != nil {
		return "", false
	}
	v, ok := s.(string)
	return v, ok
}
