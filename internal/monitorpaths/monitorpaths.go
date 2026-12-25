package monitorpaths

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/geoip"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	headBytes  = 64 << 10
	storeBytes = 64 << 20
	maxNamed   = 256
)

var (
	fileKeys = map[string]bool{"certfile": true, "keyfile": true, "cafiles": true, "rootcas": true, "cert": true, "key": true, "ca": true, "usersfile": true}
	pemLine  = regexp.MustCompile(`(?m)^-----BEGIN [A-Z0-9 ]+-----`)
	secrets  = []string{"/run/secrets", "/run/credentials"}
	ownFiles = []string{"client_cert", "client_key", "ca_cert"}
)

type stamp struct {
	inode uint64
	mtime int64
	size  int64
}

type named struct {
	at    stamp
	files map[string]bool
}

type checked struct {
	at    stamp
	valid bool
}

type Rule struct {
	Paths   *settings.Paths
	Lookup  func(string) (string, bool)
	Configs configpaths.Env

	mu        sync.Mutex
	named     map[string]named
	databases map[string]checked
}

func New(p *settings.Paths, lookup func(string) (string, bool)) *Rule {
	r := &Rule{Paths: p, Lookup: lookup, Configs: configpaths.Env{Lookup: lookup, AppDir: p.AppDir, Cache: &configpaths.ScanCache{}}}
	p.Guard = r.Problem
	return r
}

func stampOf(path string) (stamp, bool) {
	st, err := os.Stat(path)
	if err != nil {
		return stamp{}, false
	}
	out := stamp{mtime: st.ModTime().UnixNano(), size: st.Size()}
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		out.inode = s.Ino
	}
	return out, true
}

func inside(id, path, base string) *i18n.Spec {
	return &i18n.Spec{ID: id, Params: []i18n.Param{{Key: "path", Value: path}, {Key: "base", Value: base}}}
}

func about(id, path string) *i18n.Spec {
	return &i18n.Spec{ID: id, Params: []i18n.Param{{Key: "path", Value: path}}}
}

func isFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func collect(node any, found map[string]bool, real func(string) string) {
	switch x := node.(type) {
	case *routes.Dict:
		for _, key := range x.Keys {
			value := x.M[key]
			if fileKeys[pyurl.PyLower(key)] {
				items, isList := value.([]any)
				if !isList {
					items = []any{value}
				}
				for _, item := range items {
					if s, ok := item.(string); ok && strings.HasPrefix(s, "/") && !strings.Contains(s, "\n") {
						found[real(s)] = true
					}
				}
			}
			collect(value, found, real)
		}
	case []any:
		for _, item := range x {
			collect(item, found, real)
		}
	}
}

func fileKeyPattern() *regexp.Regexp {
	names := make([]string, 0, len(fileKeys))
	for name := range fileKeys {
		names = append(names, regexp.QuoteMeta(name))
	}
	sort.Strings(names)
	return regexp.MustCompile(`(?i)\b(?:` + strings.Join(names, "|") + `)["']?\s*:((?:(?:[\s\[\-,"'>|]|#[^\n]*\n)*/[^\s"'#,\]\[{}]+)+)`)
}

var (
	textAfterKey = fileKeyPattern()
	textPath     = regexp.MustCompile(`(?:^|[\s\[\-,"'>|])(/[^\s"'#,\]\[{}]+)`)
)

func collectText(path string, found map[string]bool, real func(string) string) {
	raw, _ := fileio.ReadRegular(path, routes.MaxFileBytes)
	for _, m := range textAfterKey.FindAllSubmatch(raw, -1) {
		for _, p := range textPath.FindAllSubmatch(m[1], -1) {
			found[real(string(p[1]))] = true
		}
	}
}

func (r *Rule) namedIn(path string, env settings.PathEnv) (map[string]bool, bool) {
	path = env.Abs(path)
	at, ok := stampOf(path)
	if !ok || strings.HasSuffix(strings.ToLower(path), ".toml") {
		return nil, true
	}
	r.mu.Lock()
	hit, have := r.named[path]
	r.mu.Unlock()
	if have && hit.at == at {
		return hit.files, true
	}
	parsed, err := routes.ReadFile(path)
	if err != nil {
		return nil, false
	}
	found := map[string]bool{}
	collect(parsed.Display, found, env.Realpath)
	if parsed.ReadError || parsed.Error != nil {
		collectText(path, found, env.Realpath)
	}
	r.mu.Lock()
	if r.named == nil || len(r.named) >= maxNamed {
		r.named = map[string]named{}
	}
	r.named[path] = named{at, found}
	r.mu.Unlock()
	return found, true
}

func pythonJSON(b []byte) []byte {
	if !bytes.Contains(b, []byte("NaN")) && !bytes.Contains(b, []byte("Infinity")) {
		return b
	}
	out := make([]byte, 0, len(b))
	inString := false
	for i := 0; i < len(b); i++ {
		switch {
		case inString && b[i] == '\\' && i+1 < len(b):
			out = append(out, b[i])
			i++
		case b[i] == '"':
			inString = !inString
		case !inString && (b[i] == 'N' || b[i] == 'I' || b[i] == '-'):
			word := ""
			for _, w := range []string{"NaN", "Infinity", "-Infinity"} {
				if bytes.HasPrefix(b[i:], []byte(w)) {
					word = w
				}
			}
			if word != "" {
				out = append(out, "null"...)
				i += len(word) - 1
				continue
			}
		}
		out = append(out, b[i])
	}
	return out
}

func object(raw []byte) (map[string]json.RawMessage, bool) {
	if raw = bytes.TrimLeft(raw, " \t\r\n"); len(raw) == 0 || raw[0] != '{' {
		return nil, false
	}
	var m map[string]json.RawMessage
	return m, json.Unmarshal(raw, &m) == nil
}

