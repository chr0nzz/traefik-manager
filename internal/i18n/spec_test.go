package i18n

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/localetest"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func jsonValue(v any) any {
	switch x := v.(type) {
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n
		}
		f, _ := x.Float64()
		return f
	case yamlrt.Map:
		out := yamlrt.Map{}
		for _, it := range x {
			out = append(out, yamlrt.Item{Key: it.Key, Value: jsonValue(it.Value)})
		}
		return out
	}
	return v
}

func mapGet(m any, k string) (any, bool) {
	mm, ok := m.(yamlrt.Map)
	if !ok {
		return nil, false
	}
	return mm.Get(k)
}

func mapKeys(m any) []string {
	mm, _ := m.(yamlrt.Map)
	out := make([]string, len(mm))
	for i, it := range mm {
		out[i] = it.Key
	}
	return out
}

func TestRenderMatchesPython(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "specs.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, _ := gzip.NewReader(f)
	raw, _ := io.ReadAll(zr)
	doc, err := yamlrt.DecodeJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	top := doc.(yamlrt.Map)
	specsV, _ := top.Get("specs")
	var specs []*Spec
	for _, s := range specsV.([]any) {
		sp, ok := SpecFrom(jsonValue(s), mapGet, mapKeys)
		if !ok {
			t.Fatal("bad spec")
		}
		specs = append(specs, sp)
	}
	resultsV, _ := top.Get("results")
	c := Load(localetest.Dir(t))
	for _, it := range resultsV.(yamlrt.Map) {
		tr := c.For(it.Key)
		out := make([]string, len(specs))
		for i, s := range specs {
			out[i] = Render(s, tr)
		}
		sum := sha256.Sum256([]byte(strings.Join(out, "\x00")))
		if hex.EncodeToString(sum[:]) != it.Value.(string) {
			if dir := os.Getenv("TM_SPEC_FULL"); dir != "" {
				want, _ := os.ReadFile(filepath.Join(dir, it.Key+".txt"))
				lines := strings.Split(string(want), "\n")
				for i := range out {
					var w string
					json.Unmarshal([]byte(lines[i]), &w)
					if w != out[i] {
						t.Errorf("%s spec %d (%s): got %q want %q", it.Key, i, specs[i].ID, out[i], w)
						break
					}
				}
			} else {
				t.Errorf("%s: rendered text differs from v1", it.Key)
			}
		}
	}
}

func TestPluralExpressions(t *testing.T) {
	ru, err := compilePlural("(n%10==1 && n%100!=11 ? 0 : n%10>=2 && n%10<=4 && (n%100<10 || n%100>=20) ? 1 : 2)")
	if err != nil {
		t.Fatal(err)
	}
	for n, want := range map[int64]int64{1: 0, 2: 1, 5: 2, 11: 2, 21: 0, 22: 1, 25: 2, 111: 2} {
		if got, _ := ru(n); got != want {
			t.Errorf("ru %d: %d want %d", n, got, want)
		}
	}
	for _, bad := range []string{"", "n +", "(n", "n ? 1", "n == x", "n / 0"} {
		f, err := compilePlural(bad)
		if err == nil {
			if _, err := f(5); err == nil {
				t.Errorf("%q accepted", bad)
			}
		}
	}
}

func TestPercentFormatCapsWidthAndPrecision(t *testing.T) {
	ps := []Param{{"a", int64(7)}, {"s", "x"}, {"f", 1.5}}
	for _, f := range []string{
		"%(a)1001d", "%(s)500000000s", "%(a).500000000d", "%(f).500000000f",
		"%(s)99999999999999999999999s", "%(a).99999999999999999999999d", "%(f)1001.2f",
	} {
		if out, err := PercentFormat(f, ps); err == nil {
			t.Errorf("%s: got %d bytes, want format error", f, len(out))
		}
	}
	out, err := PercentFormat("%(s)1000s|%(a).1000d", ps)
	if err != nil || len(out) != 2001 {
		t.Fatalf("width 1000: %d %v", len(out), err)
	}
	if out, err := PercentFormat("%(s).s|%(a).d", ps); err != nil || out != "|7" {
		t.Fatalf("empty precision: %q %v", out, err)
	}
	if got := Render(&Spec{ID: "%(s)500000000s", Params: ps}, nil); got != "%(s)500000000s" {
		t.Fatalf("render fallback: %q", got)
	}
}
