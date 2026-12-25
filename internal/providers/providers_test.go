package providers

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type tabCase struct {
	In   json.RawMessage
	Tab  string
	Tabs []string
}

func load(t *testing.T, name string, into any) {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewDecoder(zr).Decode(into); err != nil {
		t.Fatal(err)
	}
}

func value(t *testing.T, raw []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	v, err := flaskjson.DecodeValue(dec)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestTabsMatchV1(t *testing.T) {
	var v struct {
		Names, Overviews, Routers []tabCase
		Fresh                     []struct {
			Detected []string
			Seen     json.RawMessage
			New      []string
		}
		Labels map[string]json.RawMessage
	}
	load(t, "vectors.json.gz", &v)
	if len(v.Names) < 300 || len(v.Overviews) < 300 || len(v.Routers) < 300 || len(v.Fresh) < 300 || len(v.Labels) != len(labels) {
		t.Fatal("vectors missing")
	}
	for _, c := range v.Names {
		if got := TabFor(value(t, c.In)); got != c.Tab {
			t.Errorf("%.60s: %q, v1 %q", c.In, got, c.Tab)
		}
	}
	same := func(what string, got, want []string) {
		if len(got) != len(want) || len(got) > 0 && !reflect.DeepEqual(got, want) {
			t.Errorf("%.200s: %v, v1 %v", what, got, want)
		}
	}
	for _, c := range v.Overviews {
		same(string(c.In), TabsFromOverview(value(t, c.In)), c.Tabs)
	}
	for _, c := range v.Routers {
		same(string(c.In), TabsFromRouters(value(t, c.In)), c.Tabs)
	}
	for _, c := range v.Fresh {
		seen, _ := value(t, c.Seen).([]any)
		same(string(c.Seen), NewlySeen(c.Detected, seen), c.New)
	}
	for tab, raw := range v.Labels {
		var got any = Label(tab)
		if spec, ok := got.(*i18n.Spec); ok {
			got = notify.SpecValue(spec)
		}
		if want := settings.FromJSON(value(t, raw)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, v1 %v", tab, got, want)
		}
	}
}

func TestEveryTabExists(t *testing.T) {
	known := map[string]bool{}
	for _, tab := range settings.OptionalTabs {
		known[tab] = true
	}
	for name, tab := range tabFor {
		if !known[tab] || labels[tab] == nil {
			t.Errorf("%s opens %s, which is not a tab or has no name", name, tab)
		}
	}
}

func TestOddAndLargeOverviewsOpenNothing(t *testing.T) {
	for _, names := range []any{json.Number("5"), 1.5, true, "docker", nil, yamlrt.Map{}, []any{[]any{"docker"}, yamlrt.Map{{Key: "docker"}}}} {
		if got := TabsFromOverview(yamlrt.Map{{Key: "providers", Value: names}}); len(got) != 0 {
			t.Errorf("%v: %v", names, got)
		}
	}
	many := make([]any, 200000)
	for i := range many {
		many[i] = strings.Repeat("x", 40)
	}
	many[7] = "Docker"
	start := time.Now()
	if got := TabsFromOverview(yamlrt.Map{{Key: "providers", Value: many}}); !reflect.DeepEqual(got, []string{"docker"}) {
		t.Errorf("%v", got)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("%s for 200,000 names", d)
	}
}
