package fileio

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const SecretMode os.FileMode = 0o600

var (
	inplaceMu sync.Mutex
	inplace   = map[string]bool{}
	tmpSeq    uint64
	tmpMu     sync.Mutex
)

func tmpName(path string) string {
	tmpMu.Lock()
	tmpSeq++
	n := tmpSeq
	tmpMu.Unlock()
	return fmt.Sprintf("%s.tmp.%d.%d", path, os.Getpid(), n)
}

type Options struct {
	Private  bool
	UmaskNew bool
	Locked   bool
	Logger   *log.Logger

	KeepOwner bool
	NewTimes  bool
	NewMode   os.FileMode

	shown    string
	noFollow bool
}

func (o Options) stat(path string) (os.FileInfo, error) {
	if !o.noFollow {
		return os.Stat(path)
	}
	st, err := os.Lstat(path)
	if err == nil && st.Mode()&os.ModeSymlink != 0 {
		return nil, &os.PathError{Op: "stat", Path: path, Err: os.ErrNotExist}
	}
	return st, err
}

var ErrOwner = errors.New("the owner of the file cannot be kept")

var (
	afterWrite func(tmp string)
	eachStep   func()
	renameFile = os.Rename
	chown      = (*os.File).Chown
)

func WriteAtomic(path string, data []byte, opt Options) error {
	tmp := tmpName(path)
	f, err := createExclusive(tmp, SecretMode, false)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if afterWrite != nil {
		afterWrite(tmp)
	}
	mode, err := finalMode(path, tmp, opt)
	if err == nil && opt.KeepOwner {
		err = keepOwner(path, f, opt)
	}
	if err == nil {
		err = f.Chmod(mode)
	}
	if err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if !opt.Private && !opt.NewTimes {
		copyTimes(path, tmp, opt)
	}
	return replaceOrCopy(tmp, path, opt)
}

func owner(st os.FileInfo) (uid, gid int, ok bool) {
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(sys.Uid), int(sys.Gid), true
}

func keepOwner(path string, f *os.File, opt Options) error {
	old, err := opt.stat(path)
	if err != nil {
		return nil
	}
	now, err := f.Stat()
	if err != nil {
		return err
	}
	uid, gid, ok1 := owner(old)
	u, g, ok2 := owner(now)
	if !ok1 || !ok2 || (u == uid && g == gid) {
		return nil
	}
	if chown(f, uid, gid) != nil {
		return ErrOwner
	}
	return nil
}

func finalMode(path, tmp string, opt Options) (os.FileMode, error) {
	st, err := opt.stat(path)
	switch {
	case opt.Private && err == nil:
		return st.Mode().Perm() & SecretMode, nil
	case opt.Private:
		return SecretMode, nil
	case err == nil:
		return st.Mode().Perm(), nil
	case opt.NewMode != 0:
		return opt.NewMode, nil
	case opt.UmaskNew:
		mask, err := currentUmask(tmp)
		return 0o666 &^ mask, err
	}
	return 0o644, nil
}

func currentUmask(tmp string) (os.FileMode, error) {
	if mask, ok := procUmask(); ok {
		return mask, nil
	}
	return probeUmask(tmp)
}

func procUmask() (os.FileMode, bool) {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "Umask:"); ok {
			if n, err := strconv.ParseUint(strings.TrimSpace(v), 8, 32); err == nil {
				return os.FileMode(n) & 0o777, true
			}
		}
	}
	return 0, false
}

func probeUmask(tmp string) (os.FileMode, error) {
	probe := tmp + ".umask"
	f, err := createExclusive(probe, 0o666, true)
	if err != nil {
		return 0, err
	}
	defer os.Remove(probe)
	st, err := f.Stat()
	f.Close()
	if err != nil {
		return 0, err
	}
	return 0o666 &^ st.Mode().Perm(), nil
}

func createExclusive(path string, mode os.FileMode, umask bool) (*os.File, error) {
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL | syscall.O_NOFOLLOW
	f, err := os.OpenFile(path, flags, mode)
	if errors.Is(err, os.ErrExist) {
		if st, lerr := os.Lstat(path); lerr == nil && !st.IsDir() {
			os.Remove(path)
			f, err = os.OpenFile(path, flags, mode)
		}
	}
	if err == nil && !umask {
		err = f.Chmod(mode)
		if err != nil {
			f.Close()
			return nil, err
		}
	}
	return f, err
}

func copyTimes(src, dst string, opt Options) {
	st, err := opt.stat(src)
	if err != nil {
		return
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		atime := time.Unix(int64(sys.Atim.Sec), int64(sys.Atim.Nsec))
		os.Chtimes(dst, atime, st.ModTime())
	}
}

func replaceOrCopy(tmp, path string, opt Options) error {
	err := renameFile(tmp, path)
	if err == nil {
		return nil
	}
	if !errors.Is(err, syscall.EBUSY) && !errors.Is(err, syscall.EXDEV) {
		return err
	}
	shown := path
	if opt.shown != "" {
		shown = opt.shown
	}
	inplaceMu.Lock()
	first := !inplace[shown]
	inplace[shown] = true
	inplaceMu.Unlock()
	if first && opt.Logger != nil {
		opt.Logger.Printf("%s is a bind-mounted file, writing through it in place", shown)
	}
	if !opt.Locked {
		unlock := Lock(shown)
		defer unlock()
	}
	if opt.Private {
		narrow(path)
	}
	return copyFile(tmp, path)
}

func narrow(path string) {
	f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Mode().Perm()&^SecretMode != 0 {
		f.Chmod(st.Mode().Perm() & SecretMode)
	}
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return writeInPlace(dst, data)
}

func writeInPlace(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	return errors.Join(overwrite(f, data), f.Close())
}

func overwrite(f *os.File, data []byte) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		_, err := f.Write(data)
		return err
	}
	old, size := st.Size(), int64(len(data))
	if size > old {
		if _, err := f.WriteAt(bytes.Repeat([]byte("\n"), int(size-old)), old); err != nil {
			return errors.Join(err, f.Truncate(old))
		}
		step()
	}
	padded := data
	if size < old {
		padded = append(append(make([]byte, 0, old), data...), bytes.Repeat([]byte("\n"), int(old-size))...)
	}
	if _, err := f.WriteAt(padded, 0); err != nil {
		return err
	}
	step()
	if size >= old {
		return nil
	}
	err = f.Truncate(size)
	step()
	return err
}

func step() {
	if eachStep != nil {
		eachStep()
	}
}

func TightenSecretFile(path string, info, warn *log.Logger) {
	st, err := os.Stat(path)
	if err != nil {
		return
	}
	cur := st.Mode().Perm()
	if cur&0o077 == 0 {
		return
	}
	if err := os.Chmod(path, cur&SecretMode); err != nil {
		if warn != nil {
			warn.Printf("Could not narrow the permissions on %s (%v). It holds secrets and is readable by other users; chmod 600 it by hand.", path, err)
		}
		return
	}
	if info != nil {
		info.Printf("Narrowed %s from %o to %o - it holds secrets and was readable by other users on the host", path, cur, cur&SecretMode)
	}
}

func Umask() (os.FileMode, bool) { return procUmask() }
