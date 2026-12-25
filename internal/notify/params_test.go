package notify

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/ownfile/v1form"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type paramVectors struct {
	Names  [][3]any          `json:"names"`
	Values []json.RawMessage `json:"values"`
}

func loadParams(t *testing.T) paramVectors {
	f, err := os.Open(filepath.Join("testdata", "params.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var v paramVectors
	if err := json.NewDecoder(zr).Decode(&v); err != nil {
		t.Fatal(err)
	}
	if len(v.Names) < 30000 || len(v.Values) < 400 {
		t.Fatalf("vectors too small: %d names, %d values", len(v.Names), len(v.Values))
	}
	return v
}

func TestStateFileBytesMatchPython(t *testing.T) {
	v := loadParams(t)
	for i, raw := range v.Values {
		v, err := yamlrt.DecodeJSON(raw)
		if err != nil {
			t.Fatal(err)
		}
		pair := settings.FromJSON(v).([]any)
		got, err := ownfile.Marshal(pair[0])
		if err != nil || !v1form.Same(string(got), pair[1].(string)) {
			t.Fatalf("value %d: err %v\n got %q\nwant %q", i, err, got, pair[1])
		}
	}
}

func TestNotificationNamesWriteLikePython(t *testing.T) {
	v := loadParams(t)
	for _, r := range v.Names {
		name, same, want := r[0].(string), r[1].(bool), r[2].(string)
		if !same {
			t.Errorf("v1 writes %q so it reads back differently", name)
		}
		entry := yamlrt.Map{{Key: "ts", Value: "2025-01-01 00:00:00"}, {Key: "type", Value: "success"}, {Key: "msg", Value: "Route " + name + " created"},
			{Key: "category", Value: "config"}, {Key: "at", Value: int64(1)},
			{Key: "i18n", Value: yamlrt.Map{{Key: "id", Value: "Route %(name)s created"}, {Key: "params", Value: yamlrt.Map{{Key: "name", Value: name}}}}},
			{Key: "id", Value: int64(1)}}
		got, err := ownfile.Marshal([]any{entry})
		if err != nil || !v1form.Same(string(got), want) {
			t.Fatalf("name %q: %v\n got %q\nwant %q", name, err, got, want)
		}
		back, err := ownfile.Parse(got)
		if err != nil || back.Form != ownfile.JSON {
			t.Fatalf("name %q does not read back: %v", name, err)
		}
		if again, _ := ownfile.Marshal(back.Value); string(again) != string(got) {
			t.Fatalf("name %q read back as %s", name, again)
		}
	}
	st := &Store{Path: filepath.Join(t.TempDir(), "notifications.yml")}
	if err := st.writeFile([]yamlrt.Map{{{Key: "msg", Value: "a\u0085b"}}}, 2); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(st.Path); string(got) != "[\n  {\n    \"msg\": \"a\\u0085b\"\n  }\n]\n" {
		t.Fatalf("store writes %q", got)
	}
}
