package agentrole

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/acmestore"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
)

type backupsArea interface {
	list(http.ResponseWriter, *call)
	create(http.ResponseWriter, *call)
	restore(http.ResponseWriter, *call)
	remove(http.ResponseWriter, *call)

	before(was *fileio.Content, name string) error
}

type storeRestorer interface {
	restoreStore(w http.ResponseWriter, c *call, path string, data []byte)
}

type backups struct {
	*App
	dir string
	now func() time.Time
}

func newBackups(a *App) backupsArea {
	return &backups{App: a, dir: filepath.Join(a.cfg.BackupDir, "backups"), now: utcNow}
}

const (
	backupTime  = "20060102_150405"
	missedShown = 10
)

func utcNow() time.Time { return time.Now().UTC() }

func (a *App) stores() []string {
	var parts []string
	for _, part := range strings.Split(a.cfg.ACMEJSONPath, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		if abs, err := filepath.Abs(part); err == nil {
			parts = append(parts, abs)
		}
	}
	return acmestore.Files(strings.Join(parts, ","), a.log)
}

func (a *App) isStore(path string) bool {
	real := pypath.Realpath(path)
	for _, store := range a.stores() {
		if store == path || pypath.Realpath(store) == real {
			return true
		}
	}
	return false
}

func splitBackupName(name string) (base string, at time.Time) {
	base = strings.TrimSuffix(name, ".bak")
	i := strings.LastIndex(base, ".")
	if i < 0 || len(base)-i != 16 {
		return base, at
	}
	at, _ = time.Parse(backupTime, base[i+1:])
	return base[:i], at
}

func backupFile(name string) bool { return plainName(name) && strings.HasSuffix(name, ".bak") }

func (s *backups) before(was *fileio.Content, name string) error {
	_, err := s.keep(was, name)
	return err
}

func (s *backups) keep(was *fileio.Content, name string) (string, error) {
	if !plainName(name) {
		return "", fmt.Errorf("unsafe backup name %q", name)
	}
	dest, err := was.BackupAt(s.dir, name, s.cfg.BackupKeepCount, s.log, s.now)
	return filepath.Base(dest), err
}

func (s *backups) copy(path string) (string, error) {
	was, err := s.readContent(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return s.keep(was, filepath.Base(path))
}

func (s *backups) list(w http.ResponseWriter, c *call) {
	s.withFiles(w, func(w http.ResponseWriter) {
		entries, err := os.ReadDir(s.dir)
		if err != nil {
			reply(w, map[string]any{"backups": []any{}})
			return
		}
		certs := map[string]bool{}
		for path, key := range acmestore.BackupKeys(s.stores()) {
			certs[key], certs[filepath.Base(path)] = true, true
		}
		type backup struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
			Date string `json:"date"`
			Kind string `json:"kind"`
		}
		var list []backup
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), ".bak") {
				continue
			}
			base, at := splitBackupName(e.Name())
			b := backup{Name: e.Name(), Kind: "routes"}
			if info, err := e.Info(); err == nil {
				if info.ModTime().After(at) {
					at = info.ModTime()
				}
				b.Size, b.Date = info.Size(), at.UTC().Format(time.RFC3339)
			}
			switch {
			case certs[base]:
				b.Kind = "certs"
			case s.cfg.StaticConfigPath != "" && base == filepath.Base(s.cfg.StaticConfigPath):
				b.Kind = "static"
			}
			list = append(list, b)
		}
		reply(w, map[string]any{"backups": list, "static_configured": s.cfg.StaticConfigPath != ""})
	})
}

func (s *backups) create(w http.ResponseWriter, c *call) {
	s.withFiles(w, func(w http.ResponseWriter) {
		names, err := s.copyAll()
		if err != nil {
			fail(w, http.StatusInternalServerError, "backup_failed", detail(err), "backup failed: "+err.Error())
			return
		}
		last := ""
		if len(names) > 0 {
			last = names[len(names)-1]
		}
		reply(w, map[string]any{"ok": true, "name": last, "count": len(names)})
	})
}

