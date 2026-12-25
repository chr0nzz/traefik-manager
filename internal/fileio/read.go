package fileio

import (
	"errors"
	"io"
	"os"
	"syscall"
)

const MaxStateRead = 16 << 20

var (
	ErrNotRegular = errors.New("not a regular file")
	ErrTooLarge   = errors.New("file too large")
)

func ReadRegular(path string, max int64) ([]byte, error) {
	return readRegular(path, max, 0)
}

func ReadRegularNoFollow(path string, max int64) ([]byte, error) {
	return readRegular(path, max, syscall.O_NOFOLLOW)
}

func OpenRegular(path string) (*os.File, os.FileInfo, error) {
	return openRegular(path, 0)
}

func openRegular(path string, flags int) (*os.File, os.FileInfo, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|flags, 0)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	switch {
	case err != nil:
	case st.IsDir():
		err = &os.PathError{Op: "read", Path: path, Err: syscall.EISDIR}
	case !st.Mode().IsRegular():
		err = ErrNotRegular
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, st, nil
}

func readRegular(path string, max int64, flags int) ([]byte, error) {
	f, _, err := openRegular(path, flags)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, ErrTooLarge
	}
	return b, nil
}
