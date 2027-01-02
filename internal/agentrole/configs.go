package agentrole

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/agenterrors"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
	"github.com/chr0nzz/traefik-manager/internal/routes"
)

type configsArea interface {
	read(http.ResponseWriter, *call)
	write(http.ResponseWriter, *call)
}

type configs struct{ *App }

func newConfigs(a *App) configsArea { return &configs{a} }

const (
	maxConfigFile = routes.MaxFileBytes
	writeAttempts = 3
)

var (
	errOtherFile   = errors.New("it is a link to a file that is not a config file")
	errNoTarget    = errors.New("it is a link to a file that does not exist")
	errKeepsMoving = errors.New("the file changed on disk during the save, nothing was written")
)

const linkOwnerCode = "link_owner"

type linkOwnerError struct {
	file, link string
	uid        int
}

func (e *linkOwnerError) params() map[string]any {
	return map[string]any{"file": e.file, "link": e.link, "uid": e.uid}
}

func (e *linkOwnerError) Error() string {
	return agenterrors.Render(linkOwnerCode, e.params(), i18n.Null)
}

func (e *linkOwnerError) Refused() (string, map[string]any) { return linkOwnerCode, e.params() }

var linkOwner = func(l fileio.Link) int { return l.UID }

func yamlFile(name string) bool {
	return strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml")
}

func plainName(name string) bool {
	return name != "" && name != "." && !strings.Contains(name, "..") && !strings.ContainsAny(name, "/\\\x00")
}

func (a *App) ownFile(real string) bool {
	base := pypath.Realpath(a.cfg.BackupDir)
	rest, inside := strings.CutPrefix(real, strings.TrimSuffix(base, "/")+"/")
	if !inside {
		return false
	}
	for _, name := range []string{"backups/", "git-repo/", keyFile, ".git", ".acme"} {
		if strings.HasPrefix(rest, name) {
			return true
		}
	}
	return false
}

func under(folder, real string) bool {
	return strings.HasPrefix(real, strings.TrimSuffix(folder, "/")+"/")
}

func (a *App) checkLinks(path string, p *fileio.Place) error {
	if len(p.Links) == 0 {
		return nil
	}
	ext := strings.ToLower(filepath.Ext(p.Real))
	if ext != ".yml" && ext != ".yaml" && (ext == "" || ext != strings.ToLower(filepath.Ext(path))) || a.ownFile(p.Real) {
		return errOtherFile
	}
	if under(p.Folder, p.Real) {
		return nil
	}
	for _, link := range p.Links {
		if uid := linkOwner(link); uid != 0 && uid != os.Geteuid() {
			return &linkOwnerError{filepath.Base(path), link.Path, uid}
		}
	}
	return nil
}

func (a *App) open(path string) (*fileio.Place, error) {
	p, err := fileio.Resolve(path)
	linked := len(p.Links) > 0
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		if linked && errors.Is(err, fs.ErrNotExist) {
			err = errNoTarget
		}
	} else {
		err = a.checkLinks(path, p)
		if err == nil && a.isStore(p.Real) {
			err = errOtherFile
		}
		if err == nil && linked && !p.Exists {
			err = errNoTarget
		}
	}
	a.noteLink(path, linked, err)
	if err != nil {
		p.Close()
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	return p, nil
}

func (a *App) noteLink(path string, linked bool, err error) {
	a.linksMu.Lock()
	defer a.linksMu.Unlock()
	if err == nil || !linked {
		delete(a.links, path)
		return
	}
	if reason := err.Error(); a.links[path] != reason {
		a.links[path] = reason
		a.failed("storage", "%s is not used: %s", path, reason)
	}
}

func read(path string, p *fileio.Place) (*fileio.Content, error) {
	c, err := p.Read(maxConfigFile)
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return nil, &fs.PathError{Op: pe.Op, Path: path, Err: pe.Err}
	}
	if err != nil {
		return nil, &fs.PathError{Op: "read", Path: path, Err: err}
	}
	return c, nil
}

func (a *App) readContent(path string) (*fileio.Content, error) {
	p, err := a.open(path)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	return read(path, p)
}

func (a *App) readFile(path string) ([]byte, error) {
	c, err := a.readContent(path)
	if err != nil {
		return nil, err
	}
	return c.Data, nil
}

func (a *App) put(p *fileio.Place, data []byte, mode os.FileMode) error {
	was, readErr := p.Read(maxConfigFile)
	opt := fileio.Options{KeepOwner: true, Locked: true, NewTimes: true, NewMode: mode, Logger: a.log}
	err := p.Write(data, opt)
	if err != nil && readErr == nil {
		if now, err := p.Read(maxConfigFile); err != nil || !bytes.Equal(now.Data, was.Data) {
			p.Write(was.Data, opt)
		}
	}
	return err
}

type notSaved struct {
	backup bool
	err    error
}

func sameContent(a, b *fileio.Content) bool {
	return (a == nil) == (b == nil) && (a == nil || bytes.Equal(a.Data, b.Data))
}

func (a *App) replace(path, name string, data []byte, mode os.FileMode) *notSaved {
	p, err := a.open(path)
	if err != nil {
		return &notSaved{err: err}
	}
	defer p.Close()
	return a.replaceAt(p, path, name, data, mode)
}

