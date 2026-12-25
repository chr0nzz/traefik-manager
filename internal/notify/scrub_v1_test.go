package notify

import (
	"encoding/json"
	"os"
	"sort"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestScrubMatchesV1(t *testing.T) {
	raw, err := os.ReadFile("../secreturl/testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Scrub []struct {
			Channel   map[string]any
			Text, Out string
		}
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Scrub) < 5 {
		t.Fatal("vectors missing")
	}
	for _, c := range v.Scrub {
		keys := make([]string, 0, len(c.Channel))
		for k := range c.Channel {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		ch := yamlrt.Map{}
		for _, k := range keys {
			ch = append(ch, yamlrt.Item{Key: k, Value: c.Channel[k]})
		}
		if got := Scrub(ch, c.Text); got != c.Out {
			t.Errorf("Scrub(%v, %q) = %q, want %q", c.Channel, c.Text, got, c.Out)
		}
	}
}
