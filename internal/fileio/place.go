package fileio

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	maxLinks = 40
	folderIs = unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC
)

type Link struct {
	Path string
	UID  int
}

type Place struct {
	Folder string
	Real   string
	Links  []Link
	Exists bool

	dir *os.File
}

type Content struct {
	Data []byte
	Info os.FileInfo
}

type walker struct {
	dirs  []*os.File
	names []string
	links []Link
}

func (w *walker) path(name string) string {
	return "/" + strings.Join(append(append([]string{}, w.names...), name), "/")
}

func (w *walker) top() *os.File { return w.dirs[len(w.dirs)-1] }

func (w *walker) up() {
	if len(w.dirs) > 1 {
		w.top().Close()
		w.dirs, w.names = w.dirs[:len(w.dirs)-1], w.names[:len(w.names)-1]
	}
}

func (w *walker) close() {
	for _, d := range w.dirs {
		d.Close()
	}
	w.dirs = nil
}

func linkTarget(fd int) (string, error) {
	for size := 256; ; size *= 2 {
		buf := make([]byte, size)
		n, err := unix.Readlinkat(fd, "", buf)
		if err != nil || n < size {
			return string(buf[:max(n, 0)]), err
		}
	}
}

func partsOf(path string) []string {
	return slices.DeleteFunc(strings.Split(path, "/"), func(s string) bool { return s == "" || s == "." })
}

func (w *walker) walk(path string, whole bool) (last string, exists bool, err error) {
	parts, followed := partsOf(path), 0
	for len(parts) > 0 {
		name := parts[0]
		parts = parts[1:]
		if name == ".." {
			w.up()
			continue
		}
		more := whole || len(parts) > 0
		fd, err := unix.Openat(int(w.top().Fd()), name, folderIs, 0)
		if err != nil {
			if !more && errors.Is(err, unix.ENOENT) {
				return name, false, nil
			}
			return "", false, &os.PathError{Op: "open", Path: w.path(name), Err: err}
		}
		f := os.NewFile(uintptr(fd), w.path(name))
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			f.Close()
			return "", false, &os.PathError{Op: "stat", Path: w.path(name), Err: err}
		}
		switch st.Mode & unix.S_IFMT {
		case unix.S_IFLNK:
			w.links = append(w.links, Link{w.path(name), int(st.Uid)})
			target, err := linkTarget(fd)
			f.Close()
			if followed++; err == nil && followed > maxLinks {
				err = unix.ELOOP
			}
			if err != nil {
				return "", false, &os.PathError{Op: "open", Path: w.path(name), Err: err}
			}
			if strings.HasPrefix(target, "/") {
				for len(w.dirs) > 1 {
					w.up()
				}
			}
			parts = append(partsOf(target), parts...)
		case unix.S_IFDIR:
			if !more {
				f.Close()
				return name, true, nil
			}
			w.dirs, w.names = append(w.dirs, f), append(w.names, name)
		default:
			f.Close()
			if more {
				return "", false, &os.PathError{Op: "open", Path: w.path(name), Err: unix.ENOTDIR}
			}
			return name, true, nil
		}
	}
	if whole {
		return "", true, nil
	}
	return "", false, &os.PathError{Op: "open", Path: path, Err: unix.EISDIR}
}

func Resolve(path string) (*Place, error) {
	p := &Place{}
	if !strings.HasPrefix(path, "/") {
		wd, err := os.Getwd()
		if err != nil {
			return p, err
		}
		path = wd + "/" + path
	}
	root, err := os.OpenFile("/", folderIs|unix.O_DIRECTORY, 0)
	if err != nil {
		return p, err
	}
	w := &walker{dirs: []*os.File{root}}
	defer w.close()
	folder, name := filepath.Split(path)
	if _, _, err := w.walk(folder, true); err != nil {
		return p, err
	}
	p.Folder = "/" + strings.Join(w.names, "/")
	w.links = nil
	last, exists, err := w.walk(name, false)
	p.Links = w.links
	if err != nil {
		return p, err
	}
	p.Real, p.Exists = w.path(last), exists
	p.dir, w.dirs = w.top(), w.dirs[:len(w.dirs)-1]
	return p, nil
}

func (p *Place) Close() {
	if p != nil && p.dir != nil {
		p.dir.Close()
	}
}

func (p *Place) at() string {
	return "/proc/self/fd/" + strconv.Itoa(int(p.dir.Fd())) + "/" + filepath.Base(p.Real)
}

func (p *Place) named(err error) error {
	show := func(s string) string {
		if rest, ok := strings.CutPrefix(s, p.at()); ok {
			return p.Real + rest
		}
		return s
	}
	var pe *os.PathError
	var le *os.LinkError
	switch {
	case errors.As(err, &pe):
		return &os.PathError{Op: pe.Op, Path: show(pe.Path), Err: pe.Err}
	case errors.As(err, &le):
		return &os.LinkError{Op: le.Op, Old: show(le.Old), New: show(le.New), Err: le.Err}
	}
	return err
}

func (p *Place) Read(max int64) (*Content, error) {
	f, info, err := openRegular(p.at(), syscall.O_NOFOLLOW)
	if err != nil {
		return nil, p.named(err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, p.named(err)
	}
	if int64(len(b)) > max {
		return nil, ErrTooLarge
	}
	return &Content{b, info}, nil
}

func (p *Place) Write(data []byte, opt Options) error {
	opt.shown = p.Real
	return p.named(writeThrough(p.at(), data, opt))
}

func (p *Place) WriteAtomic(data []byte, opt Options) error {
	opt.shown, opt.noFollow = p.Real, true
	return p.named(WriteAtomic(p.at(), data, opt))
}
