package settings

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func laughs(levels int) string {
	var b strings.Builder
	b.WriteString("auth_enabled: false\na0: &a0 [x, x, x, x, x, x, x, x, x, x]\n")
	for i := 1; i <= levels; i++ {
		fmt.Fprintf(&b, "a%d: &a%d [*a%d, *a%d, *a%d, *a%d, *a%d, *a%d, *a%d, *a%d, *a%d, *a%d]\n", i, i, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1)
	}
	return b.String()
}

func TestAliasExpansionIsCapped(t *testing.T) {
	start := time.Now()
	blob := []byte(laughs(9))
	if _, err := Document(blob); err == nil {
		t.Fatal("an alias bomb was read")
	}
	many := []byte(strings.Repeat("---\n"+laughs(5), 200))
	if _, err := Document(many); err == nil {
		t.Fatal("200 alias bombs were read")
	}
	if _, err := ParseYAML(blob); err == nil {
		t.Fatal("ParseYAML expanded an alias bomb")
	}
	if d := time.Since(start); d > 60*time.Second {
		t.Fatalf("took %v", d)
	}
	small := []byte(laughs(3))
	if m, err := Document(small); err != nil || len(m) != 5 {
		t.Fatalf("1000 expanded values were refused: %v", err)
	}
	big := []byte("auth_enabled: false\nl: [" + strings.Repeat("1,", 900000) + "1]\n")
	if _, err := Document(big); err != nil {
		t.Fatal("a large file without aliases was refused")
	}
}
