package settingsapi

import (
	"encoding/json"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/secreturl"
	"github.com/chr0nzz/traefik-manager/internal/viewtest/decided"
)

func TestSameAPIOriginMatchesV1(t *testing.T) {
	raw, _, err := decided.Load("testdata/origin.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		A, B string
		Same bool
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	trues := 0
	for _, c := range cases {
		if c.Same {
			trues++
		}
		if got := secreturl.SameAPIOrigin(c.A, c.B); got != c.Same {
			t.Errorf("%q %q: got %v want %v", c.A, c.B, got, c.Same)
		}
	}
	if trues < 5 || trues == len(cases) {
		t.Fatalf("weak vectors: %d of %d true", trues, len(cases))
	}
}
