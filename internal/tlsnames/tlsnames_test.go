package tlsnames

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type outcome struct {
	OK    map[string]any `json:"ok"`
	Code  string         `json:"code"`
	Field string         `json:"field"`
	Value string         `json:"value"`
}

type vector struct {
	Source  json.RawMessage   `json:"source"`
	Keys    map[string]string `json:"keys"`
	Parse   outcome           `json:"parse"`
	Current map[string]any    `json:"current"`
	Against *outcome          `json:"against"`
	Applied map[string]any    `json:"applied"`
}

type vectors struct {
	Versions, Suites, Curves []string
	Cases                    []vector
}

func load(t *testing.T) *vectors {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	v := &vectors{}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatal(err)
	}
	if len(v.Cases) < 300 {
		t.Fatalf("%d vectors", len(v.Cases))
	}
	return v
}

func plain(v any) any {
	b, _ := json.Marshal(v)
	var out any
	json.Unmarshal(b, &out)
	return out
}

func same(bad *Invalid, want outcome) bool {
	if want.Code == "" {
		return bad == nil
	}
	return bad != nil && *bad == Invalid{Code: want.Code, Field: want.Field, Value: want.Value}
}

func TestNamesMatchV1(t *testing.T) {
	v := load(t)
	if !slices.Equal(v.Versions, versions) || !slices.Equal(v.Suites, suites) || !slices.Equal(v.Curves, curves) {
		t.Fatal("the name lists differ from core/transport_tls.py")
	}
}

func TestVectorsMatchV1(t *testing.T) {
	for _, c := range load(t).Cases {
		dec := json.NewDecoder(bytes.NewReader(c.Source))
		dec.UseNumber()
		src, err := flaskjson.DecodeValue(dec)
		if err != nil {
			t.Fatal(err)
		}
		f, bad := Parse(src.(yamlrt.Map).Get, c.Keys)
		if !same(bad, c.Parse) {
			t.Errorf("%s: %+v, want %+v", c.Source, bad, c.Parse)
			continue
		}
		if bad != nil {
			continue
		}
		if f.Len() != len(c.Parse.OK) || (f.Len() > 0 && !reflect.DeepEqual(plain(f.values), plain(c.Parse.OK))) {
			t.Errorf("%s: %v, want %v", c.Source, f.values, c.Parse.OK)
		}
		if c.Against == nil {
			continue
		}
		if bad := f.CheckAgainst(func(k string) any { return c.Current[k] }); !same(bad, *c.Against) {
			t.Errorf("%s against %v: %+v, want %+v", c.Source, c.Current, bad, *c.Against)
		}
		f.Each(func(k string, v any) { c.Current[k] = v }, func(k string) { delete(c.Current, k) })
		if !reflect.DeepEqual(plain(c.Current), plain(c.Applied)) {
			t.Errorf("%s applied: %v, want %v", c.Source, c.Current, c.Applied)
		}
	}
}
