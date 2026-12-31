package backupsapi

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

const (
	badRequest     = "400 Bad Request: The browser (or proxy) sent a request that this server could not understand."
	maxRestore     = 16 << 20
	maxParsed      = 2 << 20
	restorePrefix  = "/api/restore/"
	deletePrefix   = "/api/backup/delete/"
	modifiedLayout = "2006-01-02 15:04:05"
)

var (
	stamped = regexp.MustCompile(`^(.+)\.([0-9]{8}_[0-9]{6})\.bak$`)
	v1Name  = regexp.MustCompile(`^[a-zA-Z0-9._ -]+\.(yml|yaml|json)\.[0-9]{8}_[0-9]{6}\.bak$`)
)

func pyFloat(t time.Time) string {
	s := strconv.FormatFloat(float64(t.Unix())+1e-9*float64(t.Nanosecond()), 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

func (a *API) list(c *gate.Call) (serve, bool) {
	p, ok := a.place()
	if !ok {
		return nil, false
	}
	stores, ok := a.certStores(c.Warn())
	if !ok {
		return nil, false
	}
	err := os.MkdirAll(p.dir, 0o777)
	entries, readErr := os.ReadDir(p.dir)
	if readErr != nil {
		c.Error().Printf("The backup folder cannot be read: %v", readErr)
		return fixed(failure(500, orError(err, readErr).Error())), true
	}
	acme := stores.names()
	type row struct {
		key  string
		item map[string]any
	}
	rows := []row{}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".bak") {
			continue
		}
		name = strings.ToValidUTF8(name, "\uFFFD")
		st, err := os.Stat(filepath.Join(p.dir, e.Name()))
		if err != nil {
			continue
		}
		orig, key := "", pyFloat(st.ModTime())
		if m := stamped.FindStringSubmatch(name); m != nil {
			orig, key = m[1], m[2]
		}
		kind := "routes"
		switch {
		case acme[orig]:
			kind = "certs"
		case p.static != "" && orig == configpaths.Basename(p.static):
			kind = "static"
		}
		rows = append(rows, row{key, map[string]any{"name": name, "size": st.Size(), "modified": st.ModTime().Local().Format(modifiedLayout), "kind": kind}})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].key > rows[j].key })
	out := make([]any, len(rows))
	for i, r := range rows {
		out[i] = r.item
	}
	return fixed(answer(200, out)), true
}

func orError(first, second error) error {
	if first != nil {
		return first
	}
	return second
}

func (a *API) backup(c *gate.Call, p *place, path string) (string, error) {
	return a.backupIf(c, p, path, nil)
}

func (a *API) backupIf(c *gate.Call, p *place, path string, refused func(string) bool) (string, error) {
	base := configpaths.Basename(path)
	if key, ok := p.keys[path]; ok {
		base = configpaths.Stem(key)
	}
	if err := os.MkdirAll(p.dir, 0o777); err != nil {
		return "", err
	}
	return fileio.CreateBackupIf(path, refused, p.dir, base, a.keepCount(p.settings), c.Info(), a.now)
}

type Backup struct {
	a *API
	p *place
}

func (a *API) BeforeWrite(target string) (*Backup, bool) {
	p, ok := a.place()
	if !ok || !writableDir(p.dir) {
		return nil, false
	}
	_, exists, usable := regular(target)
	if !usable || (!exists && !can(filepath.Dir(target), writeOK|execOK)) || (exists && !can(target, writeOK)) {
		return nil, false
	}
	return &Backup{a: a, p: p}, true
}

func (b *Backup) Create(c *gate.Call, target string) error {
	_, err := b.a.backup(c, b.p, target)
	return err
}

func unreadable(c *gate.Call, path string) *gate.Reply {
	if _, _, usable := regular(path); usable {
		return nil
	}
	r := failure(409, tr(c, spec("%(file)s cannot be read: %(error)s", param("file", configpaths.Basename(path)), param("error", spec("it cannot be read")))))
	return &r
}

func (a *API) create(c *gate.Call) (serve, bool) {
	p, ok := a.place()
	if !ok {
		return nil, false
	}
	for _, path := range p.list.Paths {
		if r := unreadable(c, path); r != nil {
			return fixed(*r), true
		}
	}
	return func() gate.Reply {
		names := []any{}
		for _, path := range p.list.Paths {
			dest, err := a.backup(c, p, path)
			if err != nil {
				c.Error().Print("Backup create error")
				return failure(500, err.Error())
			}
			if dest != "" {
				names = append(names, filepath.Base(dest))
			}
		}
		if len(names) == 0 {
			return failure(400, c.T().Gettext("No config files found to backup"))
		}
		plural := "Backup created (%(num)d files)"
		a.note("success", &i18n.Spec{ID: "Backup created (%(num)d file)", Plural: &plural, N: int64(len(names))})
		return answer(200, map[string]any{"success": true, "names": names, "count": int64(len(names))})
	}, true
}

