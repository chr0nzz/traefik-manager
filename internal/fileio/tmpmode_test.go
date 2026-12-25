package fileio

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWriteAtomicTempFileIsOwnerOnlyUntilRename(t *testing.T) {
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)
	dir := t.TempDir()
	existing := filepath.Join(dir, "existing.yml")
	os.WriteFile(existing, []byte("a: 0\n"), 0o600)
	os.Chmod(existing, 0o664)
	cases := []struct {
		name string
		path string
		opt  Options
		want os.FileMode
	}{
		{"umask-new", filepath.Join(dir, "fresh.yml"), Options{UmaskNew: true}, 0o644},
		{"plain-new", filepath.Join(dir, "plain.yml"), Options{}, 0o644},
		{"existing", existing, Options{UmaskNew: true}, 0o664},
		{"existing-plain", existing, Options{}, 0o664},
		{"private", filepath.Join(dir, "secret.yml"), Options{Private: true}, 0o600},
	}
	defer func() { afterWrite = nil }()
	for _, c := range cases {
		var seen os.FileMode
		var seenData string
		afterWrite = func(tmp string) {
			st, err := os.Lstat(tmp)
			if err != nil {
				t.Fatal(err)
			}
			seen = st.Mode().Perm()
			b, _ := os.ReadFile(tmp)
			seenData = string(b)
		}
		data := "a: " + c.name + "\n"
		if err := WriteAtomic(c.path, []byte(data), c.opt); err != nil {
			t.Fatal(err)
		}
		if seen != 0o600 {
			t.Errorf("%s: temp file mode %o while it holds the data, want 600", c.name, seen)
		}
		if seenData != data {
			t.Errorf("%s: temp file holds %q", c.name, seenData)
		}
		st, err := os.Stat(c.path)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != c.want {
			t.Errorf("%s: final mode %o, want %o", c.name, st.Mode().Perm(), c.want)
		}
		if b, _ := os.ReadFile(c.path); string(b) != data {
			t.Errorf("%s: bytes %q, want %q", c.name, b, data)
		}
	}
}

func TestUmaskReadersAgree(t *testing.T) {
	old := syscall.Umask(0o037)
	defer syscall.Umask(old)
	tmp := filepath.Join(t.TempDir(), "x.tmp.1.1")
	probe, err := probeUmask(tmp)
	if err != nil || 0o666&^probe != 0o640 {
		t.Fatalf("probe umask %o %v, want a new file mode of 640", probe, err)
	}
	if _, err := os.Lstat(tmp + ".umask"); !os.IsNotExist(err) {
		t.Fatalf("probe file left behind: %v", err)
	}
	if proc, ok := procUmask(); ok && proc != 0o037 {
		t.Fatalf("proc umask %o, want 37", proc)
	}
	if got, err := currentUmask(tmp); err != nil || got != 0o037 {
		t.Fatalf("umask %o %v, want 37", got, err)
	}
}
