package settings

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const maxRefusedLogs = 100

var pathFields = map[string]struct{ field, def string }{
	"acme":   {"acme_json_path", "/app/acme.json"},
	"log":    {"access_log_path", "/app/logs/access.log"},
	"static": {"static_config_path", ""},
	"geoip":  {"geoip_db_path", ""},
}

type Paths struct {
	Store  *Store
	AppDir string
	Guard  func(kind, value string, s yamlrt.Map) (*i18n.Spec, bool)

	mu     sync.Mutex
	logged map[[2]string]bool
}

func (p *Paths) Env() PathEnv {
	backup, set := p.Store.lookup("BACKUP_DIR")
	if !set {
		backup = "/app/backups"
	}
	return PathEnv{SettingsPath: p.Store.Path, BackupDir: backup, AppDir: p.AppDir, Getenv: p.Store.getenv}
}

func (p *Paths) Problem(kind, value string, s yamlrt.Map) (*i18n.Spec, bool) {
	value = pyStrip(value)
	e := p.Env()
	if spec := SavedPathProblem(kind, value, e); spec != nil || e.trusted(kind, value) || (kind != "log" && kind != "geoip") {
		return spec, true
	}
	if p.Guard == nil {
		return nil, false
	}
	return p.Guard(kind, value, s)
}

func (p *Paths) Configured(kind string, s yamlrt.Map, warn *log.Logger) (string, *i18n.Spec, bool) {
	f := pathFields[kind]
	saved := ""
	if raw, _ := s.Get(f.field); raw != nil {
		saved = pyStrip(pyStr(raw))
	}
	spec, ok := p.Problem(kind, saved, s)
	if !ok {
		return "", nil, false
	}
	if spec != nil {
		p.logRefused(kind, f.field, saved, spec, warn)
		return "", spec, true
	}
	if saved != "" {
		return saved, nil, true
	}
	path, set := p.Store.lookup(pathEnvNames[kind])
	if !set {
		path = f.def
	}
	return path, nil, true
}

func (p *Paths) FromEnv(kind string) string { return p.Store.getenv(pathEnvNames[kind]) }

func (p *Paths) logRefused(kind, field, saved string, spec *i18n.Spec, warn *log.Logger) {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := [2]string{kind, saved}
	if p.logged[key] || len(p.logged) >= maxRefusedLogs || warn == nil {
		return
	}
	if p.logged == nil {
		p.logged = map[[2]string]bool{}
	}
	p.logged[key] = true
	warn.Printf("Ignoring %s from %s: %s", field, filepath.Base(p.Store.Path), i18n.Render(spec, i18n.Null))
}

type Reader struct {
	env     PathEnv
	allowed []string
	exact   map[string]bool
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func (p *Paths) Reader(configPaths []string, saved ...string) *Reader {
	e := p.Env()
	r := &Reader{env: e, exact: map[string]bool{}}
	parent := func(path string) string { return filepath.Dir(e.abs(path)) + "/" }
	r.allowed = append(r.allowed, e.abs(e.BackupDir)+"/", parent(e.SettingsPath))
	for _, c := range configPaths {
		r.allowed = append(r.allowed, parent(c))
	}
	if static := pyStrip(e.Getenv("STATIC_CONFIG_PATH")); static != "" {
		r.allowed = append(r.allowed, parent(static))
	}
	add := func(part string, trusted bool) {
		if part = pyStrip(part); part == "" {
			return
		}
		real := e.realpath(part)
		dir := isDir(real)
		if !trusted && !dir {
			r.exact[real] = true
			return
		}
		base := real
		if !dir {
			base = filepath.Dir(real)
		}
		if base != "/" {
			r.allowed = append(r.allowed, base+"/")
		} else {
			r.exact[real] = true
		}
	}
	for _, name := range []string{"STATIC_CONFIG_PATH", "ACCESS_LOG_PATH", "ACME_JSON_PATH", "PLUGINS_DIR"} {
		for _, part := range strings.Split(e.Getenv(name), ",") {
			add(part, true)
		}
	}
	for _, group := range saved {
		for _, part := range strings.Split(group, ",") {
			add(part, false)
		}
	}
	return r
}

func (r *Reader) Resolve(path string, warn *log.Logger) string {
	if path == "" {
		return ""
	}
	real := r.env.realpath(path)
	if r.exact[real] {
		return real
	}
	for _, prefix := range r.allowed {
		if strings.HasPrefix(real, prefix) {
			return real
		}
	}
	if warn != nil {
		warn.Printf("Blocked read of unsafe path: %s", pyRepr(path))
	}
	return ""
}

func (p *Paths) BackupFolder() string {
	e := p.Env()
	return e.abs(e.BackupDir)
}
