package fileio

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestLockExcludesGoroutines(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dynamic.yml")
	var inside, maxInside int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock := Lock(p)
			n := atomic.AddInt32(&inside, 1)
			for {
				m := atomic.LoadInt32(&maxInside)
				if n <= m || atomic.CompareAndSwapInt32(&maxInside, m, n) {
					break
				}
			}
			time.Sleep(5 * time.Millisecond)
			atomic.AddInt32(&inside, -1)
			unlock()
		}()
	}
	wg.Wait()
	if maxInside != 1 {
		t.Fatalf("%d holders at once", maxInside)
	}
	if _, err := os.Stat(p + ".lock"); err != nil {
		t.Fatalf("lock file not created: %v", err)
	}
}

func TestLockWaitsForPythonsLock(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available")
	}
	p := filepath.Join(t.TempDir(), "manager.yml")
	cmd := exec.Command(py, "-c", `
import fcntl, sys, time
fh = open(sys.argv[1] + '.lock', 'a+')
fcntl.flock(fh.fileno(), fcntl.LOCK_EX)
print('held', flush=True)
time.sleep(0.5)
fcntl.flock(fh.fileno(), fcntl.LOCK_UN)
`, p)
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	line, _ := bufio.NewReader(out).ReadString('\n')
	if strings.TrimSpace(line) != "held" {
		t.Fatalf("python said %q", line)
	}
	start := time.Now()
	unlock := Lock(p)
	waited := time.Since(start)
	unlock()
	if waited < 300*time.Millisecond {
		t.Fatalf("got the lock after %v while Python held it", waited)
	}
}

func TestEditLockNamesMatchPython(t *testing.T) {
	dir := t.TempDir()
	EditLock(filepath.Join(dir, "manager.yml"), "")()
	EditLock(filepath.Join(dir, "manager.yml"), "config:agent:a1")()
	for _, name := range []string{"994773abeb2e66f97a1ce43b4340a58876883def.lock", "1c5e3ffdc1808abbc882bd7d32386e30cdc3f30b.lock"} {
		if _, err := os.Stat(filepath.Join(dir, ".locks", name)); err != nil {
			t.Errorf("missing %s: %v", name, err)
		}
	}
}

func TestWriteAtomicReplacesAndKeepsMode(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dynamic.yml")
	os.WriteFile(p, []byte("old\n"), 0o640)
	old := time.Unix(1700000000, 0)
	os.Chtimes(p, old, old)
	if err := WriteAtomic(p, []byte("new\n"), Options{}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	st, _ := os.Stat(p)
	if string(b) != "new\n" || st.Mode().Perm() != 0o640 {
		t.Fatalf("%q %v", b, st.Mode().Perm())
	}
	left, _ := filepath.Glob(p + ".tmp.*")
	if len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

func TestWriteAtomicPrivateIsOwnerOnly(t *testing.T) {
	dir := t.TempDir()
	fresh := filepath.Join(dir, "agents.yml")
	if err := WriteAtomic(fresh, []byte("a: 1\n"), Options{Private: true}); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(fresh); st.Mode().Perm() != 0o600 {
		t.Fatalf("new private file mode %v", st.Mode().Perm())
	}
	loose := filepath.Join(dir, "manager.yml")
	os.WriteFile(loose, []byte("x\n"), 0o644)
	os.Chmod(loose, 0o644)
	if err := WriteAtomic(loose, []byte("y\n"), Options{Private: true}); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(loose); st.Mode().Perm() != 0o600 {
		t.Fatalf("rewritten private file mode %v", st.Mode().Perm())
	}
	tight := filepath.Join(dir, "tight.yml")
	os.WriteFile(tight, []byte("x\n"), 0o400)
	os.Chmod(tight, 0o400)
	if err := WriteAtomic(tight, []byte("y\n"), Options{Private: true}); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(tight); st.Mode().Perm() != 0o400 {
		t.Fatalf("a tighter mode must be kept, got %v", st.Mode().Perm())
	}
}

func TestCreateExclusiveDoesNotFollowAPlantedSymlink(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim")
	os.WriteFile(victim, []byte("keep"), 0o644)
	link := filepath.Join(dir, "dynamic.yml.tmp.1.1")
	if err := os.Symlink(victim, link); err != nil {
		t.Fatal(err)
	}
	f, err := createExclusive(link, 0o600, false)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("new")
	f.Close()
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("symlink target written: %q", b)
	}
	if st, _ := os.Lstat(link); st.Mode()&os.ModeSymlink != 0 {
		t.Fatal("still a symlink")
	}
}

func TestCopyFileWritesThroughInPlace(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	os.WriteFile(src, []byte("new content"), 0o644)
	os.WriteFile(dst, []byte("old content that is longer"), 0o644)
	before, _ := os.Stat(dst)
	if err := copyFile(src, dst); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(dst)
	if b, _ := os.ReadFile(dst); string(b) != "new content" || !os.SameFile(before, after) {
		t.Fatalf("%q same=%v", b, os.SameFile(before, after))
	}
}

func TestBackupNameAndPrune(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "dynamic.yml")
	os.WriteFile(src, []byte("v1\n"), 0o640)
	mt := time.Unix(1700000000, 0)
	os.Chtimes(src, mt, mt)
	bdir := filepath.Join(dir, "backups")
	tick := time.Date(2026, 12, 19, 10, 0, 0, 0, time.Local)
	now = func() time.Time { tick = tick.Add(time.Second); return tick }
	defer func() { now = time.Now }()
	var made []string
	for i := 0; i < 5; i++ {
		p, err := CreateBackup(src, bdir, "dynamic.yml", 3, nil)
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, filepath.Base(p))
	}
	if made[0] != "dynamic.yml.20261219_100001.bak" {
		t.Fatalf("name %s", made[0])
	}
	left, _ := filepath.Glob(filepath.Join(bdir, "*.bak"))
	if len(left) != 3 || filepath.Base(left[0]) != made[2] {
		t.Fatalf("kept %v", left)
	}
	st, _ := os.Stat(left[2])
	if st.Mode().Perm() != 0o640 || !st.ModTime().Equal(mt) {
		t.Fatalf("mode %v mtime %v", st.Mode().Perm(), st.ModTime())
	}
	other := filepath.Join(bdir, "dynamic.yml.extra.bak")
	os.WriteFile(other, nil, 0o644)
	Prune(bdir, "dynamic.yml", 1, nil)
	if _, err := os.Stat(other); err != nil {
		t.Fatal("prune removed a file that is not a backup of this base")
	}
}

