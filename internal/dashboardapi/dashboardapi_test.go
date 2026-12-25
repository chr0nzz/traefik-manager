package dashboardapi

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/dashboard"
)

func TestSlugKeepsTheSameRunesAsV1(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "views.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Runes map[string]string `json:"slug_runes"`
	}
	if err := json.NewDecoder(zr).Decode(&v); err != nil {
		t.Fatal(err)
	}
	if len(v.Runes) == 0 {
		t.Fatal("no runes")
	}
	kept := 0
	for r := rune(128); r <= unicode.MaxRune; r++ {
		if !utf8.ValidRune(r) {
			continue
		}
		if s := dashboard.Slug(string(r)); s != "" {
			kept++
			if want := v.Runes[hexOf(r)]; s != want {
				t.Errorf("%U: %q, want %q", r, s, want)
			}
		}
	}
	if kept != len(v.Runes) {
		t.Errorf("%d runes kept, v1 keeps %d", kept, len(v.Runes))
	}
}

func hexOf(r rune) string {
	const digits = "0123456789abcdef"
	out := ""
	for ; r > 0; r >>= 4 {
		out = string(digits[r&15]) + out
	}
	return out
}
