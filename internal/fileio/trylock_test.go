package fileio

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestTryLockDoesNotWait(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cache.json")
	unlock, held := TryLock(p)
	if !held {
		t.Fatal("free lock refused")
	}
	if _, again := TryLock(p); again {
		t.Fatal("taken twice")
	}
	f, _ := os.Open(p + ".lock")
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
		t.Fatal("the lock file is not locked")
	}
	f.Close()
	unlock()
	unlock, held = TryLock(p)
	if !held {
		t.Fatal("not free after unlock")
	}
	unlock()
	Lock(p)()
}

func TestTryLockSeesPythonsLock(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available")
	}
	p := filepath.Join(t.TempDir(), "cache.json")
	cmd := exec.Command(py, "-c", `
import fcntl, sys
fh = open(sys.argv[1] + '.lock', 'a+')
fcntl.flock(fh.fileno(), fcntl.LOCK_EX)
print('held', flush=True)
sys.stdin.read()
`, p)
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	out.Read(make([]byte, 5))
	start := time.Now()
	_, held := TryLock(p)
	if held || time.Since(start) > time.Second {
		t.Errorf("held %v after %s", held, time.Since(start))
	}
	in.Close()
	cmd.Wait()
	unlock, held := TryLock(p)
	if !held {
		t.Fatal("still refused after Python let go")
	}
	unlock()
}

func TestTryLockWithoutLockFile(t *testing.T) {
	unlock, held := TryLock(filepath.Join(t.TempDir(), "missing", "cache.json"))
	if !held {
		t.Fatal("refused without a folder, v1 goes on")
	}
	unlock()
}
