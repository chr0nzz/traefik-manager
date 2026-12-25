package gitbackup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const childDescriptors = 3

var (
	ownerOf     = func(path string, st *syscall.Stat_t) int { return int(st.Uid) }
	modeOf      = func(st os.FileInfo) os.FileMode { return st.Mode().Perm() }
	cloneOpened func()
)

const othersWrite os.FileMode = 0o022

type shared struct {
	path string
	mode os.FileMode
}

func (s *shared) Error() string {
	return fmt.Sprintf("other users can write to %s (mode %04o)", s.path, s.mode)
}

type foreign struct {
	path string
	uid  int
}

func (f *foreign) Error() string {
	return fmt.Sprintf("%s belongs to the user with the id %d, Traefik Manager runs as %d", f.path, f.uid, os.Geteuid())
}

type clone struct {
	path     string
	dir, git *os.File
}

func (c *clone) close() {
	if c != nil {
		c.dir.Close()
		c.git.Close()
	}
}

func held(f *os.File) string { return "/proc/self/fd/" + strconv.Itoa(int(f.Fd())) }

func inChild(i int) string { return "/proc/self/fd/" + strconv.Itoa(childDescriptors+i) }

func ours(f *os.File, path string) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return &os.PathError{Op: "stat", Path: path, Err: errors.ErrUnsupported}
	}
	if uid := ownerOf(path, sys); uid != os.Geteuid() {
		return &foreign{path, uid}
	}
	return nil
}

func openOwn(at *os.File, name, path string, flags int) (*os.File, error) {
	fd, err := syscall.Openat(int(at.Fd()), name, flags|syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path)
	if err := ours(f, path); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func openOwnDir(at *os.File, name, path string) (*os.File, error) {
	return openOwn(at, name, path, syscall.O_DIRECTORY)
}

func closeToOthers(dir *os.File) error {
	st, err := dir.Stat()
	if err != nil || modeOf(st)&othersWrite == 0 {
		return err
	}
	if err := dir.Chmod(modeOf(st) &^ othersWrite); err != nil && keepsModes(dir, true) {
		return err
	}
	return nil
}

func keepsModes(dir *os.File, folder bool) bool {
	var f *os.File
	var err error
	if folder {
		var name string
		if name, err = os.MkdirTemp(held(dir), ".tm-mode-*"); err != nil {
			return true
		}
		defer os.Remove(name)
		f, err = os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	} else if f, err = os.CreateTemp(held(dir), ".tm-mode-*"); err == nil {
		defer os.Remove(f.Name())
	}
	if err != nil {
		return true
	}
	defer f.Close()
	if ours(f, f.Name()) != nil {
		return true
	}
	f.Chmod(0o700)
	st, err := f.Stat()
	return err != nil || modeOf(st)&othersWrite == 0
}

func (r *Runner) onlyOurs(f, in *os.File, name string) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	mode := modeOf(st)
	if mode&othersWrite == 0 {
		return nil
	}
	if keepsModes(in, st.IsDir()) {
		return &shared{f.Name(), mode}
	}
	r.warnOnce("modes "+name, "The disk of %s does not keep file modes. The git backup only checks that the clone belongs to the user Traefik Manager runs as", r.Dir(name))
	return nil
}

func (r *Runner) openBase() (*os.File, error) {
	return os.OpenFile(r.BackupDir, os.O_RDONLY|syscall.O_DIRECTORY, 0)
}

func (r *Runner) openIn(base *os.File, name string) (*clone, error) {
	path := r.Dir(name)
	dir, err := openOwnDir(base, name, path)
	if err != nil {
		return nil, err
	}
	git, err := openOwnDir(dir, ".git", filepath.Join(path, ".git"))
	if err != nil {
		dir.Close()
		return nil, err
	}
	c := &clone{path: path, dir: dir, git: git}
	for _, folder := range []*os.File{dir, git} {
		if err := r.onlyOurs(folder, folder, name); err != nil {
			c.close()
			return nil, err
		}
	}
	for _, file := range []string{"config", "config.worktree", "commondir"} {
		f, err := openOwn(git, file, filepath.Join(path, ".git", file), 0)
		if err == nil {
			st, serr := f.Stat()
			err = serr
			if err == nil && !st.Mode().IsRegular() {
				err = &os.PathError{Op: "open", Path: f.Name(), Err: errors.New("not a regular file")}
			}
			if err == nil {
				err = r.onlyOurs(f, git, name)
			}
			f.Close()
			if err == nil {
				continue
			}
		}
		if file != "config" && errors.Is(err, os.ErrNotExist) {
			continue
		}
		c.close()
		return nil, err
	}
	if cloneOpened != nil {
		cloneOpened()
	}
	return c, nil
}

