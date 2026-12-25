package agenterrors

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestLocalizeLikeV1(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "vectors.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(zr)
	var cases []struct {
		Lang    string `json:"lang"`
		In, Out json.RawMessage
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	own, err := os.ReadFile(filepath.Join("testdata", "vectors-new.json"))
	if err != nil {
		t.Fatal(err)
	}
	more := cases[:0:0]
	if err := json.Unmarshal(own, &more); err != nil {
		t.Fatal(err)
	}
	cases = append(cases, more...)
	cats := i18n.Load(viewtest.LocaleDir(t))
	parse := func(b []byte) yamlrt.Map {
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		v, err := flaskjson.DecodeValue(dec)
		if err != nil {
			t.Fatal(err)
		}
		return v.(yamlrt.Map)
	}
	translated := 0
	for _, c := range cases {
		in := parse(c.In)
		got, _ := auth.PyJSON(traefikapi.Plain(Localize(in, cats.For(c.Lang))))
		want, _ := auth.PyJSON(traefikapi.Plain(parse(c.Out)))
		if string(got) != string(want) {
			t.Errorf("%s %s:\n got %s\nwant %s", c.Lang, c.In, got, want)
		}
		if before, _ := auth.PyJSON(traefikapi.Plain(in)); string(before) != string(want) {
			translated++
		}
	}
	if len(cases) < 800 || translated < 200 {
		t.Fatalf("%d cases, %d translated", len(cases), translated)
	}
}
