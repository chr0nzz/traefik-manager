package staticedit

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type vector struct {
	Kind   string          `json:"kind"`
	Doc    string          `json:"doc"`
	Req    json.RawMessage `json:"req"`
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
	Rule   string          `json:"rule"`
}

type vectors struct {
	Docs   map[string]string `json:"docs"`
	V1Only []string          `json:"v1_only"`
	Cases  []vector          `json:"cases"`
}

func loadVectors(t *testing.T) *vectors {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "vectors.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	v := &vectors{}
	if err := json.NewDecoder(z).Decode(v); err != nil {
		t.Fatal(err)
	}
	return v
}

func decode(t *testing.T, raw []byte) yamlrt.Map {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	v, err := flaskjson.DecodeValue(dec)
	if err != nil {
		t.Fatal(err)
	}
	return v.(yamlrt.Map)
}

func canon(t *testing.T, raw []byte) string {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	b, err := auth.PyJSON(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func answer(kind, src string, req yamlrt.Map) (int, map[string]any, error) {
	var body map[string]any
	var err error
	if kind == "preview" {
		body, err = TrustedIPs(NewBudget(), src, PreviewRequest(req))
	} else {
		var ed Edit
		var res *Result
		if ed, err = FromRequest(req); err == nil {
			if res, err = Apply(NewBudget(), src, ed); err == nil {
				body = map[string]any{"ok": true, "raw": res.Raw, "parsed": res.Parsed}
			}
		}
	}
	var refused *Refusal
	if errors.As(err, &refused) {
		return refused.Status, map[string]any{"error": refused.Error()}, nil
	}
	return 200, body, err
}

func sameParsed(t *testing.T, got, want []byte) bool {
	t.Helper()
	pick := func(raw []byte) string {
		var body struct{ Parsed json.RawMessage }
		if json.Unmarshal(raw, &body) != nil || body.Parsed == nil {
			return ""
		}
		return canon(t, body.Parsed)
	}
	g := pick(got)
	return g != "" && g == pick(want)
}

func TestVectorsMatchV1(t *testing.T) {
	v := loadVectors(t)
	left, equal, own, better, bad := 0, 0, 0, 0, 0
	why := map[string]int{}
	layout, refused := 0, map[string]int{}
	for _, c := range v.Cases {
		req := decode(t, c.Req)
		status, body, err := answer(c.Kind, v.Docs[c.Doc], req)
		if err != nil && !errors.Is(err, ErrUndecided) {
			t.Fatalf("%s %s: %v", c.Doc, c.Req, err)
		}
		if err != nil {
			if c.Rule != "" && c.Status != 500 {
				t.Errorf("%s %s: a case with a rule of its own (%s) has no answer", c.Doc, c.Req, c.Rule)
			}
			left++
			if c.Status != 500 && !slices.Contains(v.V1Only, c.Doc) {
				why[c.Doc+" "+canon(t, c.Req)]++
			}
			continue
		}
		b, perr := auth.PyJSON(body)
		if perr != nil {
			t.Fatalf("%s %s: %v", c.Doc, c.Req, perr)
		}
		same := status == c.Status && string(b) == canon(t, c.Body)
		if c.Rule != "" {
			own++
			if same && c.Rule != "provider-yaml" {
				why["same as v1: "+c.Rule+" "+c.Doc+" "+canon(t, c.Req)]++
			}
			continue
		}
		if same {
			equal++
			continue
		}
		if c.Status == 500 && status < 500 {
			better++
			continue
		}
		if status == 200 && c.Status == 200 && sameParsed(t, b, c.Body) {
			layout++
			continue
		}
		if status == 200 && c.Status == 400 && c.Doc == "int-key" {
			better++
			continue
		}
		if status == 409 && slices.Contains(v.V1Only, c.Doc) {
			refused[c.Doc]++
			continue
		}
		if bad++; bad <= 15 {
			w := canon(t, c.Body)
			i := 0
			for i < len(b) && i < len(w) && b[i] == w[i] {
				i++
			}
			t.Errorf("%s %s:\n got %d %.160s\nwant %d %.160s", c.Doc, canon(t, c.Req), status, b[max(0, i-60):], c.Status, w[max(0, i-60):])
		}
	}
	t.Logf("%d with another layout and the same values, refused %v", layout, refused)
	t.Logf("%d cases: %d equal, %d left to v1, %d with rules of their own, %d answered where v1 answers 500, %d differ", len(v.Cases), equal, left, own, better, bad)
	if equal < 5300 || own < 400 {
		t.Errorf("the corpus shrank or Go leaves more to v1")
	}
	allowed := []string{`"level":"tr\u00e4ce"`, `"trace_sample":"1_0"`, `{"action":5,`, `"section":["log"]}`}
	for k := range why {
		if !slices.ContainsFunc(allowed, func(s string) bool { return strings.Contains(k, s) }) {
			t.Errorf("left to v1 or equal to v1: %s", k)
		}
	}
}
