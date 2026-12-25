package gate

import (
	"math"
	"strings"
	"testing"
)

func TestPyIntStringDigitLimit(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int64
		ok   bool
	}{
		{"+" + strings.Repeat("9", 4300), math.MaxInt64, true},
		{"-" + strings.Repeat("9", 4300), math.MinInt64, true},
		{strings.Repeat("9", 4300), math.MaxInt64, true},
		{"+" + strings.Repeat("9", 4301), 0, false},
		{strings.Repeat("9", 4301), 0, false},
		{strings.Repeat("1_", 4300) + "1", 0, false},
	} {
		if n, ok, _ := pyInt(c.in); ok != c.ok || n != c.want {
			t.Errorf("%d chars: got %d %v want %d %v", len(c.in), n, ok, c.want, c.ok)
		}
	}
}

func TestPyIntUnicodeDigits(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int64
		ok   bool
	}{
		{" ١٢ ", 12, true}, {"１２", 12, true}, {"٣", 3, true}, {"١_٢", 12, true},
		{"+٣", 3, true}, {"-１２", -12, true}, {"𝟙𝟚", 12, true}, {"　١٢　", 12, true},
		{"٣ ", 3, true}, {"²", 0, false}, {"١ ٢", 0, false}, {"１２.5", 0, false},
		{"\x1c3", 0, false}, {"3\x1f", 0, false}, {"\u180e3", 0, false}, {"\u200b3", 0, false}, {"\u00853", 3, true},
		{"\u20283", 3, true}, {"\v3\f", 3, true},
	} {
		if n, ok, _ := pyInt(c.in); ok != c.ok || n != c.want {
			t.Errorf("%q: got %d %v want %d %v", c.in, n, ok, c.want, c.ok)
		}
	}
}