func TestBackupWaitsForAFreeName(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "dynamic.yml")
	os.WriteFile(src, []byte("x"), 0o644)
	calls := 0
	now = func() time.Time {
		calls++
		if calls < 3 {
			return time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local)
		}
		return time.Date(2026, 1, 1, 0, 0, 1, 0, time.Local)
	}
	defer func() { now = time.Now }()
	bdir := filepath.Join(dir, "b")
	os.MkdirAll(bdir, 0o755)
	os.WriteFile(filepath.Join(bdir, "dynamic.yml.20260101_000000.bak"), []byte("older"), 0o644)
	p, err := CreateBackup(src, bdir, "dynamic.yml", 0, nil)
	if err != nil || filepath.Base(p) != "dynamic.yml.20260101_000001.bak" {
		t.Fatalf("%s %v", p, err)
	}
	if b, _ := os.ReadFile(filepath.Join(bdir, "dynamic.yml.20260101_000000.bak")); string(b) != "older" {
		t.Fatal("existing backup overwritten")
	}
}

func TestNoBackupWithoutASource(t *testing.T) {
	p, err := CreateBackup(filepath.Join(t.TempDir(), "missing.yml"), t.TempDir(), "missing.yml", 0, nil)
	if p != "" || err != nil {
		t.Fatalf("%q %v", p, err)
	}
}

func TestTightenSecretFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "manager.yml")
	os.WriteFile(p, []byte("x"), 0o644)
	os.Chmod(p, 0o644)
	TightenSecretFile(p, nil, nil)
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode().Perm())
	}
}

func TestStrictEditLockReportsAMissingFlock(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".locks"), []byte("x"), 0o600)
	for range 2 {
		if unlock, ok := StrictEditLock(filepath.Join(dir, "manager.yml"), ""); ok || unlock != nil {
			t.Fatal("strict lock reported held without a lock file")
		}
	}
	os.Remove(filepath.Join(dir, ".locks"))
	unlock, ok := StrictEditLock(filepath.Join(dir, "manager.yml"), "")
	if !ok {
		t.Fatal("strict lock not taken")
	}
	unlock()
}

func TestInPlaceWriteUnderTheCallersLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.yml")
	tmp := path + ".new"
	os.WriteFile(path, []byte("old"), 0o600)
	renameFile = func(string, string) error { return syscall.EBUSY }
	defer func() { renameFile = os.Rename }()
	unlock := Lock(path)
	done := make(chan error, 1)
	go func() {
		os.WriteFile(tmp, []byte("new"), 0o600)
		done <- replaceOrCopy(tmp, path, Options{Locked: true})
	}()
	select {
	case err := <-done:
		unlock()
		if b, _ := os.ReadFile(path); err != nil || string(b) != "new" {
			t.Fatalf("%q %v", b, err)
		}
	case <-time.After(5 * time.Second):
		unlock()
		t.Fatal("waited for the lock its caller holds")
	}
}
