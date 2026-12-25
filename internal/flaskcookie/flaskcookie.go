package flaskcookie

import (
	"bytes"
	"compress/zlib"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

const maxPayload = 1 << 16

var errBad = errors.New("not a session of v1")

type Codec struct{ key []byte }

func New(secretKey []byte) *Codec {
	mac := hmac.New(sha1.New, secretKey)
	mac.Write([]byte("cookie-session"))
	return &Codec{key: mac.Sum(nil)}
}

func Plain(s auth.Session) auth.Session {
	if s == nil {
		return nil
	}
	return auth.Session(plain(map[string]any(s)).(map[string]any))
}

func plain(v any) any {
	switch x := v.(type) {
	case map[string]any:
		if tuple, ok := x[" t"].([]any); ok && len(x) == 1 {
			return plain(tuple)
		}
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = plain(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = plain(e)
		}
		return out
	}
	return v
}

func Translate(cookie string, secretKey []byte, now time.Time) string {
	s, err := New(secretKey).Decode(cookie, now)
	if err != nil {
		return cookie
	}
	own, err := auth.NewSessionCodec(secretKey).Encode(s, now)
	if err != nil {
		return cookie
	}
	return own
}

func (c *Codec) sign(value []byte) []byte {
	mac := hmac.New(sha1.New, c.key)
	mac.Write(value)
	return mac.Sum(nil)
}

func (c *Codec) Decode(cookie string, now time.Time) (auth.Session, error) {
	if len(cookie) > maxPayload {
		return nil, errBad
	}
	i := strings.LastIndexByte(cookie, '.')
	if i < 0 {
		return nil, errBad
	}
	value, sigText := cookie[:i], cookie[i+1:]
	sig, err := base64.RawURLEncoding.DecodeString(sigText)
	if err != nil || !hmac.Equal(sig, c.sign([]byte(value))) {
		return nil, errBad
	}
	j := strings.LastIndexByte(value, '.')
	if j < 0 {
		return nil, errBad
	}
	payload, tsText := value[:j], value[j+1:]
	tsBytes, err := base64.RawURLEncoding.DecodeString(tsText)
	if err != nil || len(tsBytes) > 8 {
		return nil, errBad
	}
	var buf [8]byte
	copy(buf[8-len(tsBytes):], tsBytes)
	ts := binary.BigEndian.Uint64(buf[:])
	if ts > math.MaxInt64 {
		return nil, errBad
	}
	age := now.Unix() - int64(ts)
	if age > int64(auth.SessionLifetime/time.Second) || age < 0 {
		return nil, errBad
	}
	compressed := strings.HasPrefix(payload, ".")
	if compressed {
		payload = payload[1:]
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return nil, errBad
	}
	if compressed {
		zr, err := zlib.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, errBad
		}
		raw, err = io.ReadAll(io.LimitReader(zr, maxPayload*16))
		if err != nil {
			return nil, errBad
		}
	}
	if !utf8.Valid(raw) {
		return nil, errBad
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil || out == nil {
		return nil, errBad
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errBad
	}
	return auth.Session(plain(out).(map[string]any)), nil
}