func (a *API) createStatic(c *gate.Call) (serve, bool) {
	p, ok := a.place()
	if !ok {
		return nil, false
	}
	if p.static == "" {
		return fixed(failure(400, c.T().Gettext("STATIC_CONFIG_PATH not configured"))), true
	}
	if r := unreadable(c, p.static); r != nil {
		return fixed(*r), true
	}
	return func() gate.Reply {
		dest, err := a.backup(c, p, p.static)
		if err != nil {
			c.Error().Print("Static backup create error")
			return failure(500, err.Error())
		}
		if dest == "" {
			return failure(400, c.T().Gettext("Static config file not found"))
		}
		a.note("success", spec("Static config backup created"))
		return answer(200, map[string]any{"success": true, "name": filepath.Base(dest)})
	}, true
}

type found int

const (
	foundFile found = iota
	foundNone
	foundBad
	foundOutside
	foundFolder
)

func lookFor(dir, name string) (string, found) {
	if strings.ContainsAny(name, "/\x00") {
		return "", foundBad
	}
	if short, broken := strings.CutSuffix(name, "\n"); broken && v1Name.MatchString(short) {
		return filepath.Join(dir, name), foundNone
	}
	path := filepath.Join(dir, name)
	st, err := os.Lstat(path)
	switch {
	case !v1Name.MatchString(name) && (err != nil || !strings.HasSuffix(name, ".bak") || !st.Mode().IsRegular()):
		return "", foundBad
	case os.IsNotExist(err):
		return path, foundNone
	case err != nil:
		return "", foundBad
	case st.Mode()&os.ModeSymlink != 0:
		real := pypath.Realpath(path)
		if !strings.HasPrefix(real, pypath.Realpath(dir)+"/") {
			return "", foundOutside
		}
		if st, err = os.Stat(real); err != nil || !st.Mode().IsRegular() {
			return "", foundFolder
		}
		return path, foundFile
	case !st.Mode().IsRegular():
		return "", foundFolder
	}
	return path, foundFile
}

func refusedName(c *gate.Call, name string, f found) serve {
	return func() gate.Reply {
		if f == foundOutside {
			c.Warn().Printf("Path traversal attempt blocked: %s", settings.PyRepr(name))
		} else {
			c.Warn().Printf("Invalid backup filename rejected: %s", settings.PyRepr(name))
		}
		return failure(400, c.T().Gettext("Invalid file name"))
	}
}

func (a *API) remove(c *gate.Call) (serve, bool) {
	name, ok := lastSegment(c, deletePrefix)
	if !ok {
		return fixed(gate.NotFound()), true
	}
	dir := a.backupDir()
	if _, readable := a.readable(); !readable {
		return nil, false
	}
	path, f := lookFor(dir, name)
	switch f {
	case foundFolder:
		return fixed(failure(400, c.T().Gettext("Invalid file name"))), true
	case foundBad, foundOutside:
		return refusedName(c, name, f), true
	}
	return func() gate.Reply {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			c.Error().Print("Backup delete error")
			return failure(500, err.Error())
		}
		a.note("warning", spec("Backup deleted: %(file)s", param("file", name)))
		return answer(200, map[string]any{"success": true})
	}, true
}

type restorePlan struct {
	place  *place
	path   string
	target string
	store  string
	key    string
	held   heldLines
	reply  serve
}

