package pyjson

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestDeepJSONIsRefused(t *testing.T) {
	for _, pair := range [][2]string{{"[", "]"}, {`{"a":`, "}"}} {
		nested := func(n int) string { return strings.Repeat(pair[0], n) + "1" + strings.Repeat(pair[1], n) }
		if _, err := DecodeValue(json.NewDecoder(strings.NewReader(nested(MaxDepth)))); err != nil {
			t.Errorf("%d levels: %v", MaxDepth, err)
		}
		for _, n := range []int{MaxDepth + 1, 3_000_000} {
			if _, err := DecodeValue(json.NewDecoder(strings.NewReader(nested(n)))); !errors.Is(err, ErrTooDeep) {
				t.Errorf("%d levels: %v", n, err)
			}
		}
	}
}
