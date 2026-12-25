package pyjson

import (
	"encoding/json"
	"math"
	"regexp"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/jsonin"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

var pythonExtras = regexp.MustCompile(`NaN|Infinity`)

func HasSurrogateEscape(raw []byte) bool {
	inString, escaped := false, false
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		switch {
		case escaped:
			escaped = false
			if ch == 'u' && i+2 < len(raw) && (raw[i+1] == 'd' || raw[i+1] == 'D') && strings.IndexByte("89abAB", raw[i+2]) >= 0 {
				return true
			}
		case inString && ch == '\\':
			escaped = true
		case ch == '"':
			inString = !inString
		}
	}
	return false
}

func HasPythonExtras(raw []byte) bool { return pythonExtras.Match(raw) }

const MaxDepth = 500

var ErrTooDeep = jsonin.ErrTooDeep

func DecodeValue(dec *json.Decoder) (any, error) { return decodeValue(dec, 0) }

func decodeValue(dec *json.Decoder, depth int) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		if depth >= MaxDepth {
			return nil, ErrTooDeep
		}
		switch t {
		case '{':
			m := yamlrt.Map{}
			index := map[string]int{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, _ := kt.(string)
				v, err := decodeValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				if i, ok := index[k]; ok {
					m[i].Value = v
					continue
				}
				index[k] = len(m)
				m = append(m, yamlrt.Item{Key: k, Value: v})
			}
			_, err := dec.Token()
			return m, err
		case '[':
			l := []any{}
			for dec.More() {
				v, err := decodeValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				l = append(l, v)
			}
			_, err := dec.Token()
			return l, err
		}
	case json.Number:
		if jsonin.LongNumber(t) {
			return nil, jsonin.ErrNotJSON
		}
		v := settings.FromJSON(t)
		if f, ok := v.(float64); ok && math.IsInf(f, 0) {
			return nil, jsonin.ErrNotFinite
		}
		return v, nil
	}
	return tok, nil
}
