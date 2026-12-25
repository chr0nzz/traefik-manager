package pyurl

import (
	"strings"
	"testing"
)

func TestQuoteKeepsTheNameOneSegment(t *testing.T) {
	for in, want := range map[string]string{
		"app@file":        "app@file",
		"../../overview":  "..%2F..%2Foverview",
		"a?b#c":           "a%3Fb%23c",
		"a%2e":            "a%252e",
		"caf\u00e9":       "caf%C3%A9",
		"~_.-":            "~_.-",
		"a b+c:d;e=f&g$h": "a%20b%2Bc%3Ad%3Be%3Df%26g%24h",
		"x\\y":            "x%5Cy",
	} {
		got := Quote(in)
		if got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
		if strings.ContainsAny(got, "/?#\\") {
			t.Errorf("%q: %q leaves a separator", in, got)
		}
	}
}
