package fileio

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"syscall"
	"time"
)

var now = time.Now

var ErrRefused = errors.New("the path leads to a file of Traefik Manager")

func BackupName(base string) string { return backupName(base, now) }

func backupName(base string, clock func() time.Time) string {
	return fmt.Sprintf("%s.%s.bak", base, clock().Format("20060102_150405"))
}

func CreateBackup(src, dir, base string, keep int, logger *log.Logger) (string, error) {
	return CreateBackupAt(src, dir, base, keep, logger, now)
}

func CreateBackupAt(src, dir, base string, keep int, logger *log.Logger, clock func() time.Time) (string, error) {
	return CreateBackupIf(src, nil, dir, base, keep, logger, clock)
}

func CreateBackupIf(src string, refused func(real string) bool, dir, base string, keep int, logger *log.Logger, clock func() time.Time) (string, error) {
	if clock == nil {
		clock = now
	}
	p, err := resolveIf(src, refused)
	if errors.Is(err, os.ErrNotExist) || err == nil && !p.Exists {
		p.Close()
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer p.Close()
	return backUp(func(dest string, replace bool) error { return p.named(copyPreserving(p.at(), dest, replace)) }, dir, base, keep, logger, clock)
}

func resolveIf(path string, refused func(real string) bool) (*Place, error) {
	p, err := Resolve(path)
	if err == nil && refused != nil && refused(p.Real) {
		p.Close()
		return nil, &os.PathError{Op: "open", Path: path, Err: ErrRefused}
	}
	return p, err
}

func (c *Content) BackupAt(dir, base string, keep int, logger *log.Logger, clock func() time.Time) (string, error) {
	return backUp(func(dest string, replace bool) error { return save(bytes.NewReader(c.Data), c.Info, dest, replace) }, dir, base, keep, logger, clock)
}

func backUp(write func(dest string, replace bool) error, dir, base string, keep int, logger *log.Logger, clock func() time.Time) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	dest := filepath.Join(dir, backupName(base, clock))
	for i := 0; ; i++ {
		err := write(dest, i >= 40)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) || i >= 40 {
			return "", err
		}
		time.Sleep(50 * time.Millisecond)
		dest = filepath.Join(dir, backupName(base, clock))
	}
	if logger != nil {
		logger.Printf("Backup created: %s", dest)
	}
	Prune(dir, base, keep, logger)
	return dest, nil
}

func copyPreserving(src, dst string, replace bool) error {
	in, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	return save(in, st, dst, replace)
}

func save(in io.Reader, st os.FileInfo, dst string, replace bool) error {
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, SecretMode)
	if err != nil && replace {
		out, err = createExclusive(dst, SecretMode, false)
	}
	if err != nil {
		return err
	}
	if err := out.Chmod(st.Mode().Perm()); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		os.Chtimes(dst, time.Unix(int64(sys.Atim.Sec), int64(sys.Atim.Nsec)), st.ModTime())
	}
	return nil
}

func Prune(dir, base string, keep int, logger *log.Logger) {
	if keep <= 0 {
		return
	}
	pat := regexp.MustCompile(`^` + regexp.QuoteMeta(base) + `\.(\d{8}_\d{6})\.bak$`)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if pat.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for _, n := range names[min(keep, len(names)):] {
		if err := os.Remove(filepath.Join(dir, n)); err == nil && logger != nil {
			logger.Printf("Pruned old backup: %s", n)
		}
	}
}

func WriteThrough(path string, data []byte, logger *log.Logger) error {
	return WriteThroughWith(path, data, Options{UmaskNew: true, KeepOwner: true, Logger: logger})
}

func WriteThroughIf(path string, data []byte, refused func(real string) bool, logger *log.Logger) error {
	return writeResolved(path, data, refused, Options{UmaskNew: true, KeepOwner: true, Logger: logger})
}

func WriteThroughWith(path string, data []byte, opt Options) error {
	return writeResolved(path, data, nil, opt)
}

func writeResolved(path string, data []byte, refused func(real string) bool, opt Options) error {
	p, err := resolveIf(path, refused)
	if err != nil {
		return err
	}
	defer p.Close()
	return p.Write(data, opt)
}

func writeThrough(path string, data []byte, opt Options) error {
	opt.noFollow = true
	err := WriteAtomic(path, data, opt)
	if !errors.Is(err, os.ErrPermission) && !errors.Is(err, syscall.EROFS) && !errors.Is(err, ErrOwner) {
		return err
	}
	f, openErr := os.OpenFile(path, os.O_WRONLY|syscall.O_NOFOLLOW, 0)
	if openErr != nil {
		return err
	}
	return errors.Join(overwrite(f, data), f.Close())
}
