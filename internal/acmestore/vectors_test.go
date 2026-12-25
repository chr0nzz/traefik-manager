package acmestore

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type vectors struct {
	JSON []struct {
		In    string  `json:"in"`
		Out   *string `json:"out"`
		Error string  `json:"error"`
	} `json:"json"`
	Plans []struct {
		Name    string      `json:"name"`
		Raw     string      `json:"raw"`
		Wanted  [][2]string `json:"wanted"`
		Removed int         `json:"removed"`
		Body    *string     `json:"body"`
		Error   string      `json:"error"`
	} `json:"plans"`
	Expiry []struct {
		Name string  `json:"name"`
		In   any     `json:"in"`
		Out  *string `json:"out"`
	} `json:"expiry"`
	Keys []struct {
		Paths []string          `json:"paths"`
		Keys  map[string]string `json:"keys"`
	} `json:"keys"`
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
	var v vectors
	if err := json.NewDecoder(zr).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestJSONLikePython(t *testing.T) {
	v := load(t)
	if len(v.JSON) < 500 {
		t.Fatalf("%d texts", len(v.JSON))
	}
	for _, c := range v.JSON {
		got, err := parseJSON(c.In)
		switch {
		case err != nil && err.Error() != c.Error:
			t.Errorf("%q: %v, want %q", c.In, err, c.Error)
		case err == nil && c.Out == nil:
			t.Errorf("%q accepted, want %q", c.In, c.Error)
		case err == nil && string(dumpJSON(got)) != *c.Out:
			t.Errorf("%q:\n got %s\nwant %s", c.In, dumpJSON(got), *c.Out)
		}
	}
}

func TestJSONTrailingCommaLikePython311(t *testing.T) {
	for in, want := range map[string]string{
		`{"a":1,}`: "Expecting property name enclosed in double quotes: line 1 column 8 (char 7)",
		`[1,]`:     "Expecting value: line 1 column 4 (char 3)",
	} {
		if _, err := parseJSON(in); err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %s", in, err, want)
		}
	}
}

func TestDeepJSONIsRefused(t *testing.T) {
	if _, err := parseJSON(strings.Repeat("[", 1_000_000)); err != errDeep {
		t.Fatalf("%v", err)
	}
}

func TestPlansLikeV1(t *testing.T) {
	for _, c := range load(t).Plans {
		var wanted []Wanted
		for _, w := range c.Wanted {
			wanted = append(wanted, Wanted{w[0], w[1]})
		}
		removed, body, err := Plan("/x/acme.json", wanted, []byte(c.Raw))
		if err != nil {
			if err.Error() != c.Error {
				t.Errorf("%s: %v, want %q", c.Name, err, c.Error)
			}
			continue
		}
		want := ""
		if c.Body != nil {
			want = *c.Body
		}
		if c.Error != "" || removed != c.Removed || string(body) != want {
			t.Errorf("%s: %d\n%s\nwant %d %s\n%s", c.Name, removed, body, c.Removed, c.Error, want)
		}
	}
}

func TestExpiryLikeV1(t *testing.T) {
	for _, c := range load(t).Expiry {
		got, ok := storedExpiry(c.In)
		var want any
		if c.Out != nil {
			want = *c.Out
		}
		if !ok || got != want {
			t.Errorf("%s: %v (decided %v), want %v", c.Name, got, ok, want)
		}
	}
}

func TestBackupKeysLikeV1(t *testing.T) {
	for _, c := range load(t).Keys {
		if got := BackupKeys(c.Paths); !reflect.DeepEqual(got, c.Keys) {
			t.Errorf("%v: %v, want %v", c.Paths, got, c.Keys)
		}
	}
}
