package certusage

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

type vectors struct {
	Now   time.Time `json:"now"`
	Rules []struct {
		In     any      `json:"in"`
		Hosts  []string `json:"hosts"`
		Opaque bool     `json:"opaque"`
	} `json:"rules"`
	Normal []struct {
		In  any    `json:"in"`
		Out string `json:"out"`
	} `json:"normal"`
	Covers []struct {
		Served any  `json:"served"`
		Cert   any  `json:"cert"`
		Out    bool `json:"out"`
	} `json:"covers"`
	Cases []struct {
		In struct {
			Certs     []any     `json:"certs"`
			Apps      []any     `json:"apps"`
			Configs   []any     `json:"configs"`
			Resolvers *[]string `json:"resolvers"`
			RoutersOK bool      `json:"routers_ok"`
			ConfigsOK bool      `json:"configs_ok"`
			Exclude   []string  `json:"exclude_ids"`
		} `json:"in"`
		Out json.RawMessage `json:"out"`
	} `json:"cases"`
}

func numbers(v any) any {
	switch x := v.(type) {
	case []any:
		for i := range x {
			x[i] = numbers(x[i])
		}
	case map[string]any:
		for k := range x {
			x[k] = numbers(x[k])
		}
	case json.Number:
		return settings.FromJSON(x)
	}
	return v
}

func load(t *testing.T) vectors {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "vectors.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(zr)
	dec.UseNumber()
	var v vectors
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func str(t *testing.T, v any) string {
	t.Helper()
	s := text(numbers(v))
	return s
}

func TestRulesLikeV1(t *testing.T) {
	for _, c := range load(t).Rules {
		hosts, opaque := HostPatterns(str(t, c.In))
		if !reflect.DeepEqual(hosts, c.Hosts) || opaque != c.Opaque {
			t.Errorf("%v: %q %v, want %q %v", c.In, hosts, opaque, c.Hosts, c.Opaque)
		}
	}
}

func TestNamesAreNormalizedLikeV1(t *testing.T) {
	names := load(t).Normal
	if len(names) < 40 {
		t.Fatalf("%d names", len(names))
	}
	for _, c := range names {
		if got := normalize(numbers(c.In)); got != c.Out {
			t.Errorf("%q: %q, v1 %q", c.In, got, c.Out)
		}
	}
}

func TestCoversLikeV1(t *testing.T) {
	for _, c := range load(t).Covers {
		a := normalize(numbers(c.Served))
		b := normalize(numbers(c.Cert))
		if got := patternCovers(a, b); got != c.Out {
			t.Errorf("%v covers %v: %v", c.Served, c.Cert, got)
		}
	}
}

func TestAnalyzeLikeV1(t *testing.T) {
	v := load(t)
	for i, c := range v.Cases {
		in := &Input{Certs: numbers(c.In.Certs).([]any), Apps: numbers(c.In.Apps).([]any), Configs: c.In.Configs, RoutersOK: c.In.RoutersOK,
			ConfigsOK: c.In.ConfigsOK, Exclude: c.In.Exclude, Now: v.Now, T: i18n.Null}
		if c.In.Resolvers != nil {
			in.Resolvers, in.Known = *c.In.Resolvers, true
		}
		got := in.Analyze()
		b, _ := auth.PyJSON(got)
		var want, have any
		json.Unmarshal(c.Out, &want)
		json.Unmarshal(b, &have)
		if !reflect.DeepEqual(have, want) {
			t.Errorf("%d:\n got %s\nwant %s", i, b, c.Out)
		}
	}
}

func TestUnicodeNamesMatchTheirEncodedForm(t *testing.T) {
	in := &Input{T: i18n.Null, RoutersOK: true, ConfigsOK: true, Now: time.Now(),
		Apps:  []any{map[string]any{"rule": "Host(`B\u00fccher.test`)", "tls": true}, map[string]any{"rule": []any{"a"}}},
		Certs: []any{map[string]any{"main": "xn--bcher-kva.test"}, map[string]any{"main": "m\u00fcller.test", "sans": "abc"}, map[string]any{"main": []any{"a"}}}}
	rows := in.Analyze()["certs"].([]any)
	if a, b := rows[0].(map[string]any), rows[1].(map[string]any); a["unused"] != false || b["unused"] != true {
		t.Errorf("%v\n%v", a, b)
	}
}

func TestManyRoutesAndCertificates(t *testing.T) {
	in := &Input{T: i18n.Null, RoutersOK: true, ConfigsOK: true, Now: time.Now()}
	for i := range 3000 {
		in.Apps = append(in.Apps, map[string]any{"rule": fmt.Sprintf("Host(`r%d.a.test`)", i), "tls": true})
		in.Certs = append(in.Certs, map[string]any{"main": fmt.Sprintf("c%d.b.test", i), "sans": []any{}})
	}
	in.Apps = append(in.Apps, map[string]any{"rule": "Host(" + strings.Repeat("`x` ", 50_000)})
	start := time.Now()
	in.Analyze()
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
}