func (a *App) replaceAt(p *fileio.Place, path, name string, data []byte, mode os.FileMode) *notSaved {
	if len(data) > maxConfigFile {
		return &notSaved{err: fileio.ErrTooLarge}
	}
	for range writeAttempts {
		was, err := read(path, p)
		if err == nil {
			err = a.backups.before(was, name)
		} else if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		if err != nil {
			return &notSaved{backup: true, err: err}
		}
		if now, _ := read(path, p); !sameContent(was, now) {
			continue
		}
		if err := a.put(p, data, mode); err != nil {
			return &notSaved{err: err}
		}
		return nil
	}
	return &notSaved{err: errKeepsMoving}
}

func (a *App) configFolder() (folder bool, err error) {
	info, err := os.Stat(a.cfg.ConfigPath)
	return err == nil && info.IsDir(), err
}

func (a *App) configFiles() ([]string, error) {
	folder, err := a.configFolder()
	if err != nil {
		return nil, err
	}
	if !folder {
		return []string{a.cfg.ConfigPath}, nil
	}
	entries, err := os.ReadDir(a.cfg.ConfigPath)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		path := filepath.Join(a.cfg.ConfigPath, e.Name())
		if !yamlFile(e.Name()) || e.IsDir() {
			continue
		}
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			continue
		}
		out = append(out, path)
	}
	return out, nil
}

func (a *App) refuseOtherFile(w http.ResponseWriter, missing error) {
	if missing != nil {
		fail(w, http.StatusNotFound, "config_path_not_found", nil, "config path not found")
		return
	}
	base := filepath.Base(a.cfg.ConfigPath)
	fail(w, http.StatusConflict, "single_config_file", map[string]any{"file": base}, "this agent manages only "+base+", no other file can be used")
}

type configFile struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

func unreadable(name string, err error) map[string]any {
	var owner *linkOwnerError
	if errors.As(err, &owner) {
		return map[string]any{"name": name, "code": linkOwnerCode, "error": owner.Error(), "params": owner.params()}
	}
	return map[string]any{"name": name, "code": "file_unreadable", "error": fmt.Sprintf("could not read %s: %v", name, err),
		"params": map[string]any{"file": name, "detail": err.Error()}}
}

func (s *configs) read(w http.ResponseWriter, c *call) {
	s.withFiles(w, func(w http.ResponseWriter) {
		folder, err := s.configFolder()
		if err != nil {
			fail(w, http.StatusNotFound, "config_path_not_found", nil, "config path not found")
			return
		}
		paths, err := s.configFiles()
		if err != nil {
			fail(w, http.StatusInternalServerError, "config_dir_unreadable", nil, "cannot read config dir")
			return
		}
		files, missed := []configFile{}, []any{}
		for _, path := range paths {
			name := filepath.Base(path)
			data, err := s.readFile(path)
			switch {
			case err == nil:
				files = append(files, configFile{name, string(data)})
			case !folder:
				fail(w, http.StatusInternalServerError, "config_file_unreadable", nil, "cannot read config file")
				return
			default:
				s.debugf("config file %s cannot be read: %v", path, err)
				missed = append(missed, unreadable(name, err))
			}
		}
		out := map[string]any{"files": files, "single": !folder}
		if len(missed) > 0 {
			out["unreadable"] = missed
		}
		reply(w, out)
	})
}

func (s *configs) write(w http.ResponseWriter, c *call) {
	var body configFile
	if err := readJSON(c, &body); err != nil {
		fail(w, http.StatusBadRequest, "invalid_body", nil, "invalid request body")
		return
	}
	if s.save(w, body) {
		s.git.changed("config save")
	}
}

func (s *configs) save(w http.ResponseWriter, body configFile) (saved bool) {
	s.withFiles(w, func(w http.ResponseWriter) { saved = s.saveLocked(w, body) })
	return saved
}

func (s *configs) saveLocked(w http.ResponseWriter, body configFile) bool {
	path := s.cfg.ConfigPath
	folder, missing := s.configFolder()
	switch {
	case folder && (!plainName(body.Name) || !yamlFile(body.Name)):
		fail(w, http.StatusBadRequest, "invalid_file_name", nil, "invalid file name")
		return false
	case folder:
		path = filepath.Join(path, body.Name)
	case body.Name != filepath.Base(path):
		s.refuseOtherFile(w, missing)
		return false
	}
	return s.saved(w, path, body.Content)
}

func (a *App) saved(w http.ResponseWriter, path, content string) bool {
	return a.savedWith(w, path, content, "")
}

func (a *App) savedWith(w http.ResponseWriter, path, content, warning string) bool {
	problem := a.replace(path, filepath.Base(path), []byte(content), 0o644)
	switch {
	case problem == nil:
		done := map[string]any{"ok": true}
		if warning != "" {
			routes.AddWarning(done, warning)
		}
		reply(w, done)
		return true
	case problem.backup:
		a.failed("backup", "pre-write backup of %s failed: %v", path, problem.err)
		fail(w, http.StatusInternalServerError, "backup_failed_nothing_written", detail(problem.err), "backup failed, nothing was written: "+problem.err.Error())
	default:
		notWritten(w, problem.err, "write_failed", "write failed: ")
	}
	return false
}

func notWritten(w http.ResponseWriter, err error, code, text string) {
	var owner *linkOwnerError
	if errors.As(err, &owner) {
		fail(w, http.StatusConflict, linkOwnerCode, owner.params(), owner.Error())
		return
	}
	fail(w, statusOf(err), code, detail(err), text+err.Error())
}

func statusOf(err error) int {
	if errors.Is(err, fileio.ErrTooLarge) {
		return http.StatusRequestEntityTooLarge
	}
	if errors.Is(err, errOtherFile) || errors.Is(err, errNoTarget) || errors.Is(err, errKeepsMoving) {
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}
