package fileio

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWriteAtomicUmaskNew(t *testing.T) {
	old := syscall.Umask(0o027)
	defer syscall.Umask(old)
	dir := t.TempDir()
	fresh := filepath.Join(dir, "fresh.yml")
	if err := WriteAtomic(fresh, []byte("a: 1\n"), Options{UmaskNew: true}); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(fresh)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Mode().Perm(); got != 0o640 {
		t.Errorf("new file mode %o, want 640 from the umask like Python open('w')", got)
	}
	kept := filepath.Join(dir, "kept.yml")
	os.WriteFile(kept, []byte("a: 1\n"), 0o600)
	os.Chmod(kept, 0o604)
	if err := WriteAtomic(kept, []byte("a: 2\n"), Options{UmaskNew: true}); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(kept); st.Mode().Perm() != 0o604 {
		t.Errorf("existing file mode %o, want 604 kept", st.Mode().Perm())
	}
	plain := filepath.Join(dir, "plain.yml")
	if err := WriteAtomic(plain, []byte("a: 1\n"), Options{}); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(plain); st.Mode().Perm() != 0o644 {
		t.Errorf("without UmaskNew mode %o, want 644", st.Mode().Perm())
	}
}
