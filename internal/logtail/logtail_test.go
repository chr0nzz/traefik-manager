package logtail

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestTailLikeV1(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "tail.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Files map[string]string
		Cases [][]any
	}
	if err := json.NewDecoder(zr).Decode(&v); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for name, b := range v.Files {
		files[name], _ = base64.StdEncoding.DecodeString(b)
	}
	bad := 0
	for _, c := range v.Cases {
		name, limit, most := c[0].(string), int64(c[1].(float64)), int64(c[2].(float64))
		b := files[name]
		lines, err := Lines(bytes.NewReader(b), int64(len(b)), limit, most)
		sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
		if err != nil || len(lines) != int(c[3].(float64)) || hex.EncodeToString(sum[:]) != c[4] {
			if bad++; bad < 20 {
				t.Errorf("%s limit %d most %d: %d lines, v1 %v (%v)", name, limit, most, len(lines), c[3], err)
			}
		}
	}
	if len(v.Cases) < 3000 {
		t.Errorf("only %d cases", len(v.Cases))
	}
}

func TestLargeFilesStaySmallInMemory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	const size = 1 << 30
	f.Truncate(size)
	f.WriteAt([]byte("\nlast\n"), size-6)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	lines, err := Lines(f, size, 50000, MaxBytes)
	runtime.ReadMemStats(&after)
	if err != nil || len(lines) != 1 || lines[0] != "last" {
		t.Errorf("%d lines %v", len(lines), err)
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 80<<20 || time.Since(start) > 5*time.Second {
		t.Errorf("%d MiB in %s", used>>20, time.Since(start))
	}
}

func TestFileThatShrinksWhileRead(t *testing.T) {
	b := []byte("a\nb\nc\n")
	if lines, err := Lines(bytes.NewReader(b), 5000, 10, MaxBytes); err != nil || len(lines) != 3 {
		t.Errorf("%q %v", lines, err)
	}
}
