package ownfile

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestOnlyACopyWithTheSameBytesCounts(t *testing.T) {
	const old = "a: 1\nb: two\n"
	for name, there := range map[string]string{"empty": "", "cut": old[:6], "same length": "a: 2\nb: two\n", "longer": old + "c: 3\n"} {
		f, _ := target(t, old, 0o600)
		os.WriteFile(f.Path+BackupSuffix, []byte(there), 0o600)
		if done, err := f.Convert(); !done || err != nil {
			t.Fatalf("%s: %v %v", name, done, err)
		}
		fileIs(t, f.Path+BackupSuffix, there, 0o600)
		fileIs(t, f.Path+BackupSuffix+"-1", old, 0o600)
	}
	f, _ := target(t, old, 0o600)
	os.WriteFile(f.Path+BackupSuffix, []byte("x"), 0o600)
	os.WriteFile(f.Path+BackupSuffix+"-7", []byte(old), 0o400)
	if done, err := f.Convert(); !done || err != nil {
		t.Fatal(done, err)
	}
	if n := names(t, f); len(n) != 3 {
		t.Errorf("a second copy of the same bytes: %v", n)
	}
}

func TestNoFreeNameNoConversion(t *testing.T) {
	const old = "a: 1\n"
	f, _ := target(t, old, 0o600)
	for n := range maxBackups {
		name := f.Path + BackupSuffix
		if n > 0 {
			name += "-" + strconv.Itoa(n)
		}
		os.WriteFile(name, []byte(strconv.Itoa(n)), 0o600)
	}
	if _, err := f.Convert(); err == nil {
		t.Error("converted without a copy")
	}
	fileIs(t, f.Path, old, 0o600)
	if err := f.Write(yamlrt.Map{{Key: "a", Value: int64(2)}}); err != nil {
		t.Errorf("not saved: %v", err)
	}
	fileIs(t, f.Path, "a: 2\n", 0o600)
	if n := names(t, f); len(n) != maxBackups+1 {
		t.Errorf("%d files", len(n))
	}
}

func TestWhatV1CannotReadAsJSONStaysYAML(t *testing.T) {
	long := strings.Repeat("k", 1100)
	for name, c := range map[string]struct {
		text string
		max  int
		stay bool
	}{
		"a long key":                 {"? " + long + "\n: 1\n", 0, true},
		"a long key further in":      {"a:\n  - ? " + long + "\n    : 1\n", 0, true},
		"a key that grows":           {"? " + strings.Repeat("\u00e9", 200) + "\n: 1\n", 0, true},
		"a key that fits":            {"? " + long[:1000] + "\n: 1\n", 0, false},
		"a long value":               {"a: " + long + "\n", 0, false},
		"over the read limit":        {"a: " + strings.Repeat("\u00e9", 100) + "\n", 300, true},
		"just under the read limit":  {"a: " + strings.Repeat("\u00e9", 100) + "\n", 620, false},
		"over the limit, only a bit": {"a: " + strings.Repeat("\u00e9", 100) + "\n", 612, true},
	} {
		f, _ := target(t, c.text, 0o600)
		f.Max = c.max
		_, err := f.Convert()
		now, _ := os.ReadFile(f.Path)
		if c.stay != (err != nil) || c.stay != (string(now) == c.text) || c.stay != (len(names(t, f)) == 1) {
			t.Errorf("%s: %v, %v, %.60q", name, err, names(t, f), now)
		}
		if !c.stay {
			continue
		}
		doc, _ := f.Read()
		if err := f.Write(append(doc.Value.(yamlrt.Map), yamlrt.Item{Key: "new", Value: int64(7)})); err != nil {
			t.Errorf("%s: not saved: %v", name, err)
		}
		now, _ = os.ReadFile(f.Path)
		v, err := NewV1Reader(len(now)).Parse(string(now))
		if err != nil || isJSON(now) || len(names(t, f)) != 1 {
			t.Errorf("%s: after a save v1 cannot go on: %v %.60q", name, err, now)
			continue
		}
		if n, _ := v.(yamlrt.Map).Get("new"); n != int64(7) {
			t.Errorf("%s: saved %v", name, n)
		}
	}
}

func TestASaveV1CouldReadInNoFormIsStoredAsJSON(t *testing.T) {
	const old = "a: 1\n"
	f, _ := target(t, old, 0o600)
	deep := any("x")
	for range v1Depth + 20 {
		deep = []any{deep}
	}
	if err := f.WriteJSON(yamlrt.Map{{Key: "a", Value: deep}}); err == nil {
		t.Error("converted")
	}
	fileIs(t, f.Path, old, 0o600)
	if err := f.Write(yamlrt.Map{{Key: "a", Value: deep}}); err != nil {
		t.Fatal(err)
	}
	fileIs(t, f.Path+BackupSuffix, old, 0o600)
	if now, _ := os.ReadFile(f.Path); !isJSON(now) {
		t.Errorf("%.60q", now)
	}
}

func TestAFileOverTheReadLimitIsNeverWritten(t *testing.T) {
	for _, text := range []string{"-", "", "{\"a\": 1}", "a: 1\n"} {
		f, _ := target(t, text, 0o600)
		f.Max = 300
		if err := f.Write(yamlrt.Map{{Key: "a", Value: strings.Repeat("x", 400)}}); err == nil {
			t.Errorf("%q: written", text)
		}
		if text != "-" {
			fileIs(t, f.Path, text, 0o600)
		}
		if copies, _ := filepath.Glob(f.Path + BackupSuffix + "*"); len(copies) != 0 {
			t.Errorf("%q: a copy for nothing: %v", text, copies)
		}
	}
}

func TestACopyMadeByRootBelongsToTheOwnerOfTheFile(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to give files away")
	}
	for _, keep := range []bool{true, false} {
		f, _ := target(t, "a: 1\n", 0o640)
		f.Private, f.Owner = true, keep
		if err := os.Chown(f.Path, 1000, 1001); err != nil {
			t.Fatal(err)
		}
		if done, err := f.Convert(); !done || err != nil {
			t.Fatal(done, err)
		}
		want := [2]uint32{0, uint32(os.Getegid())}
		if keep {
			want = [2]uint32{1000, 1001}
		}
		for _, path := range []string{f.Path, f.Path + BackupSuffix} {
			st, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			sys := st.Sys().(*syscall.Stat_t)
			if got := [2]uint32{sys.Uid, sys.Gid}; got != want || st.Mode().Perm() != 0o600 {
				t.Errorf("keep %v: %s belongs to %v with mode %o, want %v", keep, filepath.Base(path), got, st.Mode().Perm(), want)
			}
		}
	}
}