func (r *Runner) open(name string) (*clone, error) {
	base, err := r.openBase()
	if err != nil {
		return nil, err
	}
	defer base.Close()
	return r.openIn(base, name)
}

func (r *Runner) openToRead(name string) *clone {
	if !knownRepo(name) {
		return nil
	}
	c, err := r.open(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		r.warnOnce(name, "The git backup in %s is not used: %v", r.Dir(name), err)
	}
	return c
}

func (r *Runner) warnOnce(key, format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	if old, _ := r.warned.Swap(key, text); old != text {
		r.warnf("%s", text)
	}
}

func (r *Runner) makeRoom(base *os.File, name string) error {
	if dir, err := openOwnDir(base, name, r.Dir(name)); err == nil {
		defer dir.Close()
		if err := closeToOthers(dir); err != nil {
			return err
		}
		entries, err := dir.Readdirnames(-1)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := os.RemoveAll(filepath.Join(held(dir), entry)); err != nil {
				return err
			}
		}
		return nil
	}
	if err := os.RemoveAll(filepath.Join(held(base), name)); err != nil {
		return err
	}
	return syscall.Mkdirat(int(base.Fd()), name, 0o755)
}

func (r *Runner) create(ctx context.Context, name string, why error) (*clone, error) {
	refuse := func(err error) error {
		detail := strings.ReplaceAll(err.Error(), "\n", " ")
		if why != nil && !errors.Is(why, os.ErrNotExist) {
			detail = why.Error() + ", and it could not be replaced: " + detail
		}
		return fmt.Errorf("the git backup folder %s cannot be used: %s. Give the folder to the user Traefik Manager runs as, or remove it", r.Dir(name), detail)
	}
	if err := os.MkdirAll(r.BackupDir, 0o777); err != nil {
		return nil, err
	}
	base, err := r.openBase()
	if err != nil {
		return nil, err
	}
	defer base.Close()
	if err := r.makeRoom(base, name); err != nil {
		var pe *os.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return nil, refuse(err)
	}
	dir, err := openOwnDir(base, name, r.Dir(name))
	if err != nil {
		return nil, refuse(err)
	}
	defer dir.Close()
	if err := r.newRepository(ctx, dir, filepath.Join(r.Dir(name), ".git")); err != nil {
		return nil, refuse(err)
	}
	c, err := r.openIn(base, name)
	if err != nil {
		return nil, refuse(err)
	}
	if why != nil && !errors.Is(why, os.ErrNotExist) {
		r.warnf("%v. It was replaced by a new clone", why)
	}
	return c, nil
}

const newConfig = "[core]\n\trepositoryformatversion = 0\n\tfilemode = true\n\tbare = false\n\tlogallrefupdates = true\n"

func (r *Runner) newRepository(ctx context.Context, dir *os.File, path string) error {
	if err := syscall.Mkdirat(int(dir.Fd()), ".git", 0o755); err != nil {
		return err
	}
	git, err := openOwnDir(dir, ".git", path)
	if err != nil {
		return err
	}
	defer git.Close()
	for _, folder := range []string{"objects", "objects/info", "objects/pack", "refs", "refs/heads", "refs/tags"} {
		if err := os.Mkdir(filepath.Join(held(git), folder), 0o755); err != nil {
			return err
		}
	}
	branch := "master"
	if v, set, _ := r.configGet(ctx, nil, nil, "--get", "init.defaultBranch"); set && SafeBranch(v) == v {
		branch = v
	}
	for name, text := range map[string]string{"HEAD": "ref: refs/heads/" + branch + "\n", "config": newConfig} {
		f, err := os.OpenFile(filepath.Join(held(git), name), os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
		if err != nil {
			return err
		}
		_, err = io.WriteString(f, text)
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) privateConfig(c *clone) error {
	f, err := openOwn(c.git, "config", filepath.Join(c.path, ".git", "config"), 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := f.Chmod(0o600); err != nil && keepsModes(c.git, false) {
		return err
	}
	return nil
}
