package ownfile

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

var (
	ErrLink    = errors.New("it is a link")
	ErrMounted = errors.New("it is mounted as a single file")
)

var mounts = func() string {
	b, _ := os.ReadFile("/proc/self/mountinfo")
	return string(b)
}

var unescape = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)

func mounted(path string) bool {
	folder, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return false
	}
	path = filepath.Join(folder, filepath.Base(path))
	for line := range strings.SplitSeq(mounts(), "\n") {
		if f := strings.Fields(line); len(f) > 4 && unescape.Replace(f[4]) == path {
			return true
		}
	}
	return false
}

func Move(from, to string) (moved bool, err error) {
	if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	st, err := os.Lstat(from)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if st.Mode()&fs.ModeSymlink != 0 {
		return false, ErrLink
	}
	if mounted(from) {
		return false, ErrMounted
	}
	unlock, ok := fileio.StrictLock(from)
	if !ok {
		return false, errors.New("its lock file cannot be used")
	}
	defer unlock()
	blob, err := fileio.ReadRegularNoFollow(from, MaxSize)
	if err != nil {
		return false, err
	}
	doc, err := Parse(blob)
	if err != nil || doc.Form == Blank {
		return false, err
	}
	if err := fileio.WriteNewLocked(to, blob, fileio.SecretMode, st); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return false, nil
		}
		return false, err
	}
	if back, err := fileio.ReadRegularNoFollow(to, MaxSize); err != nil || !bytes.Equal(back, blob) {
		os.Remove(to)
		return false, fmt.Errorf("the copy could not be read back: %w", errors.Join(err, errors.New("it differs")))
	}
	return true, nil
}

func keptBeside(path string, blob []byte) bool {
	base, ok := strings.CutSuffix(path, ".json")
	if !ok {
		return false
	}
	kept, err := fileio.ReadRegularNoFollow(base+".yml", int64(len(blob)))
	return err == nil && bytes.Equal(kept, blob)
}
