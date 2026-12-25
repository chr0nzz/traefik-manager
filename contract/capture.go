package main

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var totpRe = regexp.MustCompile(`\{\{TOTP:([A-Z2-7]+=*)\}\}`)

func totp(secret string, at time.Time) (string, error) {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.TrimRight(strings.ToUpper(secret), "="))
	if err != nil {
		return "", err
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(at.Unix()/30))
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	code := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", code%1000000), nil
}

func expandTOTP(s string, at time.Time) string {
	return totpRe.ReplaceAllStringFunc(s, func(m string) string {
		code, err := totp(totpRe.FindStringSubmatch(m)[1], at)
		if err != nil {
			return m
		}
		return code
	})
}

var captureName = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

var reservedNames = map[string]bool{"CONFIG": true, "LOGS": true, "STUB": true, "TRAEFIK": true, "TMP": true, "TARGET": true, "CSRF": true, "IGNORED": true}

func lookupPath(v any, path string) (any, error) {
	if !strings.HasPrefix(path, "$") {
		return nil, fmt.Errorf("path %q must start with $", path)
	}
	rest := path[1:]
	cur := v
	for rest != "" {
		switch rest[0] {
		case '.':
			end := strings.IndexAny(rest[1:], ".[")
			key := rest[1:]
			if end >= 0 {
				key = rest[1 : end+1]
				rest = rest[end+1:]
			} else {
				rest = ""
			}
			m, ok := cur.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s: not an object at %q", path, key)
			}
			cur, ok = m[key]
			if !ok {
				return nil, fmt.Errorf("%s: no key %q", path, key)
			}
		case '[':
			end := strings.IndexByte(rest, ']')
			if end < 0 {
				return nil, fmt.Errorf("%s: unclosed [", path)
			}
			i, err := strconv.Atoi(rest[1:end])
			if err != nil {
				return nil, fmt.Errorf("%s: bad index", path)
			}
			rest = rest[end+1:]
			a, ok := cur.([]any)
			if !ok || i < 0 || i >= len(a) {
				return nil, fmt.Errorf("%s: index %d out of range", path, i)
			}
			cur = a[i]
		default:
			return nil, fmt.Errorf("%s: bad path", path)
		}
	}
	return cur, nil
}

func captureValue(source string, body []byte, location string) (any, error) {
	switch {
	case source == "csrf":
		if t := findCSRF(string(body)); t != "" {
			return t, nil
		}
		return nil, fmt.Errorf("capture csrf: no csrf_token in the answer")
	case strings.HasPrefix(source, "location:"):
		u, err := url.Parse(location)
		if err != nil || location == "" {
			return nil, fmt.Errorf("capture %s: no Location header", source)
		}
		key := strings.TrimPrefix(source, "location:")
		if v := u.Query().Get(key); v != "" {
			return v, nil
		}
		return nil, fmt.Errorf("capture %s: no %q in %s", source, key, location)
	}
	var raw any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("capture %s: answer is not JSON", source)
	}
	return lookupPath(raw, source)
}

func (e *Env) capture(c *Case, body []byte, location string) error {
	for name, path := range c.Capture {
		if !captureName.MatchString(name) || reservedNames[name] {
			return fmt.Errorf("capture name %q must be UPPER_CASE and not reserved", name)
		}
		v, err := captureValue(path, body, location)
		if err != nil {
			return err
		}
		var s string
		switch t := v.(type) {
		case string:
			s = t
		case float64:
			s = strconv.FormatFloat(t, 'f', -1, 64)
		default:
			return fmt.Errorf("capture %s: %s is not a string or number", name, path)
		}
		if s == "" {
			return fmt.Errorf("capture %s: %s is empty", name, path)
		}
		if e.caught == nil {
			e.caught = map[string]string{}
		}
		e.caught[name] = s
	}
	return nil
}
