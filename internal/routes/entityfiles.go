package routes

import (
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/agenterrors"
	"go.yaml.in/yaml/v3"
)

const (
	manyDocuments = "it holds more than one document"
	notReadable   = "it could not be read"
	namesShown    = 5
)

func syntaxError(src string) string {
	dec := yaml.NewDecoder(strings.NewReader(src))
	for range 2 {
		var n yaml.Node
		if err := dec.Decode(&n); err != nil && !errors.Is(err, io.EOF) {
			return strings.TrimPrefix(err.Error(), "yaml: ")
		}
	}
	return manyDocuments
}

func catchBroken(found func(problem string)) {
	r := recover()
	if r == nil {
		return
	}
	if b, ok := r.(bail); ok && b.broken != "" {
		found(b.broken)
		return
	}
	panic(r)
}

func (er *editRun) listed(path string) (f *rawFile) {
	defer catchBroken(func(problem string) {
		f = &rawFile{path: path, exists: true, raises: true, problem: problem}
		er.r.files[path] = f
	})
	if ref, bad := er.r.env.refusals[path]; bad {
		return &rawFile{path: path, exists: true, raises: true, refused: &ref, data: NewDict()}
	}
	f = er.r.load(path)
	if f.refused != nil {
		f.raises = true
		return f
	}
	if f.raises && f.problem == "" {
		f.problem = notReadable
	}
	return f
}

type entityFiles struct {
	er      *editRun
	agent   *agentSet
	agentID string
	list    []*rawFile
	out     []*rawFile
	tracks  map[*rawFile]*tracked
	points  []EntryPoint

	pointsHidden bool
}

func (er *editRun) entityFiles(a *SaveAgent) *entityFiles {
	er.entity = true
	s := &entityFiles{er: er}
	if a != nil {
		s.agent, s.agentID = er.agentFiles(er.loadAgent(a.Load)), a.ID
		for _, name := range s.agent.names {
			s.list = append(s.list, s.agent.files[name])
		}
		return s
	}
	for _, path := range er.r.env.Paths {
		s.list = append(s.list, er.listed(path))
	}
	return s
}

func (er *editRun) placed(name string, agent bool) (string, bool) {
	switch {
	case agent && name == "":
		return defaultAgentFile, true
	case agent:
		return name, true
	case name == "":
		return er.configPath(), true
	}
	path := er.r.resolve(name)
	return path, path != ""
}

func (s *entityFiles) at(place string) *rawFile {
	var f *rawFile
	if s.agent != nil {
		f = s.agent.target(s.agent.realName(place))
	} else {
		f = s.er.listed(place)
	}
	if !slices.Contains(s.list, f) {
		s.list = append(s.list, f)
	}
	return f
}

func (s *entityFiles) unreadable(f *rawFile, target bool) string {
	switch {
	case f.refused != nil:
		return agenterrors.Render(f.refused.code, f.refused.params, s.er.r.env.T)
	case s.agent != nil && target && f.missing && slices.Contains(s.agent.unseen, f.path):
		return s.er.unseenFile(f.path)
	case s.agent != nil && (target || f.problem != notAMap):
		return s.er.agentProblem(f)
	case s.agent != nil:
		return ""
	case f.raises:
		return s.er.msg("%(file)s could not be parsed, so nothing was saved. Fix the file first: %(error)s",
			p("file", pyBasename(f.path)), p("error", f.problem))
	case target && f.unmapped:
		return s.er.r.unreadableMsg(f.path)
	}
	return ""
}

func (s *entityFiles) anyUnreadable() string {
	for _, f := range s.list {
		if msg := s.unreadable(f, false); msg != "" {
			return msg
		}
	}
	if s.agent != nil && len(s.agent.unseen) > 0 {
		return s.er.unseenFile(s.agent.unseen[0])
	}
	return ""
}

func (er *editRun) unseenFile(name string) string {
	return agenterrors.Render("raw_file_unreadable", map[string]any{"file": name}, er.r.env.T)
}

func (s *entityFiles) configs() []*Dict {
	out := make([]*Dict, len(s.list))
	for i, f := range s.list {
		out[i] = f.data
	}
	return out
}

func (s *entityFiles) shown(f *rawFile, names []string) []string {
	if s.agent != nil || len(f.tmpl) == 0 {
		return names
	}
	if f.restore == nil {
		f.restore = fileRestorer(f.tmpl)
	}
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = f.restore(n)
	}
	return out
}

func (s *entityFiles) label(f *rawFile, name string) string { return s.shown(f, []string{name})[0] }

func (s *entityFiles) owns(f *rawFile, name string, def any) bool {
	return ownsChildren(s.er.ledger, name, compositeType(def), s.shown(f, childNames(def)), s.agentID)
}

func sectionOf(cfg *Dict, path ...string) *Dict {
	d := cfg
	for _, k := range path {
		d = asDict(d.GetOr(k, nil))
	}
	return d
}

func (s *entityFiles) holding(name string, path ...string) []*rawFile {
	var out []*rawFile
	for _, f := range s.list {
		if sectionOf(f.data, path...).Has(name) {
			out = append(out, f)
		}
	}
	return out
}

func (s *entityFiles) touch(f *rawFile) *editDoc {
	if !slices.Contains(s.out, f) {
		s.out = append(s.out, f)
	}
	return s.er.editor(f)
}

func (s *entityFiles) tree(f *rawFile) *Dict {
	if s.tracks == nil {
		s.tracks = map[*rawFile]*tracked{}
	}
	if s.tracks[f] == nil {
		s.tracks[f] = s.er.track(f)
	}
	return f.data
}

func (s *entityFiles) changed(f *rawFile) {
	s.tree(f)
	s.touch(f)
}

func (s *entityFiles) drop(f *rawFile, name string, path ...string) {
	s.touch(f).remove(sectionOf(f.data, path...), nodeOf(f, path...), name, path[0])
}

func (s *entityFiles) finish() *EditResult { return s.finishWith(true) }

func (s *entityFiles) finishInOrder() *EditResult {
	slices.SortFunc(s.out, func(a, b *rawFile) int { return slices.Index(s.list, a) - slices.Index(s.list, b) })
	return s.finish()
}

func (s *entityFiles) finishWith(strip bool) *EditResult {
	var writes []AgentWrite
	for _, f := range s.out {
		if t := s.tracks[f]; t != nil {
			t.finish()
		}
		if s.agent != nil {
			writes = append(writes, s.er.agentWriteWith(f, strip))
		} else {
			s.er.saveWith(f, strip)
		}
	}
	res := s.er.result()
	res.AgentWrites = writes
	return res
}

func (er *editRun) refused(status int, msg string) *EditResult {
	res := er.result()
	res.Status = status
	res.Body = map[string]any{"ok": false, "message": msg}
	return res
}

func nameList(names []string) string {
	if len(names) <= namesShown {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:namesShown], ", ") + " (+" + strconv.Itoa(len(names)-namesShown) + ")"
}

func fileNames(files []*rawFile) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = pyBasename(f.path)
	}
	return out
}

func anyList(names []string) []any {
	out := make([]any, len(names))
	for i, n := range names {
		out[i] = n
	}
	return out
}
