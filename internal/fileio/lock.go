package fileio

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
)

var (
	guard sync.Mutex
	mus   = map[string]*sync.Mutex{}
	turns = map[string]int{}
)

func turnsOf(path string) int {
	guard.Lock()
	defer guard.Unlock()
	return turns[path]
}

func countTurn(path string) {
	guard.Lock()
	defer guard.Unlock()
	turns[path]++
}

func pathMutex(path string) *sync.Mutex {
	key, err := filepath.Abs(path)
	if err != nil {
		key = path
	}
	guard.Lock()
	defer guard.Unlock()
	m := mus[key]
	if m == nil {
		m = &sync.Mutex{}
		mus[key] = m
	}
	return m
}

var ErrLockFile = errors.New("it is a link or no regular file. Delete it, Traefik Manager makes a new one")

var LockWarn atomic.Pointer[log.Logger]

var toldLocks sync.Map

func tellLock(path string, err error) {
	to := LockWarn.Load()
	if to == nil || !errors.Is(err, ErrLockFile) {
		return
	}
	if _, told := toldLocks.LoadOrStore(path, true); !told {
		to.Printf("The lock file %s.lock is not used: %v", path, ErrLockFile)
	}
}

func openLock(path string) (*os.File, error) { return OpenLock(path+".lock", 0o644) }

func OpenLock(path string, mode os.FileMode) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, mode)
	if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.EISDIR) || errors.Is(err, syscall.ENXIO) {
		return nil, ErrLockFile
	}
	if err != nil {
		return nil, err
	}
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, ErrLockFile
	}
	return f, nil
}

func Lock(path string) func() {
	m := pathMutex(path)
	m.Lock()
	f, err := openLock(path)
	tellLock(path, err)
	if err == nil {
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			f.Close()
			f = nil
		}
	} else {
		f = nil
	}
	return func() {
		if f != nil {
			syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
			f.Close()
		}
		m.Unlock()
	}
}

func TryLock(path string) (func(), bool) {
	m := pathMutex(path)
	if !m.TryLock() {
		return nil, false
	}
	f, err := openLock(path)
	if err != nil {
		tellLock(path, err)
		return m.Unlock, true
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		m.Unlock()
		return nil, false
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
		m.Unlock()
	}, true
}

func StrictLock(path string) (func(), bool) {
	m := pathMutex(path)
	m.Lock()
	f, err := openLock(path)
	if err != nil {
		tellLock(path, err)
		m.Unlock()
		return nil, false
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		m.Unlock()
		return nil, false
	}
	countTurn(path)
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
		m.Unlock()
	}, true
}

func editLockPath(settingsPath, scope string) string {
	if scope == "" {
		scope = "config:local"
	}
	base := filepath.Join(filepath.Dir(absOr(settingsPath)), ".locks")
	os.MkdirAll(base, 0o755)
	sum := sha1.Sum([]byte(scope))
	return filepath.Join(base, hex.EncodeToString(sum[:]))
}

func EditLock(settingsPath, scope string) func() {
	return Lock(editLockPath(settingsPath, scope))
}

func StrictEditLock(settingsPath, scope string) (func(), bool) {
	return StrictLock(editLockPath(settingsPath, scope))
}

func absOr(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return a
}
