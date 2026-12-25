package settings

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

func oneLineList(n int, item string) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = fmt.Sprintf("%s%d", item, i)
	}
	return "x: [" + strings.Join(parts, ", ") + "]\n"
}

func TestUnusualCheckOnOneLongLine(t *testing.T) {
	for _, item := range []string{"a", "\u00e9"} {
		src := oneLineList(100000, item)
		limit := linearLimit(t, []byte(src))
		start := time.Now()
		if _, err := Document([]byte(src)); err != nil {
			t.Fatalf("%q: %v", item, err)
		}
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
			t.Fatal(err)
		}
		if f := UnusualYAML(src, &doc); f != "" {
			t.Fatalf("%q: %s", item, f)
		}
		if d := time.Since(start); d > limit {
			t.Fatalf("%q: %v, limit %v", item, d, limit)
		}
	}
}

func TestUnusualColumnsCountRunes(t *testing.T) {
	cases := map[string]string{
		"x: [\u00e9\u00e9, !t a]\n":           featureTag,
		"x: [\u00e9\u00e9, &a !t b]\n":        featureTag,
		"x: [\u00e9\u00e9, b, \u2603]\n":      "",
		"x: {\u00e9: \u00e9, \u00fc: !t a}\n": featureTag,
		"x: [aa, !t a]\n":                     featureTag,
	}
	for src, want := range cases {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
			t.Fatal(err)
		}
		if got := UnusualYAML(src, &doc); got != want {
			t.Errorf("%q: %q want %q", src, got, want)
		}
	}
}

func TestSourceLinesAt(t *testing.T) {
	s := splitSource("ab\n\u00e9b\n")
	for _, c := range []struct {
		line, col int
		want      string
		ok        bool
	}{
		{1, 1, "ab", true}, {1, 3, "", true}, {1, 4, "", false},
		{2, 2, "b", true}, {2, 3, "", true}, {2, 4, "", false},
		{0, 1, "", false}, {4, 1, "", false}, {1, 0, "", false},
	} {
		off, ok := s.at(c.line, c.col)
		got := ""
		if ok {
			got = s.lines[c.line-1][off:]
		}
		if got != c.want || ok != c.ok {
			t.Errorf("%d:%d = %q %v", c.line, c.col, got, ok)
		}
	}
}

func linearLimit(t *testing.T, src []byte) time.Duration {
	t.Helper()
	start := time.Now()
	var n yaml.Node
	if err := yaml.Unmarshal(src, &n); err != nil {
		t.Fatal(err)
	}
	return time.Second + 10*time.Since(start)
}

func TestAnchorsWithoutSpacesOnOneLine(t *testing.T) {
	for _, item := range []string{"x", "\u00e9"} {
		parts := make([]string, 40000)
		for i := range parts {
			parts[i] = fmt.Sprintf("&a%d", i)
		}
		src := item + ": [" + strings.Join(parts, ",") + "]\n"
		limit := linearLimit(t, []byte(src))
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if f := UnusualYAML(src, &doc); f != "" {
			t.Fatalf("%q: %s", item, f)
		}
		if d := time.Since(start); d > limit {
			t.Fatalf("%q: %v, limit %v", item, d, limit)
		}
	}
}

func refStartsWithTag(text string) bool {
	for range 2 {
		switch {
		case strings.HasPrefix(text, "!"):
			return true
		case strings.HasPrefix(text, "&"):
			end := strings.IndexAny(text, " \t")
			if end < 0 {
				return false
			}
			text = strings.TrimLeft(text[end:], " \t")
		default:
			return false
		}
	}
	return false
}

func TestStartsWithTagMatchesScan(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	alphabet := []byte("&&!! \ta,")
	for range 3000 {
		n := 1 + rng.IntN(12)
		b := make([]byte, n)
		for i := range b {
			b[i] = alphabet[rng.IntN(len(alphabet))]
		}
		s := splitSource(string(b) + "\n" + string(b))
		for range 3 {
			line := 1 + rng.IntN(2)
			for range 6 {
				p := rng.IntN(n)
				if got, want := s.startsWithTag(line, p), refStartsWithTag(string(b[p:])); got != want {
					t.Fatalf("%q at %d: %v want %v", b, p, got, want)
				}
			}
		}
	}
}
