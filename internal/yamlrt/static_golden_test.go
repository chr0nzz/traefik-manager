package yamlrt

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

type staticGolden struct {
	golden
	Docs map[string]string `json:"docs"`
}

func loadStatic(t *testing.T) *staticGolden {
	t.Helper()
	load(t)
	f, err := os.Open(filepath.Join("testdata", "golden-static.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	g := &staticGolden{}
	if err := json.NewDecoder(z).Decode(g); err != nil {
		t.Fatal(err)
	}
	if len(g.RT) < 900 || len(g.Edits) < 2000 || len(g.Values) < 900 || len(g.Errors) < 2 {
		t.Fatalf("golden set shrank: %d round trips, %d edits, %d values, %d errors", len(g.RT), len(g.Edits), len(g.Values), len(g.Errors))
	}
	return g
}

func (g *staticGolden) source(t *testing.T, stem string) []byte {
	if s, ok := g.Docs[stem]; ok {
		return []byte(s)
	}
	return source(t, stem)
}

func TestStaticRoundTripMatchesRuamel(t *testing.T) {
	g := loadStatic(t)
	bad, odd := 0, 0
	for stem, want := range g.RT {
		d, err := ParseStatic(g.source(t, stem))
		if err != nil {
			t.Errorf("%s: parse: %v", stem, err)
			continue
		}
		if d.OddNotes() {
			odd++
			continue
		}
		if got := mustBytes(t, d); got != want {
			if bad++; bad < 12 {
				t.Errorf("%s: %s", stem, firstDiff(want, got))
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d differ", bad, len(g.RT))
	}
	if odd > 25 {
		t.Errorf("%d documents set aside for their comments", odd)
	}
}

func TestStaticParseErrorsMatchRuamel(t *testing.T) {
	g := loadStatic(t)
	for _, stem := range g.Errors {
		if _, err := ParseStatic(g.source(t, stem)); err == nil {
			t.Errorf("%s parsed, ruamel refuses it", stem)
		}
	}
}

func TestStaticEditsMatchRuamel(t *testing.T) {
	g := loadStatic(t)
	bad := 0
	for _, c := range g.Edits {
		d, err := ParseStatic(g.source(t, c.Stem))
		if err == nil {
			err = applyOps(d, c.Ops)
		}
		if err != nil {
			t.Errorf("%s: %v", c.Name, err)
			continue
		}
		if d.OddNotes() {
			continue
		}
		if got := mustBytes(t, d); got != c.Want {
			if bad++; bad < 12 {
				t.Errorf("%s: %s", c.Name, firstDiff(c.Want, got))
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d differ", bad, len(g.Edits))
	}
}

func TestStaticFreshValuesMatchRuamel(t *testing.T) {
	bad := 0
	g := loadStatic(t)
	for _, c := range g.Values {
		v, err := DecodeJSON(c.Value)
		if err != nil {
			t.Fatal(err)
		}
		d := NewStatic()
		for _, it := range v.(Map) {
			if err := d.Set(d.Root, it.Key, it.Value); err != nil {
				t.Fatal(err)
			}
		}
		if got := mustBytes(t, d); got != c.Want {
			if bad++; bad < 12 {
				t.Errorf("%s: %s", c.Name, firstDiff(c.Want, got))
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d differ", bad, len(g.Values))
	}
}

func TestOddNotes(t *testing.T) {
	for src, want := range map[string]bool{
		"a: 1\nb: [x, y]  # end\n":             false,
		"a: [x,\n  y]  # end\nb: 1\n":          false,
		"a: [x,  # one\n  y]\n":                true,
		"a: [x, y  # last\n  ]\n":              true,
		"a: [x, y\n  # gap\n  ]\n":             true,
		"a: [x,\n\n  y]\n":                     true,
		"a:  # key\n  long\n":                  true,
		"a:  # key\n  b: 1\n":                  false,
		"a:  # key\n- x  # item\n# gap\n- y\n": false,
		"# head\n{a: 1}\n":                     true,
		"{a: 1}\n":                             false,
	} {
		d, err := ParseStatic([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if d.OddNotes() != want {
			t.Errorf("%q: odd %v", src, d.OddNotes())
		}
	}
}
