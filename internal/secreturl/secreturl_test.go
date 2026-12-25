package secreturl

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/viewtest/decided"
)

type vectors struct {
	MaskCredentials []struct {
		In  any
		Out string
	} `json:"mask_credentials"`
	MaskChannel []struct {
		Kind, URL, Out any
	} `json:"mask_channel"`
	Same []struct {
		A, B any
		Same bool
	}
	Git []struct {
		A, B string
		Same bool
	}
	Origin []struct {
		A, B string
		Same bool
	}
	Kept []struct {
		In             string
		Stored, Masked any
		Out            []any
	}
}

func norm(v any) any {
	if n, ok := v.(json.Number); ok {
		i, err := n.Int64()
		if err == nil {
			return i
		}
	}
	return v
}

func load(t *testing.T, v any) {
	raw, _, err := decided.Load("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		t.Fatal(err)
	}
}

func TestHelpersMatchV1(t *testing.T) {
	var v vectors
	load(t, &v)
	if len(v.MaskCredentials) < 20 || len(v.MaskChannel) < 200 || len(v.Same) < 15 || len(v.Kept) < 8 {
		t.Fatal("vectors missing")
	}
	for _, c := range v.MaskCredentials {
		if got := MaskCredentials(norm(c.In)); got != c.Out {
			t.Errorf("MaskCredentials(%#v) = %q, want %q", c.In, got, c.Out)
		}
	}
	for _, c := range v.MaskChannel {
		if got := MaskChannelURL(norm(c.Kind), norm(c.URL)); got != norm(c.Out) {
			t.Errorf("MaskChannelURL(%#v, %#v) = %#v, want %#v", c.Kind, c.URL, got, c.Out)
		}
	}
	trues := 0
	for _, c := range v.Same {
		if c.Same {
			trues++
		}
		if got := Same(norm(c.A), norm(c.B)); got != c.Same {
			t.Errorf("Same(%#v, %#v) = %v, want %v", c.A, c.B, got, c.Same)
		}
	}
	if trues < 4 || trues == len(v.Same) {
		t.Fatalf("weak vectors: %d of %d", trues, len(v.Same))
	}
	for _, c := range v.Git {
		if got := SameGitRemote(c.A, c.B); got != c.Same {
			t.Errorf("SameGitRemote(%q, %q) = %v, want %v", c.A, c.B, got, c.Same)
		}
	}
	if len(v.Origin) < 100 {
		t.Fatal("origins missing")
	}
	for _, c := range v.Origin {
		if got := SameAPIOrigin(c.A, c.B); got != c.Same {
			t.Errorf("SameAPIOrigin(%q, %q) = %v, want %v", c.A, c.B, got, c.Same)
		}
	}
	for _, c := range v.Kept {
		got, bad := Kept(c.In, norm(c.Stored), norm(c.Masked))
		if got != c.Out[0] || bad != c.Out[1] {
			t.Errorf("Kept(%q, %#v, %#v) = %q %v, want %v", c.In, c.Stored, c.Masked, got, bad, c.Out)
		}
	}
}
