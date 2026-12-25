package auth

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

const (
	SessionCookieName = "session"
	SessionLifetime   = 7 * 24 * time.Hour

	sessionVersion   = 2
	sessionPurpose   = "traefik-manager session cookie"
	maxSessionCookie = 4000
)

var (
	ErrSessionTooLarge = errors.New("the session does not fit in a cookie")
	errNoSession       = errors.New("not a session of this program")
	errSessionExpired  = errors.New("session expired")
)

type Session map[string]any

type SessionCodec struct{ seal cipher.AEAD }

func NewSessionCodec(secretKey []byte) *SessionCodec {
	key, err := hkdf.Key(sha256.New, secretKey, nil, sessionPurpose, 32)
	if err != nil {
		panic(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	seal, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		panic(err)
	}
	return &SessionCodec{seal: seal}
}

var sessionLabel = []byte{sessionVersion}

func (c *SessionCodec) Encode(s Session, now time.Time) (string, error) {
	var b bytes.Buffer
	err := (jsonWriter{plain: true}).write(&b, map[string]any(s))
	if err != nil {
		return "", err
	}
	plain := append(binary.BigEndian.AppendUint64(nil, uint64(now.Unix())), b.Bytes()...)
	out := base64.RawURLEncoding.EncodeToString(c.seal.Seal([]byte{sessionVersion}, nil, plain, sessionLabel))
	if len(out) > maxSessionCookie {
		return "", ErrSessionTooLarge
	}
	return out, nil
}

func (c *SessionCodec) Decode(cookie string, now time.Time) (Session, error) {
	if len(cookie) > maxSessionCookie || strings.ContainsAny(cookie, "\r\n") {
		return nil, errNoSession
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(cookie)
	if err != nil || len(raw) == 0 || raw[0] != sessionVersion {
		return nil, errNoSession
	}
	plain, err := c.seal.Open(nil, nil, raw[1:], sessionLabel)
	if err != nil || len(plain) < 8 {
		return nil, errNoSession
	}
	age := now.Unix() - int64(binary.BigEndian.Uint64(plain))
	if age < 0 || age > int64(SessionLifetime/time.Second) {
		return nil, errSessionExpired
	}
	dec := json.NewDecoder(bytes.NewReader(plain[8:]))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil || out == nil {
		return nil, errNoSession
	}
	return Session(out), nil
}

func PyJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	if err := (jsonWriter{}).write(&b, v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func (s Session) Bool(key string) bool {
	v, _ := s[key].(bool)
	return v
}

func (s Session) Str(key string) string {
	v, _ := s[key].(string)
	return v
}

func (s Session) Has(key string) bool {
	_, ok := s[key]
	return ok
}

func (s Session) Number(key string) (float64, bool) {
	switch v := s[key].(type) {
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	case float64:
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case bool:
		if v {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

func (s Session) Int(key string) (int64, bool) {
	switch v := s[key].(type) {
	case json.Number:
		n, err := v.Int64()
		return n, err == nil
	case int:
		return int64(v), true
	case int64:
		return v, true
	}
	return 0, false
}

type jsonWriter struct{ plain bool }

func (w jsonWriter) write(b *bytes.Buffer, v any) error {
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
		w.text(b, x)
	case json.Number:
		if _, err := strconv.ParseFloat(string(x), 64); err != nil && !errors.Is(err, strconv.ErrRange) {
			return errors.New("invalid number")
		}
		b.WriteString(string(x))
	case int:
		b.WriteString(strconv.Itoa(x))
	case int64:
		b.WriteString(strconv.FormatInt(x, 10))
	case float64:
		s, err := pyFloat(x)
		if err != nil {
			return err
		}
		b.WriteString(s)
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := w.write(b, e); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return pyLess(keys[i], keys[j]) })
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			w.text(b, k)
			b.WriteByte(':')
			if err := w.write(b, x[k]); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	case Session:
		return w.write(b, map[string]any(x))
	default:
		return errors.New("unsupported session value")
	}
	return nil
}

func pyLess(a, b string) bool {
	ra, rb := []rune(a), []rune(b)
	for i := 0; i < len(ra) && i < len(rb); i++ {
		if ra[i] != rb[i] {
			return ra[i] < rb[i]
		}
	}
	return len(ra) < len(rb)
}

func pyFloat(f float64) (string, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "", errors.New("unsupported float")
	}
	a := math.Abs(f)
	if a != 0 && (a < 1e-4 || a >= 1e16) {
		return strconv.FormatFloat(f, 'e', -1, 64), nil
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.ContainsAny(s, ".e") {
		s += ".0"
	}
	return s, nil
}

const hexDigits = "0123456789abcdef"

func (w jsonWriter) text(b *bytes.Buffer, s string) {
	b.WriteByte('"')
	for _, r := range s {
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
			if r >= 0x20 && r < 0x7f || w.plain && r > 0x9f {
				b.WriteRune(r)
			} else if r > 0xffff {
				r1, r2 := utf16.EncodeRune(r)
				writeU(b, r1)
				writeU(b, r2)
			} else {
				writeU(b, r)
			}
		}
	}
	b.WriteByte('"')
}

func writeU(b *bytes.Buffer, r rune) {
	b.WriteString(`\u`)
	b.WriteByte(hexDigits[r>>12&0xf])
	b.WriteByte(hexDigits[r>>8&0xf])
	b.WriteByte(hexDigits[r>>4&0xf])
	b.WriteByte(hexDigits[r&0xf])
}
