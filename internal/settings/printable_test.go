package settings

import (
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestPyReprFollowsPythonPrintable(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "printable.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Bits    string      `json:"bits"`
		Vectors [][2]string `json:"vectors"`
	}
	if err := json.NewDecoder(zr).Decode(&data); err != nil {
		t.Fatal(err)
	}
	packed, err := hex.DecodeString(data.Bits)
	if err != nil {
		t.Fatal(err)
	}
	br, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	bits, err := io.ReadAll(br)
	if err != nil || len(bits) != 0x110000/8 {
		t.Fatalf("bitmap: %v, %d bytes", err, len(bits))
	}
	bad := 0
	for cp := rune(0x80); cp < 0x110000; cp++ {
		if cp >= 0xD800 && cp <= 0xDFFF {
			continue
		}
		want := bits[cp/8]&(1<<(cp%8)) != 0
		if pyUnprintable(cp) != want {
			bad++
			if bad < 10 {
				t.Errorf("U+%04X: Go unprintable %v, Python %v", cp, !want, want)
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d code points differ from Python", bad)
	}
	if len(data.Vectors) < 4000 {
		t.Fatalf("only %d vectors", len(data.Vectors))
	}
	for _, v := range data.Vectors {
		if got := PyRepr(v[0]); got != v[1] {
			t.Errorf("PyRepr(%q) = %s, Python %s", v[0], got, v[1])
		}
	}
}
