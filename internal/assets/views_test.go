package assets

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func TestViewsMatchV1(t *testing.T) {
	path := filepath.Join("testdata", "views.json.gz")
	m, cases := viewtest.Load(t, path)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var more struct {
		Tree []viewtest.TreeEntry `json:"tree"`
	}
	if err := json.NewDecoder(zr).Decode(&more); err != nil {
		t.Fatal(err)
	}
	for i := range cases {
		cases[i].Tree = more.Tree
	}
	if len(cases) < 700 {
		t.Fatalf("only %d cases", len(cases))
	}
	viewtest.RunCases(t, m, cases, func(d viewtest.Deps) map[string]gate.Handler {
		return (&API{AppDir: d.Dir}).Handlers()
	}, nil)
}
