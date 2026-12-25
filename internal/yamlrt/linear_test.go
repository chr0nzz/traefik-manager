package yamlrt

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

func refByteCol(s string, runeCol int) int {
	i := 0
	for n := 0; n < runeCol && i < len(s); n++ {
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return i
}

func refInsertFolds(text []rune, folds []int) []rune {
	out := append([]rune(nil), text...)
	for i := len(folds) - 1; i >= 0; i-- {
		p := folds[i]
		if p > 0 && p+1 < len(out) && out[p] == ' ' && !unicode.IsSpace(out[p-1]) && !unicode.IsSpace(out[p+1]) {
			out = append(out[:p], append([]rune{'\a'}, out[p:]...)...)
		}
	}
	return out
}

func within(t *testing.T, what string, src string, f func()) {
	t.Helper()
	limit := linearLimit(t, []byte(src))
	start := time.Now()
	f()
	if d := time.Since(start); d > limit {
		t.Fatalf("%s: %v, limit %v", what, d, limit)
	}
}

func TestQuotedItemsOnOneLongLine(t *testing.T) {
	for _, item := range []string{"a", "\u00e9", "'b"} {
		parts := make([]string, 100000)
		for i := range parts {
			if strings.HasPrefix(item, "'") {
				parts[i] = fmt.Sprintf("'%s%d'", item[1:], i)
			} else {
				parts[i] = fmt.Sprintf("\"%s%d\"", item, i)
			}
		}
		src := "x: [" + strings.Join(parts, ", ") + "]  # end\ny: 1\n"
		within(t, item, src, func() {
			d, err := Parse([]byte(src))
			if err != nil {
				t.Fatal(err)
			}
			if got := mustBytes(t, d); !strings.Contains(got, "# end") {
				t.Fatalf("comment lost")
			}
		})
	}
}

func TestLongFoldedScalarDumps(t *testing.T) {
	var b strings.Builder
	b.WriteString("x: >\n")
	for i := range 100000 {
		fmt.Fprintf(&b, "  w%d\n", i)
	}
	within(t, "folded", b.String(), func() {
		d, err := Parse([]byte(b.String()))
		if err != nil {
			t.Fatal(err)
		}
		if got := d.Dump(d.Root); len(got) < 100000 {
			t.Fatalf("dump %d bytes", len(got))
		}
	})
}

func TestLineColsMatchesRuneWalk(t *testing.T) {
	lines := []string{"", "abc", "\u00e9a\u2603b", "\xffx", "a\u00e9"}
	c := newLineCols(lines)
	for l, s := range lines {
		for col := -1; col <= utf8.RuneCountInString(s)+2; col++ {
			want := 0
			if col > 0 {
				want = refByteCol(s, col)
			}
			if got := c.byteAt(l, col); got != want {
				t.Errorf("%q col %d: %d want %d", s, col, got, want)
			}
		}
	}
}

func TestInsertFoldsMatchesOneByOne(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	alphabet := []rune("ab \u00e9\n\t")
	for range 5000 {
		text := make([]rune, r.Intn(20))
		for i := range text {
			text[i] = alphabet[r.Intn(len(alphabet))]
		}
		var folds []int
		for p := 0; p < len(text)+2; p++ {
			if r.Intn(3) == 0 {
				folds = append(folds, p)
			}
		}
		if got, want := string(insertFolds(text, folds)), string(refInsertFolds(text, folds)); got != want {
			t.Fatalf("%q %v: %q want %q", string(text), folds, got, want)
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
