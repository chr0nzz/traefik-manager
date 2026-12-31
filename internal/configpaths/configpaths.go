package configpaths

import (
	"os"
	"strings"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/settings"
)

const defaultPath = "/app/config/dynamic.yml"

const scanTTL = 2 * time.Second

type Env struct {
	Lookup func(string) (string, bool)
	AppDir string
	Cache  *ScanCache
	Fresh  bool
}

type ScanCache struct {
	Now   func() time.Time
	mu    sync.Mutex
	dir   string
	mtime int64
	at    time.Time
	found []string
	ok    bool
}

func (c *ScanCache) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func dirMtime(dir string) int64 {
	st, err := os.Stat(dir)
	if err != nil {
		return 0
	}
	return st.ModTime().UnixNano()
}

func (c *ScanCache) scan(dir string, pe settings.PathEnv, fresh bool) ([]string, bool) {
	if c == nil {
		return scan(dir, pe)
	}
	mtime := dirMtime(dir)
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if !fresh && c.dir == dir && c.mtime == mtime && now.Sub(c.at) < scanTTL {
		return append([]string(nil), c.found...), c.ok
	}
	found, ok := scan(dir, pe)
	c.dir, c.mtime, c.at, c.found, c.ok = dir, mtime, now, found, ok
	return append([]string(nil), found...), ok
}

type List struct {
	Paths  []string
	Dir    string
	DirSet bool
}

func (e Env) get(k string) string {
	v, _ := e.Lookup(k)
	return v
}

func SettingsPath(lookup func(string) (string, bool)) string {
	if p, _ := lookup("SETTINGS_PATH"); p != "" {
		return p
	}
	return settings.DefaultPath()
}

func (e Env) pathEnv() settings.PathEnv {
	backup, ok := e.Lookup("BACKUP_DIR")
	if !ok {
		backup = "/app/backups"
	}
	return settings.PathEnv{SettingsPath: SettingsPath(e.Lookup), BackupDir: backup, AppDir: e.AppDir, Getenv: e.get}
}

func Current(e Env) (List, bool) {
	if dir := settings.PyStrip(e.get("CONFIG_DIR")); dir != "" {
		found, whole := e.Cache.scan(dir, e.pathEnv(), e.Fresh)
		if len(found) == 0 {
			found = []string{join(dir, "dynamic.yml")}
		}
		return List{Paths: found, Dir: dir, DirSet: true}, whole
	}
	var paths []string
	for _, p := range strings.Split(settings.PyStrip(e.get("CONFIG_PATHS")), ",") {
		if p = settings.PyStrip(p); p != "" {
			paths = append(paths, p)
		}
	}
	if len(paths) > 0 {
		return List{Paths: paths}, true
	}
	p, ok := e.Lookup("CONFIG_PATH")
	if !ok {
		p = defaultPath
	}
	return List{Paths: []string{p}}, true
}

func Basename(p string) string { return p[strings.LastIndex(p, "/")+1:] }

func join(dir, name string) string {
	if strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}
