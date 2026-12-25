package fileio

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestAMountedFileIsCompleteAfterEveryStep(t *testing.T) {
	defer func() { renameFile, eachStep = os.Rename, nil }()
	renameFile = func(string, string) error { return &os.LinkError{Op: "rename", Err: syscall.EBUSY} }
	long, short := "a: 1\n"+strings.Repeat("b: [1, 2, 3]\n", 3000)+"end: true\n", "a: 2\nend: true\n"
	for name, c := range map[string][2]string{"longer": {short, long}, "shorter": {long, short}, "same size": {"a: 1\n", "a: 2\n"}, "from empty": {"", short}, "to empty": {short, ""}} {
		for _, write := range []func(string) error{
			func(p string) error { return WriteAtomic(p, []byte(c[1]), Options{}) },
			func(p string) error { return WriteThrough(p, []byte(c[1]), nil) },
		} {
			path := filepath.Join(t.TempDir(), "dynamic.yml")
			os.WriteFile(path, []byte(c[0]), 0o640)
			before, _ := os.Stat(path)
			steps := 0
			eachStep = func() {
				steps++
				b, _ := os.ReadFile(path)
				if got := strings.TrimRight(string(b), "\n"); got != strings.TrimRight(c[0], "\n") && got != strings.TrimRight(c[1], "\n") {
					t.Errorf("%s: step %d leaves %d bytes: %.60q", name, steps, len(b), b)
				}
			}
			if err := write(path); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			after, _ := os.Stat(path)
			if b, _ := os.ReadFile(path); string(b) != c[1] || !os.SameFile(before, after) || after.Mode() != before.Mode() || steps == 0 {
				t.Errorf("%s: %d bytes, same file %v, %v, %d steps", name, len(b), os.SameFile(before, after), after.Mode(), steps)
			}
		}
	}
}

func TestAReadOnlyFolderIsWrittenTheSameWay(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	defer func() { eachStep = nil }()
	dir := t.TempDir()
	path := filepath.Join(dir, "dynamic.yml")
	os.WriteFile(path, []byte("old: 1\n"), 0o644)
	os.Chmod(dir, 0o500)
	defer os.Chmod(dir, 0o700)
	eachStep = func() {
		if b, _ := os.ReadFile(path); !strings.HasPrefix(string(b), "old: 1\n") && !strings.HasPrefix(string(b), "new: 12345\n") {
			t.Errorf("%q", b)
		}
	}
	if err := WriteThrough(path, []byte("new: 12345\n"), nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "new: 12345\n" {
		t.Errorf("%q", b)
	}
}

func TestAFullDiskLeavesTheMountedFileAsItWas(t *testing.T) {
	var was syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &was); err != nil {
		t.Skip(err)
	}
	path := filepath.Join(t.TempDir(), "dynamic.yml")
	os.WriteFile(path, []byte("old: 1\n"), 0o644)
	limited := was
	limited.Cur = 4096
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limited); err != nil {
		t.Skip(err)
	}
	err := writeInPlace(path, []byte(strings.Repeat("x: 1\n", 5000)))
	syscall.Setrlimit(syscall.RLIMIT_FSIZE, &was)
	if !errors.Is(err, syscall.EFBIG) {
		t.Fatalf("%v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "old: 1\n" {
		t.Errorf("%d bytes: %.40q", len(b), b)
	}
}

func TestAPrivateMountedFileIsWrittenInPlaceAndNarrowed(t *testing.T) {
	defer func() { renameFile = os.Rename }()
	renameFile = func(string, string) error { return &os.LinkError{Op: "rename", Err: syscall.EBUSY} }
	path := filepath.Join(t.TempDir(), "manager.yml")
	os.WriteFile(path, []byte("old: 1\n"), 0o644)
	os.Chmod(path, 0o644)
	before, _ := os.Stat(path)
	if err := WriteAtomic(path, []byte("new: 1\n"), Options{Private: true, Locked: true}); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(path)
	left, _ := os.ReadDir(filepath.Dir(path))
	if b, _ := os.ReadFile(path); string(b) != "new: 1\n" || !os.SameFile(before, after) || after.Mode().Perm() != 0o600 || len(left) != 1 {
		t.Errorf("%q, same file %v, mode %o, %d files", b, os.SameFile(before, after), after.Mode().Perm(), len(left))
	}
}
