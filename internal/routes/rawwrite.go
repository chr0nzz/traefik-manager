package routes

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

const (
	xOK = 1
	wOK = 2
	rOK = 4
)

func accessible(path string, mode uint32) bool {
	return syscall.Access(path, mode) == nil
}

func pyDirname(p string) string {
	i := strings.LastIndex(p, "/")
	head := p[:i+1]
	if strings.Trim(head, "/") != "" {
		head = strings.TrimRight(head, "/")
	}
	return head
}

func (r *rawRun) backupBase(path string) string {
	base := pyBasename(path)
	found := false
	count := 0
	for _, p := range r.env.Paths {
		if p == path {
			found = true
		}
		if pyBasename(p) == base {
			count++
		}
	}
	if !found || count <= 1 {
		return base
	}
	root := ""
	if r.env.ActiveDir != "" {
		root = r.realpath(r.env.ActiveDir)
	} else {
		root = r.commonDir()
	}
	if root == "" {
		return base
	}
	real := r.realpath(path)
	var rel string
	switch {
	case root == "/":
		rel = strings.TrimPrefix(real, "/")
	case strings.HasPrefix(real, root+"/"):
		rel = real[len(root)+1:]
	default:
		return base
	}
	if rel == "" || strings.HasPrefix(rel, "..") {
		return base
	}
	return strings.ReplaceAll(rel, "/", "__")
}

func (r *rawRun) commonDir() string {
	var parts [][]string
	for _, p := range r.env.Paths {
		d := pyDirname(r.realpath(p))
		if !strings.HasPrefix(d, "/") {
			stop("relative path in commonpath")
		}
		var segs []string
		for _, s := range strings.Split(d, "/") {
			if s != "" && s != "." {
				segs = append(segs, s)
			}
		}
		parts = append(parts, segs)
	}
	if len(parts) == 0 {
		return ""
	}
	common := parts[0]
	for _, segs := range parts[1:] {
		n := 0
		for n < len(common) && n < len(segs) && common[n] == segs[n] {
			n++
		}
		common = common[:n]
	}
	return "/" + strings.Join(common, "/")
}

var errChanged = errors.New("a file or folder changed while it was being saved, so nothing was written")

func (r *rawRun) checkedBases(plan *rawPlan) (bases []string, err error) {
	if err := func() (err error) {
		defer guard(&err, nil)
		bases = r.preflight(plan)
		return nil
	}(); err != nil {
		return nil, errChanged
	}
	return bases, nil
}

func (r *rawRun) preflight(plan *rawPlan) []string {
	bases := make([]string, len(plan.writes))
	for i, w := range plan.writes {
		bases[i] = r.backupBase(w.path)
		st, err := os.Lstat(w.path)
		switch {
		case err == nil:
			if !st.Mode().IsRegular() {
				stop("write target is not a regular file")
			}
			if !accessible(w.path, rOK) {
				stop("write target is not readable for its backup")
			}
		case errors.Is(err, os.ErrNotExist):
		default:
			stop("write target cannot be checked")
		}
		dir := pyDirname(w.path)
		if dir == "" || !accessible(dir, wOK|xOK) {
			stop("folder of the write target is not writable")
		}
	}
	dir := r.env.BackupDir
	if !strings.HasPrefix(dir, "/") {
		stop("backup folder form")
	}
	for {
		st, err := os.Stat(dir)
		if err == nil {
			if !st.IsDir() || !accessible(dir, wOK|xOK) {
				stop("backup folder is not writable")
			}
			return bases
		}
		if !errors.Is(err, os.ErrNotExist) {
			stop("backup folder cannot be checked")
		}
		parent := pyDirname(strings.TrimRight(dir, "/"))
		if parent == dir || parent == "" {
			stop("backup folder has no parent")
		}
		dir = parent
	}
}

func pyOSError(err error) string {
	var pe *os.PathError
	var le *os.LinkError
	var errno syscall.Errno
	path := ""
	switch {
	case errors.As(err, &pe):
		path = pe.Path
	case errors.As(err, &le):
		path = le.Old
	}
	if !errors.As(err, &errno) {
		return err.Error()
	}
	msg := errno.Error()
	if msg != "" {
		msg = strings.ToUpper(msg[:1]) + msg[1:]
	}
	if path == "" {
		return fmt.Sprintf("[Errno %d] %s", int(errno), msg)
	}
	return fmt.Sprintf("[Errno %d] %s: %s", int(errno), msg, settings.PyRepr(path))
}

func errorReason(err error) string {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno.Error()
	}
	var pe *os.PathError
	var le *os.LinkError
	switch {
	case errors.As(err, &pe):
		return pe.Err.Error()
	case errors.As(err, &le):
		return le.Err.Error()
	}
	return err.Error()
}

func (r *rawRun) backupOne(path, base string) error {
	if err := os.MkdirAll(r.env.BackupDir, 0o777); err != nil {
		return err
	}
	_, err := fileio.CreateBackupAt(path, r.env.BackupDir, base, r.env.Keep, r.env.Info, r.env.Now)
	return err
}

func (r *rawRun) backupFirst(paths, bases []string) error {
	for i, path := range paths {
		if err := r.backupOne(path, bases[i]); err != nil {
			return errors.New(pyOSError(err))
		}
	}
	return nil
}

func (r *rawRun) apply(plan *rawPlan, bases []string) error {
	was := make([][]byte, len(plan.writes))
	for i, w := range plan.writes {
		was[i], _ = os.ReadFile(w.path)
	}
	for i := range plan.writes {
		if err := r.applyOne(plan.writes[i], bases[i]); err != nil {
			for j := range plan.writes[:i] {
				r.restore(plan.writes[j].path, was[j])
			}
			return err
		}
	}
	return nil
}

func (r *rawRun) restore(path string, was []byte) {
	err := error(nil)
	if was == nil {
		err = os.Remove(path)
	} else {
		err = fileio.WriteAtomic(path, was, fileio.Options{Logger: r.env.Info})
	}
	if err != nil && r.env.Warn != nil {
		r.env.Warn.Printf("%s could not be put back after a failed save: %v", path, err)
	}
}

func (r *rawRun) applyOne(w rawWrite, base string) error {
	if w.noBackup {
		if err := fileio.WriteAtomic(w.path, w.data, fileio.Options{UmaskNew: true, Logger: r.env.Info}); err != nil {
			return errors.New(pyOSError(err))
		}
		if w.log != "" && r.env.Info != nil {
			r.env.Info.Printf("%s", w.log)
		}
		return nil
	}
	if err := os.MkdirAll(r.env.BackupDir, 0o777); err != nil {
		return errors.New(pyOSError(err))
	}
	if _, err := fileio.CreateBackupAt(w.path, r.env.BackupDir, base, r.env.Keep, r.env.Info, r.env.Now); err != nil {
		return errors.New(pyOSError(err))
	}
	if err := fileio.WriteAtomic(w.path, w.data, fileio.Options{UmaskNew: true, Logger: r.env.Info}); err != nil {
		return errors.New(pyOSError(err))
	}
	if w.log != "" && r.env.Info != nil {
		r.env.Info.Printf("%s", w.log)
	}
	return nil
}
