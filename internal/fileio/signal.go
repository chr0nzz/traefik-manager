package fileio

import (
	"errors"
	"io"
	"os"
	"syscall"
)

func WriteSignal(path, text string, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, mode)
	if errors.Is(err, syscall.ELOOP) {
		return &os.PathError{Op: "open", Path: path, Err: errors.New("it is a link, a signal file must be a regular file")}
	}
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err == nil && !st.Mode().IsRegular() {
		err = &os.PathError{Op: "open", Path: path, Err: ErrNotRegular}
	}
	if err == nil {
		err = f.Truncate(0)
	}
	if err == nil {
		_, err = io.WriteString(f, text)
	}
	return errors.Join(err, f.Close())
}