func (s *backups) copyAll() (names []string, err error) {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return nil, err
	}
	paths, err := s.configFiles()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if s.cfg.StaticConfigPath != "" {
		paths = append(paths, s.cfg.StaticConfigPath)
	}
	var missed []error
	for _, path := range paths {
		name, err := s.copy(path)
		if err != nil {
			missed = append(missed, fmt.Errorf("%s: %w", filepath.Base(path), err))
		}
		if err == nil && name != "" {
			names = append(names, name)
		}
	}
	if len(missed) > 0 {
		var list []string
		for _, err := range missed[:min(len(missed), missedShown)] {
			list = append(list, err.Error())
		}
		if len(missed) > missedShown {
			list = append(list, fmt.Sprintf("and %d more", len(missed)-missedShown))
		}
		return nil, fmt.Errorf("%d of %d files saved, not saved: %s", len(names), len(paths), strings.Join(list, "; "))
	}
	return names, nil
}

func (s *backups) restore(w http.ResponseWriter, c *call) {
	if !backupFile(c.Arg) {
		fail(w, http.StatusBadRequest, "invalid_file_name", nil, "invalid filename")
		return
	}
	from := filepath.Join(s.dir, c.Arg)
	data, err := fileio.ReadRegularNoFollow(from, acmestore.MaxStoreBytes)
	if err != nil {
		fail(w, http.StatusNotFound, "backup_unreadable", detail(err), "cannot read backup: "+err.Error())
		return
	}
	name, _ := splitBackupName(c.Arg)
	same := 0
	for path, key := range acmestore.BackupKeys(s.stores()) {
		if key == name {
			if r, ok := s.certs.(storeRestorer); ok {
				r.restoreStore(w, c, path, data)
			} else {
				notBuilt(w)
			}
			return
		}
		if filepath.Base(path) == name {
			same++
		}
	}
	if same > 1 {
		fail(w, http.StatusConflict, "acme_store_ambiguous", map[string]any{"file": name}, name+" matches more than one certificate store, so this backup cannot be restored safely")
		return
	}
	mode := os.FileMode(0o644)
	if info, err := os.Lstat(from); err == nil {
		mode = info.Mode().Perm()
	}
	s.withFiles(w, func(w http.ResponseWriter) {
		path, ok := s.restoreTo(name)
		if !ok {
			fail(w, http.StatusBadRequest, "no_config_match", map[string]any{"file": name}, "no config file matches "+name)
			return
		}
		problem := s.replace(path, name, data, mode)
		switch {
		case problem == nil:
			reply(w, map[string]any{"ok": true})
		case problem.backup:
			s.failed("backup", "pre-restore backup of %s failed: %v", path, problem.err)
			fail(w, http.StatusInternalServerError, "backup_failed_nothing_restored", detail(problem.err), "backup failed, nothing was restored: "+problem.err.Error())
		default:
			notWritten(w, problem.err, "restore_failed", "restore failed: ")
		}
	})
}

func (s *backups) restoreTo(name string) (string, bool) {
	if s.cfg.StaticConfigPath != "" && name == filepath.Base(s.cfg.StaticConfigPath) {
		return s.cfg.StaticConfigPath, true
	}
	if folder, _ := s.configFolder(); folder {
		lower := strings.ToLower(name)
		return filepath.Join(s.cfg.ConfigPath, name), yamlFile(lower) || strings.HasSuffix(lower, ".toml")
	}
	return s.cfg.ConfigPath, name == filepath.Base(s.cfg.ConfigPath)
}

func (s *backups) remove(w http.ResponseWriter, c *call) {
	if !backupFile(c.Arg) {
		fail(w, http.StatusBadRequest, "invalid_file_name", nil, "invalid filename")
		return
	}
	s.withFiles(w, func(w http.ResponseWriter) {
		if err := os.Remove(filepath.Join(s.dir, c.Arg)); err != nil {
			fail(w, http.StatusInternalServerError, "delete_failed", detail(err), "delete failed: "+err.Error())
			return
		}
		reply(w, map[string]any{"ok": true})
	})
}
