package agentproxy

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestPathsMatchV1(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "paths.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Base, Path, Query, URL       string
		Leaves, Keys, Restart, Certs bool
	}
	if err := json.NewDecoder(zr).Decode(&cases); err != nil {
		t.Fatal(err)
	}
	bad := 0
	for _, c := range cases {
		target, ok := Prepare(c.Base, c.Path, c.Query)
		if !ok {
			t.Fatalf("%q not prepared", c.Path)
		}
		got := [4]bool{target.LeavesAPI(c.Path), target.AgentKeys(), target.Restart(), target.CertChange()}
		want := [4]bool{c.Leaves, c.Keys, c.Restart, c.Certs}
		if target.URL != c.URL || got != want {
			t.Errorf("%s %q ? %q\n got %s %v\nwant %s %v", c.Base, c.Path, c.Query, target.URL, got, c.URL, want)
			if bad++; bad > 25 {
				t.FailNow()
			}
		}
	}
	t.Logf("%d paths", len(cases))
}
