package pyjson

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/jsonin"
)

func TestLoadsLikePython(t *testing.T) {
	for in, want := range map[string]error{
		`{"a": 1, "a": 2}`: nil, "\xef\xbb\xbf[1]": nil, "\xff\xfe[\x001\x00]\x00": nil, "\x00[\x001\x00]": nil, `"\ud83d\ude00"`: nil,
		"": jsonin.ErrNotJSON, "[1] x": jsonin.ErrNotJSON, "[1,]": jsonin.ErrNotJSON, "\xff": jsonin.ErrNotJSON,
		"[NaN]": jsonin.ErrNotFinite, `{"a": -Infinity}`: jsonin.ErrNotFinite, `["NaN" x`: jsonin.ErrNotJSON,
		`"\ud800"`: jsonin.ErrSurrogate, "\"\xed\xa0\x80\"": jsonin.ErrSurrogate, `"\ude00\ud83d"`: jsonin.ErrSurrogate,
		strings.Repeat("[", 5000) + strings.Repeat("]", 5000): ErrTooDeep,
	} {
		if _, err := Loads([]byte(in)); !errors.Is(err, want) || (want == nil) != (err == nil) {
			t.Errorf("%.40q: %v, want %v", in, err, want)
		}
	}
}

func FuzzLoads(f *testing.F) {
	for _, s := range []string{`{"a": [1, "x", null, true, 1e400]}`, "\xff\xfe[\x00", `"\ud800"`, "[NaN, Infinity]", strings.Repeat("[", 600), "\x00\x00\xfe\xff\x00\x00\x001"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		start := time.Now()
		_, err := Loads(raw)
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("%d bytes took %v", len(raw), took)
		}
		if err != nil && !errors.Is(err, jsonin.ErrNotJSON) && !errors.Is(err, jsonin.ErrNotFinite) && !errors.Is(err, jsonin.ErrSurrogate) && !errors.Is(err, ErrTooDeep) {
			t.Errorf("%q: %v", raw, err)
		}
		if err == nil && raw[0] >= 0x20 && raw[0] < 0x80 && len(raw) > 3 && raw[1] != 0 && !json.Valid(raw) {
			t.Errorf("%q was read", raw)
		}
	})
}