func isStore(raw []byte) (store, valid bool) {
	raw = pythonJSON(raw)
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return false, false
	}
	m, ok := object(raw)
	if !ok {
		return false, true
	}
	if _, ok := object(m["Account"]); ok {
		return true, true
	}
	if c := bytes.TrimLeft(m["Certificates"], " \t\r\n"); len(c) > 0 && c[0] == '[' {
		return true, true
	}
	for _, block := range m {
		b, ok := object(block)
		if !ok {
			continue
		}
		_, account := b["Account"]
		_, certs := b["Certificates"]
		if account || certs {
			return true, true
		}
	}
	return false, true
}

func isDER(head []byte, size int64) bool {
	return len(head) > 2 && head[0] == 0x30 && (head[1] > 0x80 && head[1] < 0x85 || int64(head[1]) == size-2 && (head[2] == 0x02 || head[2] == 0x30))
}

func holdsKeys(path string) bool {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	head := make([]byte, headBytes)
	n, err := io.ReadFull(f, head)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return false
	}
	head = head[:n]
	if pemLine.Match(head) || isDER(head, st.Size()) {
		return true
	}
	text := bytes.TrimLeft(head, " \t\n\r\x0b\x0c")
	if !bytes.HasPrefix(text, []byte("{")) {
		return false
	}
	line, _, _ := bytes.Cut(text, []byte("\n"))
	if store, valid := isStore(line); valid {
		return store
	}
	rest, err := io.ReadAll(io.LimitReader(f, storeBytes))
	if err != nil {
		return false
	}
	store, _ := isStore(append(head, rest...))
	return store
}

func (r *Rule) isDatabase(path string) bool {
	if !isFile(path) {
		return false
	}
	at, ok := stampOf(path)
	if !ok {
		return false
	}
	r.mu.Lock()
	hit, have := r.databases[path]
	r.mu.Unlock()
	if have && hit.at == at {
		return hit.valid
	}
	valid := geoip.Check(path) == nil
	r.mu.Lock()
	if r.databases == nil || len(r.databases) >= maxNamed {
		r.databases = map[string]checked{}
	}
	r.databases[path] = checked{at, valid}
	r.mu.Unlock()
	return valid
}

func namedLikeALog(real, base string) bool {
	names := []string{filepath.Base(real)}
	if filepath.Dir(real) != base {
		names = append(names, filepath.Base(filepath.Dir(real)))
	}
	for _, name := range names {
		if name = pyurl.PyLower(name); strings.Contains(name, "log") || strings.Contains(name, "access") {
			return true
		}
	}
	return false
}

func text(s yamlrt.Map, k string) string {
	v, _ := s.Get(k)
	if !settings.Truthy(v) {
		return ""
	}
	return settings.PyStr(v)
}

func (r *Rule) getenv(k string) string { v, _ := r.Lookup(k); return v }

func (r *Rule) Problem(kind, value string, s yamlrt.Map) (*i18n.Spec, bool) {
	env := r.Paths.Env()
	part := settings.PyStrip(value)
	real := env.Realpath(part)
	if kind == "geoip" && r.isDatabase(real) {
		return nil, true
	}
	acmeEnv, set := r.Lookup("ACME_JSON_PATH")
	if !set {
		acmeEnv = "/app/acme.json"
	}
	folders, owned := map[string]bool{}, map[string]bool{}
	split := func(raw string, mayBeFolder bool) {
		for _, p := range strings.Split(raw, ",") {
			if p = settings.PyStrip(p); p == "" {
				continue
			}
			if p = env.Realpath(p); mayBeFolder && isDir(p) {
				folders[p] = true
			} else {
				owned[p] = true
			}
		}
	}
	split(text(s, "acme_json_path"), true)
	split(acmeEnv, true)
	for _, name := range ownFiles {
		v := text(s, "crowdsec_"+name)
		if v == "" {
			v = r.getenv("CROWDSEC_" + strings.ToUpper(name))
		}
		split(v, false)
	}
	list, ok := configpaths.Current(r.Configs)
	if !ok {
		return nil, false
	}
	static := text(s, "static_config_path")
	if static == "" {
		static = settings.PyStrip(r.getenv("STATIC_CONFIG_PATH"))
	}
	files := list.Paths
	if static != "" {
		files = append(append([]string(nil), files...), static)
	}
	for _, path := range files {
		found, ok := r.namedIn(path, env)
		if !ok {
			return nil, false
		}
		for p := range found {
			owned[p] = true
		}
	}
	if owned[real] || holdsKeys(real) {
		return about("%(path)s holds certificates or keys", part), true
	}
	etc, own, base := env.Realpath("/etc"), env.Realpath(filepath.Dir(env.Abs(env.SettingsPath))), ""
	if dir := filepath.Dir(real); folders[dir] {
		base = dir
	} else if strings.HasPrefix(real, etc+"/") {
		base = etc
	} else if kind == "log" && own != "/" && strings.HasPrefix(real, own+"/") {
		base = own
	}
	for _, dir := range secrets {
		if dir = env.Realpath(dir); kind == "log" && (real == dir || strings.HasPrefix(real, dir+"/")) {
			return inside("%(path)s is inside %(base)s", part, dir), true
		}
	}
	if base != "" && !(kind == "log" && namedLikeALog(real, base)) {
		return inside("%(path)s is inside %(base)s", part, base), true
	}
	if kind == "geoip" {
		st, err := os.Stat(real)
		empty := err != nil || (st.Mode().IsRegular() && st.Size() == 0)
		if !empty || !strings.HasSuffix(pyurl.PyLower(real), ".mmdb") {
			return about("%(path)s is not a GeoIP database", part), true
		}
	}
	return nil, true
}
