package fileio

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

var (
	linkNew   = os.Link
	renameNew = func(from, to string) error {
		return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
	}
	syncFolder = syncDir
)

func WriteNew(path string, data []byte, mode os.FileMode, ownerOf os.FileInfo) error {
	return writeNewBy(path, data, mode, ownerOf, func(string) error { return createNew(path, data, mode, ownerOf) })
}

func WriteNewLocked(path string, data []byte, mode os.FileMode, ownerOf os.FileInfo) error {
	return writeNewBy(path, data, mode, ownerOf, func(tmp string) error {
		if _, err := os.Lstat(path); err == nil {
			return os.ErrExist
		}
		return os.Rename(tmp, path)
	})
}

func writeNewBy(path string, data []byte, mode os.FileMode, ownerOf os.FileInfo, last func(tmp string) error) error {
	tmp := tmpName(path)
	f, err := createExclusive(tmp, SecretMode, false)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if err := fill(f, data, mode, ownerOf); err != nil {
		return err
	}
	if afterWrite != nil {
		afterWrite(tmp)
	}
	err = linkNew(tmp, path)
	if err != nil && !errors.Is(err, os.ErrExist) {
		err = renameNew(tmp, path)
	}
	if err != nil && !errors.Is(err, os.ErrExist) {
		err = last(tmp)
	}
	if err != nil {
		return err
	}
	os.Remove(tmp)
	return syncFolder(filepath.Dir(path))
}

func createNew(path string, data []byte, mode os.FileMode, ownerOf os.FileInfo) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, SecretMode)
	if err != nil {
		return err
	}
	err = fill(f, data, mode, ownerOf)
	if err != nil {
		os.Remove(path)
	}
	return err
}

func fill(f *os.File, data []byte, mode os.FileMode, ownerOf os.FileInfo) error {
	_, err := f.Write(data)
	if err == nil && ownerOf != nil {
		if uid, gid, ok := owner(ownerOf); ok {
			err = chown(f, uid, gid)
		}
	}
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err == nil {
		err = errors.Join(d.Sync(), d.Close())
	}
	for _, harmless := range []error{syscall.EINVAL, syscall.ENOTSUP, syscall.ENOSYS, os.ErrPermission} {
		if errors.Is(err, harmless) {
			return nil
		}
	}
	return err
}