func (a *API) planRestore(c *gate.Call) (*restorePlan, bool) {
	name, ok := lastSegment(c, restorePrefix)
	if !ok {
		return &restorePlan{reply: fixed(gate.NotFound())}, true
	}
	p, ok := a.place()
	if !ok {
		return nil, false
	}
	path, f := lookFor(p.dir, name)
	switch f {
	case foundFolder:
		return &restorePlan{reply: fixed(failure(400, c.T().Gettext("Invalid file name")))}, true
	case foundBad, foundOutside:
		return &restorePlan{reply: refusedName(c, name, f)}, true
	case foundNone:
		return &restorePlan{reply: fixed(failure(404, c.T().Gettext("Backup not found")))}, true
	}
	path = pypath.Realpath(path)
	orig := ""
	if m := stamped.FindStringSubmatch(name); m != nil {
		orig = m[1]
	}
	target, matches := "", 0
	for _, cp := range p.list.Paths {
		if orig != "" && target == "" && configpaths.Stem(p.keys[cp]) == orig {
			target = cp
		}
	}
	if target == "" && orig != "" {
		for _, cp := range p.list.Paths {
			if configpaths.Basename(cp) == orig {
				if matches == 0 {
					target = cp
				}
				matches++
			}
		}
	}
	if matches > 1 {
		return &restorePlan{reply: fixed(failure(409, tr(c, spec("%(original)s matches more than one config file, so this backup cannot be restored safely", param("original", orig)))))}, true
	}
	if target == "" && orig != "" && p.static != "" && configpaths.Basename(p.static) == orig {
		target = p.static
	}
	if target == "" && orig != "" {
		plan := &restorePlan{place: p, path: path}
		if done, ok := a.planStoreRestore(c, plan, orig); !ok || done {
			return plan, ok
		}
	}
	if target == "" || a.pathEnv().IsOwnState(target) || notConfig(target, pypath.Realpath(target)) {
		return &restorePlan{reply: fixed(failure(400, tr(c, spec("No config file matches %(filename)s", param("filename", settings.PyRepr(name))))))}, true
	}
	if st, err := os.Stat(path); err == nil && st.Size() > maxRestore {
		return &restorePlan{reply: fixed(failure(409, tr(c, spec("%(file)s is too large or too deeply nested to be edited here.", param("file", name)))))}, true
	}
	if r := unreadable(c, path); r != nil {
		return &restorePlan{reply: fixed(*r)}, true
	}
	if _, exists, usable := regular(target); !usable || exists && !can(target, writeOK) {
		return &restorePlan{reply: fixed(failure(409, tr(c, spec("%(file)s was not changed: %(error)s", param("file", configpaths.Basename(target)),
			param("error", spec("the file or the backup folder cannot be written"))))))}, true
	}
	return &restorePlan{place: p, path: path, target: target}, true
}

func (a *API) restorePrepare(c *gate.Call) bool {
	_, ok := a.planRestore(c)
	return ok
}

func (a *API) restore(c *gate.Call) (serve, bool) {
	if !a.editLock(c, "config:local") {
		return nil, false
	}
	plan, ok := a.planRestore(c)
	if !ok {
		return nil, false
	}
	for _, line := range plan.held {
		c.Warn().Print(line)
	}
	if plan.reply != nil {
		return plan.reply, true
	}
	name, _ := lastSegment(c, restorePrefix)
	if plan.store != "" {
		return func() gate.Reply { return a.restoreStore(c, plan, name) }, true
	}
	return func() gate.Reply {
		fail := func(err error) gate.Reply {
			c.Error().Print("Restore error")
			return failure(500, err.Error())
		}
		data, err := fileio.ReadRegularNoFollow(plan.path, maxRestore)
		if err != nil {
			return fail(err)
		}
		refused := func(real string) bool { return a.pathEnv().IsOwnState(real) || notConfig(plan.target, real) }
		if _, err := a.backupIf(c, plan.place, plan.target, refused); err != nil {
			return fail(err)
		}
		was := hostTexts(plan.place.list.Paths)
		live, hosts := a.keptWay(c, "")
		if err := fileio.WriteThroughIf(plan.target, data, refused, c.Info()); err != nil {
			return fail(err)
		}
		c.Info().Printf("Restored: %s \u2192 %s", name, plan.target)
		a.note("warning", spec("Backup restored: %(file)s", param("file", name)))
		body := map[string]any{"success": true}
		if problem := unusable(plan.target, data); problem != nil {
			c.Warn().Printf("The restored %s cannot be used by Traefik: %s", configpaths.Basename(plan.target), i18n.Render(problem, i18n.Null))
			a.note("warning", problem)
			body["warning"] = tr(c, problem)
		}
		for _, note := range routes.WayAfterRestore(c.Request().Context(), c.T(), was, hostTexts(plan.place.list.Paths), live, hosts) {
			addWarning(body, note)
		}
		return answer(200, body)
	}, true
}

func notConfig(path, real string) bool {
	switch strings.ToLower(filepath.Ext(real)) {
	case ".yml", ".yaml", ".toml":
		return false
	}
	return filepath.Base(real) != filepath.Base(path)
}

func unusable(path string, data []byte) *i18n.Spec {
	low := strings.ToLower(path)
	if len(data) > maxParsed || (!strings.HasSuffix(low, ".yml") && !strings.HasSuffix(low, ".yaml")) {
		return nil
	}
	d, err := yamlrt.Parse(data)
	if err != nil {
		return spec("Invalid YAML: %(error)s", param("error", configpaths.Basename(path)+": "+err.Error()))
	}
	if d.Root != nil && d.Root.Kind != yaml.MappingNode && d.Root.Tag != "!!null" {
		return spec("The file is not a map of sections, so nothing in it is shown")
	}
	return nil
}
