package routes

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

var largeStops = map[string]bool{"request memory budget": true, "raw checks too large": true, "too deep": true, "too many values": true,
	"restored templates too large": true, "restore too large": true, "file too large": true}

func yamlName(path string) bool {
	return strings.HasSuffix(path, ".yml") || strings.HasSuffix(path, ".yaml")
}

func (e *RawEnv) forEditor() *RawEnv {
	env := *e
	env.limit = orNew(e.Budget).Left()
	env.refusals = map[string]refusal{}
	if env.Realpath == nil {
		env.Realpath = pypath.Realpath
	}
	if env.ActiveDir != "" {
		env.ActiveDir = absolute(env.ActiveDir)
	}
	env.BackupDir = absolute(env.BackupDir)
	env.Paths = nil
	for i, path := range e.Paths {
		path = absolute(path)
		if i == 0 {
			env.first = path
		}
		code, real := "", env.Realpath(path)
		params := map[string]any{"file": pyBasename(path)}
		switch {
		case !yamlName(path) || real != path && e.OwnState != nil && e.OwnState(real):
			code = "raw_file_type"
		case e.Store != nil && (e.Store(path) || e.Store(real)):
			code = "raw_file_store"
		default:
			if name, own := e.linkRefused(path); name != "" {
				code, params = name, own
			}
		}
		if code != "" {
			env.refusals[path] = refusal{status: 409, code: code, params: params}
			continue
		}
		env.Paths = append(env.Paths, path)
	}
	return &env
}

type refusing interface {
	Refused() (code string, params map[string]any)
}

func (e *RawEnv) linkRefused(path string) (string, map[string]any) {
	if e.Open == nil {
		return "", nil
	}
	p, err := e.open(path)
	p.Close()
	var ref refusing
	if errors.As(err, &ref) {
		return ref.Refused()
	}
	return "", nil
}

var errOwnFile = errors.New("the file belongs to Traefik Manager")

func (e *RawEnv) open(path string) (*fileio.Place, error) {
	if e.Open != nil {
		return e.Open(path)
	}
	p, err := fileio.Resolve(path)
	if err != nil {
		return nil, err
	}
	if len(p.Links) > 0 && e.OwnState != nil && e.OwnState(p.Real) || e.Store != nil && e.Store(p.Real) {
		p.Close()
		return nil, &os.PathError{Op: "open", Path: path, Err: errOwnFile}
	}
	return p, nil
}

func absolute(p string) string {
	if strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") {
		return p
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

func (e *RawEnv) fresh() *RawEnv {
	env := *e
	env.Budget = NewBudgetOf(e.limit)
	return &env
}

func (r *rawRun) listed(cf string) []string {
	asked, clash := r.askedFile(cf)
	if clash {
		panic(refusal{status: 409, code: "raw_file_unlisted", params: map[string]any{"file": pyBasename(settings.PyStrip(cf))}})
	}
	if cf = asked; cf == "" {
		return r.env.Paths
	}
	if r.env.found.asked && len(r.env.found.files) > 0 {
		return r.env.found.files
	}
	s := settings.PyStrip(cf)
	for path, ref := range r.env.refusals {
		if s == path || s == pyBasename(path) {
			panic(ref)
		}
	}
	if !r.env.found.asked {
		r.env.found.files, r.env.found.asked = r.filesNamed(cf), true
	}
	if len(r.env.found.files) == 0 {
		panic(refusal{status: 409, code: "raw_file_unlisted", params: map[string]any{"file": pyBasename(s)}})
	}
	return r.env.found.files
}

func (r *rawRun) notAStore(f *rawFile) {
	for _, k := range f.data.Keys {
		if d, ok := f.data.M[k].(*Dict); ok && (d.Has("Certificates") || d.Has("Account")) {
			refuse("raw_file_store", map[string]any{"file": pyBasename(f.path)})
		}
	}
}

func (e *RawEnv) attempt(plain, text func(r *rawRun)) *RawReply {
	ref, why := caught(func() { plain(newRawRun(e.fresh())) })
	if why != "" {
		var r *rawRun
		ref, why = caught(func() { r = newTextRun(e.fresh()); text(r) })
		switch {
		case why == "":
		case largeStops[why]:
			ref = &refusal{status: 409, code: "raw_too_large", params: map[string]any{"file": r.where["file"]}}
		default:
			ref = &refusal{status: 409, code: "raw_unsafe", params: r.where}
		}
	}
	if ref != nil {
		return e.refused(*ref)
	}
	return nil
}

func RawGet(env *RawEnv, routeID string) (reply *RawReply) {
	env = env.forEditor()
	env.found = &foundTarget{}
	env.Protocol = RouteType(env.Protocol)
	if ref := env.attempt(func(r *rawRun) { reply = r.view(routeID) }, func(r *rawRun) { reply = r.getText(routeID) }); ref != nil {
		if ref.Code == "raw_file_unlisted" {
			return env.notFound(map[string]any{"error": env.T.Gettext("Route not found")})
		}
		return ref
	}
	return reply
}

func RawSave(env *RawEnv, routeID string, in RawSaveInput) *RawSaveResult {
	env = env.forEditor()
	env.found = &foundTarget{}
	env.Protocol = RouteType(in.Protocol)
	if in.File != "" {
		env.File = in.File
	}
	if len(in.Content) > MaxFileBytes {
		return &RawSaveResult{Reply: env.refused(refusal{status: 409, code: "raw_text_large"})}
	}
	res := &RawSaveResult{}
	if ref := env.attempt(func(r *rawRun) { res.Reply, res.commit = rawSave(r, routeID, in); res.plan = r.plan },
		func(r *rawRun) { res.Reply, res.commit = r.saveText(routeID, in); res.plan = r.plan }); ref != nil {
		return &RawSaveResult{Reply: ref}
	}
	return res
}
