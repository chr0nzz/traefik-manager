package yamlrt

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"go.yaml.in/yaml/v3"
)

type op struct {
	Op    string          `json:"op"`
	Path  []any           `json:"path"`
	Key   string          `json:"key"`
	Index int             `json:"index"`
	Value json.RawMessage `json:"value"`
}

type golden struct {
	RT     map[string]string `json:"rt"`
	Errors []string          `json:"errors"`
	Edits  []struct {
		Name string `json:"name"`
		Stem string `json:"stem"`
		Ops  []op   `json:"ops"`
		Want string `json:"want"`
	} `json:"edits"`
	Values []struct {
		Name  string          `json:"name"`
		Value json.RawMessage `json:"value"`
		Want  string          `json:"want"`
	} `json:"values"`
}

var (
	goldenOnce sync.Once
	goldenData golden
	sources    map[string][]byte
	goldenErr  error
)

func load(t *testing.T) *golden {
	t.Helper()
	goldenOnce.Do(func() {
		raw, err := os.ReadFile(filepath.Join("testdata", "golden.json"))
		if err != nil {
			goldenErr = err
			return
		}
		if goldenErr = json.Unmarshal(raw, &goldenData); goldenErr != nil {
			return
		}
		sources = map[string][]byte{}
		files, _ := filepath.Glob(filepath.Join("testdata", "corpus", "*.yml"))
		for _, f := range files {
			b, _ := os.ReadFile(f)
			sources[strings.TrimSuffix(filepath.Base(f), ".yml")] = b
		}
		raw, err = os.ReadFile(filepath.Join("testdata", "random-docs.json"))
		if err != nil {
			goldenErr = err
			return
		}
		var rnd map[string]string
		if goldenErr = json.Unmarshal(raw, &rnd); goldenErr != nil {
			return
		}
		for k, v := range rnd {
			sources[k] = []byte(v)
		}
	})
	if goldenErr != nil {
		t.Fatal(goldenErr)
	}
	return &goldenData
}

func source(t *testing.T, stem string) []byte {
	b, ok := sources[stem]
	if !ok {
		t.Fatalf("no source %s", stem)
	}
	return b
}

func firstDiff(want, got string) string {
	wl, gl := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := 0; i < len(wl) || i < len(gl); i++ {
		var w, g string
		if i < len(wl) {
			w = wl[i]
		}
		if i < len(gl) {
			g = gl[i]
		}
		if w != g {
			return fmt.Sprintf("line %d:\n  want %q\n  got  %q", i+1, w, g)
		}
	}
	return "trailing difference"
}

func TestGoldenSetIsComplete(t *testing.T) {
	g := load(t)
	if len(g.RT) < 500 || len(g.Edits) < 1500 || len(g.Values) < 300 || len(g.Errors) < 2 {
		t.Fatalf("golden set shrank: %d round trips, %d edits, %d values, %d errors", len(g.RT), len(g.Edits), len(g.Values), len(g.Errors))
	}
}

func TestRoundTripMatchesRuamel(t *testing.T) {
	g := load(t)
	for stem, want := range g.RT {
		d, err := Parse(source(t, stem))
		if err != nil {
			t.Errorf("%s: parse: %v", stem, err)
			continue
		}
		if got := mustBytes(t, d); got != want {
			t.Errorf("%s: %s", stem, firstDiff(want, got))
		}
	}
}

func TestParseErrorsMatchRuamel(t *testing.T) {
	g := load(t)
	for _, stem := range g.Errors {
		if _, err := Parse(source(t, stem)); err == nil {
			t.Errorf("%s parsed, ruamel refuses it", stem)
		}
	}
}

func resolvePath(d *Doc, path []any) *yaml.Node {
	n := d.Root
	for _, p := range path {
		switch k := p.(type) {
		case string:
			n = Lookup(n, k)
		case float64:
			n = n.Content[int(k)]
		}
		if n == nil {
			return nil
		}
	}
	return n
}

func applyOps(d *Doc, ops []op) error {
	for _, o := range ops {
		target := resolvePath(d, o.Path)
		var v any
		var err error
		if len(o.Value) > 0 {
			if v, err = DecodeJSON(o.Value); err != nil {
				return err
			}
		}
		switch o.Op {
		case "set":
			err = d.Set(target, o.Key, v)
		case "del":
			d.Delete(target, o.Key)
		case "append":
			err = d.Append(target, v)
		case "remove":
			d.RemoveAt(target, o.Index)
		default:
			err = fmt.Errorf("unknown op %s", o.Op)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func TestEditsMatchRuamel(t *testing.T) {
	g := load(t)
	for _, c := range g.Edits {
		d, err := Parse(source(t, c.Stem))
		if err != nil {
			t.Errorf("%s: %v", c.Name, err)
			continue
		}
		if err := applyOps(d, c.Ops); err != nil {
			t.Errorf("%s: %v", c.Name, err)
			continue
		}
		if got := mustBytes(t, d); got != c.Want {
			t.Errorf("%s: %s", c.Name, firstDiff(c.Want, got))
		}
	}
}

func TestFreshValuesMatchRuamel(t *testing.T) {
	g := load(t)
	for _, c := range g.Values {
		v, err := DecodeJSON(c.Value)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Marshal(v)
		if err != nil {
			t.Errorf("%s: %v", c.Name, err)
			continue
		}
		if string(got) != c.Want {
			t.Errorf("%s: %s", c.Name, firstDiff(c.Want, string(got)))
		}
	}
}

func TestQuestionMarkInsideFlowValues(t *testing.T) {
	d, err := Parse(source(t, "edge-flow-question"))
	if err != nil {
		t.Fatal(err)
	}
	hc := d.Path("http", "services", "api", "loadBalancer", "healthCheck")
	if v := Lookup(hc, "path").Value; v != "/health?full=1" {
		t.Fatalf("path %q", v)
	}
	servers := d.Path("http", "services", "api", "loadBalancer", "servers")
	if v := Lookup(servers.Content[0], "url").Value; v != "http://10.0.0.1/health?x=1" {
		t.Fatalf("url %q", v)
	}
	if v := d.Path("http", "routers", "web", "entryPoints").Content[0].Value; v != "web?x" {
		t.Fatalf("entry point %q", v)
	}
}
