package settings

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestConvertedFixturesAreTheOnesV1Loads(t *testing.T) {
	out := map[string]string{}
	for _, path := range fixtures(t) {
		s := jsonStore(t, content(t, path))
		if done, err := s.Convert(); !done || err != nil {
			t.Fatalf("%s: %v %v", path, done, err)
		}
		out[filepath.Base(filepath.Dir(filepath.Dir(path)))] = content(t, s.Path)
	}
	body, err := json.MarshalIndent(out, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join("testdata", "converted.json.gz")
	if os.Getenv("UPDATE_CONVERTED") == "1" {
		var b bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
		zw.Write(body)
		zw.Close()
		if err := os.WriteFile(target, b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var kept bytes.Buffer
	if _, err := kept.ReadFrom(zr); err != nil || !bytes.Equal(kept.Bytes(), body) {
		t.Fatalf("testdata/converted.json.gz differs from today's conversion (%v): run the test with UPDATE_CONVERTED=1, then tests/test_go_start.py", err)
	}
}
