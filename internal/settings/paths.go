package settings

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
)

type PathEnv struct {
	SettingsPath string
	BackupDir    string
	AppDir       string
	Getenv       func(string) string
}

var pathEnvNames = map[string]string{"acme": "ACME_JSON_PATH", "log": "ACCESS_LOG_PATH", "static": "STATIC_CONFIG_PATH", "geoip": "GEOIP_DB_PATH"}

var (
	kernelDirs    = []string{"/proc", "/sys", "/dev"}
	codeDirs      = []string{"core", "templates", "static", "agent", "scripts", "tests", ".git"}
	ownStateNames = []string{"manager.yml", ".secret_key", ".otp_key", "notifications.yml", "agents.yml", "templates.yml", "dashboard.yml",
		"manager.json", "notifications.json", "agents.json", "templates.json", "dashboard.json"}
	ownStateSubdir = []string{"cache", "geoip"}
	ownStateCopies = []string{".before-json", ".corrupt-", ".tmp."}
)

func (e PathEnv) realpath(p string) string {
	if !strings.HasPrefix(p, "/") {
		p = strings.TrimSuffix(e.AppDir, "/") + "/" + p
	}
	return pypath.Realpath(p)
}

func (e PathEnv) abs(p string) string {
	if !strings.HasPrefix(p, "/") {
		p = filepath.Join(e.AppDir, p)
	}
	return filepath.Clean(p)
}

func inside(real, base string) bool {
	return real == base || strings.HasPrefix(real, strings.TrimRight(base, "/")+"/")
}

func pyExt(p string) string {
	sep := strings.LastIndex(p, "/")
	dot := strings.LastIndex(p, ".")
	if dot <= sep {
		return ""
	}
	for i := sep + 1; i < dot; i++ {
		if p[i] != '.' {
			return p[dot:]
		}
	}
	return ""
}

func (e PathEnv) Realpath(p string) string { return e.realpath(p) }

func (e PathEnv) Abs(p string) string { return e.abs(p) }

func (e PathEnv) IsOwnState(p string) bool { return e.ownState(e.realpath(p)) }

func (e PathEnv) ownState(real string) bool {
	settingsAbs := e.abs(e.SettingsPath)
	base := filepath.Dir(settingsAbs)
	files := []string{e.realpath(settingsAbs)}
	for _, n := range ownStateNames {
		files = append(files, e.realpath(filepath.Join(base, n)))
	}
	for _, f := range files {
		if real == f {
			return true
		}
	}
	name := filepath.Base(real)
	if filepath.Dir(real) == e.realpath(base) {
		for _, n := range append([]string{filepath.Base(settingsAbs)}, ownStateNames...) {
			for _, c := range ownStateCopies {
				if strings.HasPrefix(name, n+c) {
					return true
				}
			}
		}
	}
	dirs := []string{}
	if e.BackupDir != "" {
		dirs = append(dirs, e.realpath(e.BackupDir))
	}
	for _, d := range ownStateSubdir {
		dirs = append(dirs, e.realpath(filepath.Join(base, d)))
	}
	for _, d := range dirs {
		if strings.HasPrefix(real, d+"/") {
			return true
		}
	}
	return false
}

func (e PathEnv) partProblem(kind, part string) *i18n.Spec {
	real := e.realpath(part)
	for _, base := range kernelDirs {
		if inside(real, base) {
			return &i18n.Spec{ID: "%(path)s is inside %(base)s", Params: []i18n.Param{{Key: "path", Value: part}, {Key: "base", Value: base}}}
		}
	}
	configDir := e.realpath(filepath.Dir(e.abs(e.SettingsPath)))
	ownDatabase := kind == "geoip" && inside(real, e.realpath(filepath.Join(filepath.Dir(e.abs(e.SettingsPath)), "geoip")))
	if (e.ownState(real) && !ownDatabase) || real == e.realpath(filepath.Join(filepath.Dir(e.abs(e.SettingsPath)), ".secret_key")) ||
		real == e.realpath(filepath.Join(filepath.Dir(e.abs(e.SettingsPath)), ".otp_key")) ||
		(filepath.Dir(real) == configDir && strings.HasPrefix(filepath.Base(real), ".")) {
		return &i18n.Spec{ID: "%(path)s is one of Traefik Manager's own files", Params: []i18n.Param{{Key: "path", Value: part}}}
	}
	appDir := e.realpath(e.AppDir)
	code := real == appDir || (filepath.Dir(real) == appDir && strings.HasSuffix(real, ".py"))
	for _, d := range codeDirs {
		code = code || inside(real, filepath.Join(appDir, d))
	}
	if code {
		return &i18n.Spec{ID: "%(path)s is part of Traefik Manager's code", Params: []i18n.Param{{Key: "path", Value: part}}}
	}
	switch kind {
	case "static":
		ext := strings.ToLower(pyExt(real))
		if ext != ".yml" && ext != ".yaml" && ext != ".toml" {
			return &i18n.Spec{ID: "%(path)s is not a .yml, .yaml or .toml file", Params: []i18n.Param{{Key: "path", Value: part}}}
		}
		if st, err := os.Stat(real); err != nil || !st.Mode().IsRegular() {
			return &i18n.Spec{ID: "%(path)s is not an existing file", Params: []i18n.Param{{Key: "path", Value: part}}}
		}
	case "acme":
		st, err := os.Stat(real)
		if !(err == nil && st.IsDir()) && !strings.HasSuffix(strings.ToLower(real), ".json") {
			return &i18n.Spec{ID: "%(path)s is not a .json file or a directory", Params: []i18n.Param{{Key: "path", Value: part}}}
		}
	default:
		if st, err := os.Stat(real); err == nil && st.IsDir() {
			return &i18n.Spec{ID: "%(path)s is a directory, not a file", Params: []i18n.Param{{Key: "path", Value: part}}}
		}
	}
	return nil
}

func (e PathEnv) trusted(kind, value string) bool {
	return value == "" || value == pyStrip(e.Getenv(pathEnvNames[kind]))
}

func SavedPathProblem(kind, value string, e PathEnv) *i18n.Spec {
	value = pyStrip(value)
	if e.trusted(kind, value) {
		return nil
	}
	var parts []string
	if kind == "acme" {
		for _, p := range strings.Split(value, ",") {
			if p = pyStrip(p); p != "" {
				parts = append(parts, p)
			}
		}
	} else {
		parts = []string{value}
	}
	for _, p := range parts {
		if spec := e.partProblem(kind, p); spec != nil {
			return spec
		}
	}
	return nil
}
