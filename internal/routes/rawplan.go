package routes

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

type textEdit struct {
	r    *rawRun
	f    *rawFile
	src  *yamlrt.Source
	u    *userText
	sets []*userEntry
	dels []rawDep
}

func (t *textEdit) name() string { return pyBasename(t.f.path) }

func (t *textEdit) old(dep rawDep) (*yamlrt.Section, *yamlrt.Entry) {
	c := t.src.Section(dep.scope, dep.kind)
	return c, c.Entry(dep.name)
}

func (t *textEdit) keepSame() {
	var sets []*userEntry
	for _, ue := range t.sets {
		if c, e := t.old(ue.dep); e != nil && t.r.sameEntry(ue, t.f, c, e) {
			continue
		}
		sets = append(sets, ue)
	}
	t.sets = sets
	var dels []rawDep
	for _, d := range t.dels {
		if _, e := t.old(d); e == nil {
			t.r.entry(t.f, d)
		}
		dels = append(dels, d)
	}
	t.dels = dels
}

func (t *textEdit) touched() []rawDep {
	seen := map[rawDep]bool{}
	for _, ue := range t.sets {
		seen[rawDep{ue.dep.scope, ue.dep.kind, ""}] = true
	}
	for _, d := range t.dels {
		seen[rawDep{d.scope, d.kind, ""}] = true
	}
	var out []rawDep
	for _, scope := range rawScopes {
		for _, kind := range kindsOf(scope) {
			if seen[rawDep{scope, kind, ""}] {
				out = append(out, rawDep{scope, kind, ""})
			}
		}
	}
	return out
}

func (t *textEdit) unfoldOne() bool {
	for _, d := range t.touched() {
		c := t.src.Top()
		name := t.name()
		for i, k := range []string{d.scope, d.kind, ""} {
			switch c.Form {
			case yamlrt.Aliased:
				refuse("raw_from_anchor", named(name, t.name(), c.Line))
			case yamlrt.Odd:
				refuse("raw_section_form", named(name, t.name(), c.Line))
			case yamlrt.Flow:
				if t.src.InlineComments(c) {
					refuse("raw_inline_comment", named(name, t.name(), c.Line))
				}
				text, ok := t.src.Unfold(c)
				if !ok {
					refuse("raw_section_form", named(name, t.name(), c.Line))
				}
				t.reparse(text)
				return true
			}
			if i < 2 {
				name, c = k, t.src.Inside(c.Entry(k))
			}
		}
	}
	return false
}

func (t *textEdit) reparse(text string) {
	src, p := yamlrt.ParseSource(text, t.r.hider, t.r.charge)
	if p != nil {
		if p.Kind == yamlrt.TooLarge {
			panic(t.r.tooLarge(t.name()))
		}
		t.blocked()
	}
	t.src = src
}

func (t *textEdit) blocked() {
	orig := t.f.src
	aliases := orig.AliasLines()
	cuts := append([]rawDep(nil), t.dels...)
	for _, ue := range t.sets {
		cuts = append(cuts, ue.dep)
	}
	for _, d := range cuts {
		c := orig.Section(d.scope, d.kind)
		e := c.Entry(d.name)
		if e == nil {
			continue
		}
		defined, used := map[string]bool{}, map[string]bool{}
		yamlrt.AnchorsIn(e.Value, defined, used)
		names := make([]string, 0, len(defined))
		for n := range defined {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			for _, l := range aliases[n] {
				if c.Form != yamlrt.Block || l < e.Start || l >= e.End {
					m := named(d.name, t.name(), l)
					m["anchor"] = n
					refuse("raw_anchor_used", m)
				}
			}
		}
	}
	for _, ue := range t.sets {
		defined, used := map[string]bool{}, map[string]bool{}
		yamlrt.AnchorsIn(ue.e.Value, defined, used)
		names := make([]string, 0, len(used)+len(defined))
		for n := range used {
			names = append(names, n)
		}
		for n := range defined {
			names = append(names, n)
		}
		sort.Strings(names)
		if len(names) > 0 {
			refuse("raw_anchor_differs", map[string]any{"anchor": names[0], "file": t.name()})
		}
	}
	refuse("raw_unsafe", t.r.where)
}

func (t *textEdit) apply() string {
	t.keepSame()
	if len(t.sets) == 0 && len(t.dels) == 0 {
		return t.f.src.Text()
	}
	for t.unfoldOne() {
	}
	s, ed, step := t.src, t.src.Edit(), t.src.Step()
	top := s.Top()
	var fresh []string
	for _, scope := range rawScopes {
		var kinds []string
		for _, d := range t.touched() {
			if d.scope == scope {
				kinds = append(kinds, d.kind)
			}
		}
		if len(kinds) == 0 {
			continue
		}
		e := top.Entry(scope)
		if e == nil {
			if top.Form == yamlrt.Block && top.Entry("<<") != nil {
				refuse("raw_from_anchor", named(scope, t.name(), 1))
			}
			lines := t.kindLines(scope, kinds, step, step)
			if len(lines) > 0 {
				fresh = append(append(fresh, scope+":"), lines...)
			}
			continue
		}
		t.scope(ed, s.Inside(e), scope, kinds, step)
	}
	if len(fresh) > 0 {
		if top.Form == yamlrt.Empty && !s.ClearEmptyRoot(ed) {
			refuse("raw_section_form", named(t.name(), t.name(), 1))
		}
		ed.Replace(s.End(), s.End(), fresh)
	}
	text, ok := ed.Text()
	if !ok {
		t.blocked()
	}
	t.reparse(text)
	if t.src.Root == nil {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += "{}\n"
		t.reparse(text)
	}
	t.verify()
	return text
}

func (t *textEdit) setsIn(scope, kind string) []*userEntry {
	var out []*userEntry
	for _, ue := range t.sets {
		if ue.dep.scope == scope && ue.dep.kind == kind {
			out = append(out, ue)
		}
	}
	return out
}

func (t *textEdit) kindLines(scope string, kinds []string, indent, step int) []string {
	var out []string
	for _, k := range kinds {
		sets := t.setsIn(scope, k)
		if len(sets) == 0 {
			continue
		}
		out = append(out, strings.Repeat(" ", indent)+k+":")
		for _, ue := range sets {
			out = append(out, t.u.lines(ue, indent+step, step)...)
		}
	}
	return out
}

func (t *textEdit) scope(ed *yamlrt.Edit, c *yamlrt.Section, scope string, kinds []string, step int) {
	s := t.src
	indent := c.Key.Column - 1 + step
	if c.Form == yamlrt.Empty {
		lines := t.kindLines(scope, kinds, indent, step)
		if len(lines) == 0 {
			return
		}
		if !ed.OpenSection(c) {
			refuse("raw_section_form", named(scope, t.name(), c.Line))
		}
		ed.Replace(c.Line+1, c.Line+1, lines)
		return
	}
	indent = c.Indent
	gone := 0
	var missing []string
	for _, kind := range kinds {
		e := c.Entry(kind)
		if e == nil {
			missing = append(missing, kind)
			continue
		}
		if t.kind(ed, s.Inside(e), scope, kind, step) {
			gone++
		}
	}
	lines := t.kindLines(scope, missing, indent, step)
	if len(lines) > 0 {
		end := c.Entries[len(c.Entries)-1].End
		ed.Replace(end, end, lines)
	} else if gone == len(c.Entries) {
		ed.DropKeyLine(c)
	}
}

func (t *textEdit) kind(ed *yamlrt.Edit, c *yamlrt.Section, scope, kind string, step int) bool {
	sets := t.setsIn(scope, kind)
	if c.Form == yamlrt.Empty {
		if len(sets) == 0 {
			return false
		}
		if !ed.OpenSection(c) {
			refuse("raw_section_form", named(kind, t.name(), c.Line))
		}
		var lines []string
		for _, ue := range sets {
			lines = append(lines, t.u.lines(ue, c.Key.Column-1+step, step)...)
		}
		ed.Replace(c.Line+1, c.Line+1, lines)
		return false
	}
	var added []*userEntry
	replaced := map[string]bool{}
	for _, ue := range sets {
		if e := c.Entry(ue.dep.name); e != nil {
			ed.Replace(e.Head, e.End, t.u.lines(ue, c.Indent, step))
			replaced[ue.dep.name] = true
			continue
		}
		added = append(added, ue)
	}
	left := len(c.Entries)
	for _, d := range t.dels {
		if d.scope != scope || d.kind != kind || replaced[d.name] {
			continue
		}
		e := c.Entry(d.name)
		var lines []string
		if len(added) > 0 {
			lines = t.u.lines(added[0], c.Indent, step)
			added = added[1:]
			left++
		}
		ed.Replace(e.Head, e.End, lines)
		left--
	}
	if len(added) > 0 {
		var lines []string
		for _, ue := range added {
			lines = append(lines, t.u.lines(ue, c.Indent, step)...)
		}
		end := c.Entries[len(c.Entries)-1].End
		ed.Replace(end, end, lines)
		left++
	}
	if left == 0 {
		ed.DropKeyLine(c)
	}
	return left == 0
}

func (t *textEdit) verify() {
	orig, now := t.f.src, t.src
	cmp := t.r.cmp
	want := map[rawDep]*yaml.Node{}
	cut := map[rawDep]bool{}
	for _, d := range t.dels {
		cut[d] = true
	}
	for _, ue := range t.sets {
		want[ue.dep] = ue.e.Value
	}
	comments := map[string]int{}
	for _, c := range orig.Comments {
		comments[c.Text]++
	}
	drop := func(d rawDep) {
		c := orig.Section(d.scope, d.kind)
		if e := c.Entry(d.name); e != nil && c.Form == yamlrt.Block {
			for _, text := range orig.CommentsIn(e.Head, e.End) {
				comments[text]--
			}
		}
	}
	for d := range cut {
		if want[d] == nil {
			drop(d)
		}
	}
	for _, ue := range t.sets {
		drop(ue.dep)
		for _, text := range ue.comments {
			comments[text]++
		}
	}
	for _, c := range now.Comments {
		comments[c.Text]--
	}
	good := true
	for _, n := range comments {
		good = good && n == 0
	}
	edited := map[[2]string]bool{}
	for _, d := range t.touched() {
		edited[[2]string{d.scope, d.kind}] = true
		edited[[2]string{d.scope, ""}] = true
	}
	entries := func(s *yamlrt.Source, keys ...string) (map[string]*yaml.Node, bool) {
		c := s.Section(keys...)
		out := map[string]*yaml.Node{}
		for _, e := range c.Entries {
			out[e.Name] = e.Value
		}
		return out, c.Form != yamlrt.Odd && c.Form != yamlrt.Aliased
	}
	equal := func(a, b map[string]*yaml.Node, skip func(string) bool) {
		for k, v := range a {
			if !skip(k) && (b[k] == nil || !cmp.Same(v, b[k])) {
				good = false
			}
		}
		for k := range b {
			if a[k] == nil && !skip(k) {
				good = false
			}
		}
	}
	a, ok1 := entries(orig)
	b, ok2 := entries(now)
	good = good && ok1 && ok2
	equal(a, b, func(k string) bool { return edited[[2]string{k, ""}] })
	for _, scope := range rawScopes {
		if !edited[[2]string{scope, ""}] {
			continue
		}
		a, ok1 := entries(orig, scope)
		b, ok2 := entries(now, scope)
		good = good && ok1 && ok2
		equal(a, b, func(k string) bool { return edited[[2]string{scope, k}] })
		for _, kind := range kindsOf(scope) {
			if !edited[[2]string{scope, kind}] {
				continue
			}
			a, ok1 := entries(orig, scope, kind)
			b, ok2 := entries(now, scope, kind)
			good = good && ok1 && ok2
			for d := range cut {
				if d.scope == scope && d.kind == kind {
					delete(a, d.name)
				}
			}
			for d, n := range want {
				if d.scope == scope && d.kind == kind {
					a[d.name] = n
				}
			}
			equal(a, b, func(string) bool { return false })
		}
	}
	if cmp.Spent() {
		panic(t.r.tooLarge(t.name()))
	}
	if !good {
		t.blocked()
	}
}

func (r *rawRun) planText(f *rawFile, rname string, newData *Dict, u *userText, elsewhere, changed []rawChange) *rawPlan {
	plan := &rawPlan{}
	away := map[rawDep]bool{}
	byPath := map[string][]*userEntry{}
	var paths []string
	for _, c := range elsewhere {
		away[c.dep] = true
	}
	for _, c := range changed {
		away[c.dep] = true
		if byPath[c.path] == nil {
			paths = append(paths, c.path)
		}
		byPath[c.path] = append(byPath[c.path], u.entries[c.dep])
	}
	sort.Strings(paths)
	add := func(f *rawFile, sets []*userEntry, dels []rawDep, log string) {
		t := &textEdit{r: r, f: f, src: f.src, u: u, sets: sets, dels: dels}
		text := t.apply()
		if f.exists && text == f.src.Text() {
			return
		}
		plan.writes = append(plan.writes, rawWrite{path: f.path, data: []byte(text), log: log, print: f.print, known: true})
	}
	for _, path := range paths {
		sf := r.load(path)
		r.notAStore(sf)
		if sf.unmapped {
			refuse("raw_not_a_map", map[string]any{"file": pyBasename(path)})
		}
		for _, ue := range byPath[path] {
			r.whereIs(sf, ue.dep)
		}
		add(sf, byPath[path], nil, "Shared definitions written to "+path+" from a route raw save")
	}
	var sets []*userEntry
	for _, ue := range u.order {
		if !away[ue.dep] {
			sets = append(sets, ue)
		}
	}
	var dels []rawDep
	if proto := r.routeProto(f.data, rname); proto != "" {
		dep := rawDep{proto, "routers", rname}
		r.whereIs(f, dep)
		if u.entries[dep] == nil {
			dels = append(dels, dep)
		}
		if router, ok := rawSection(f.data, proto, "routers").M[rname].(*Dict); ok {
			svc := rawDep{proto, "services", svcKey(router.GetOr("service", rname))}
			if rawSection(f.data, proto, "services").Has(svc.name) && u.entries[svc] == nil && !r.serviceStays(f.path, proto, svc.name, rname, newData) {
				dels = append(dels, svc)
			}
		}
	}
	add(f, sets, dels, "")
	return plan
}

func (r *rawRun) backupsWritable() bool {
	dir := r.env.BackupDir
	if !strings.HasPrefix(dir, "/") {
		return false
	}
	for {
		st, err := os.Stat(dir)
		if err == nil {
			return st.IsDir() && accessible(dir, wOK|xOK)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

func (r *rawRun) ready(plan *rawPlan) []string {
	bases := make([]string, len(plan.writes))
	for i, w := range plan.writes {
		name := map[string]any{"file": pyBasename(w.path)}
		bases[i] = r.backupBase(w.path)
		real := r.realpath(w.path)
		if !yamlName(real) {
			refuse("raw_file_type", name)
		}
		exists := accessible(real, 0)
		if exists && !accessible(real, rOK) {
			refuse("raw_file_unreadable", name)
		}
		if !accessible(pyDirname(real), wOK|xOK) && !(exists && accessible(real, wOK)) {
			refuse("raw_read_only", name)
		}
	}
	if len(plan.writes) > 0 && !r.backupsWritable() {
		refuse("raw_backup_folder", nil)
	}
	return bases
}

func (r *rawRun) commit(plan *rawPlan, bases []string, rname, target string) func() *RawReply {
	env := r.env
	r.plan = plan
	return func() *RawReply {
		if ref := r.write(plan, bases); ref != nil {
			return env.refused(*ref)
		}
		if env.Info != nil {
			env.Info.Printf("Route '%s' raw config saved: %s", rname, target)
		}
		return &RawReply{Status: 200, Outcome: RawSaved, Body: map[string]any{"ok": true}, Saved: rname}
	}
}

type written struct {
	place *fileio.Place
	was   *fileio.Content
	err   error
}

func (r *rawRun) hold(path string) written {
	place, err := r.env.open(path)
	if err != nil {
		return written{err: err}
	}
	was, err := place.Read(MaxFileBytes)
	return written{place, was, err}
}

func (r *rawRun) keep(h written, base string) error {
	switch {
	case h.err == nil:
	case h.place != nil && errors.Is(h.err, os.ErrNotExist):
		return nil
	default:
		return h.err
	}
	if err := os.MkdirAll(r.env.BackupDir, 0o777); err != nil {
		return err
	}
	_, err := h.was.BackupAt(r.env.BackupDir, base, r.env.Keep, r.env.Info, r.env.Now)
	return err
}

func (r *rawRun) write(plan *rawPlan, bases []string) *refusal {
	files := make([]written, len(plan.writes))
	defer func() {
		for _, h := range files {
			h.place.Close()
		}
	}()
	for i, w := range plan.writes {
		files[i] = r.hold(w.path)
		h, print := files[i], ""
		if h.err == nil {
			print = digest(h.was.Data)
		}
		if w.known && (print != w.print || h.err != nil && !errors.Is(h.err, os.ErrNotExist)) {
			return &refusal{status: 409, code: "raw_file_changed", params: map[string]any{"file": pyBasename(w.path)}}
		}
	}
	for i, w := range plan.writes {
		err := r.keep(files[i], bases[i])
		if err == nil {
			err = r.put(files[i].place, w.path, w.data)
		}
		if err != nil {
			if r.env.Warn != nil {
				r.env.Warn.Printf("Route raw save could not write %s: %v", w.path, err)
			}
			params := map[string]any{"file": pyBasename(w.path), "detail": errorReason(err)}
			if back := r.putBack(plan.writes[:i], files); back != "" {
				params["saved"] = back
				return &refusal{status: 500, code: "raw_partly_saved", params: params}
			}
			return &refusal{status: 500, code: "raw_write_failed", params: params}
		}
		if w.log != "" && r.env.Info != nil {
			r.env.Info.Printf("%s", w.log)
		}
	}
	return nil
}

func (r *rawRun) putBack(done []rawWrite, files []written) string {
	var stuck []string
	for i, w := range done {
		if files[i].was == nil || r.put(files[i].place, w.path, files[i].was.Data) != nil {
			stuck = append(stuck, pyBasename(w.path))
		}
	}
	return strings.Join(stuck, ", ")
}

var putFile = (*fileio.Place).WriteAtomic

func (r *rawRun) put(p *fileio.Place, path string, data []byte) error {
	if r.env.Put != nil {
		return r.env.Put(p, data)
	}
	opt := fileio.Options{UmaskNew: true, KeepOwner: true, Logger: r.env.Info}
	st, err := os.Lstat(path)
	if err == nil && !st.Mode().IsRegular() || !accessible(pyDirname(path), wOK|xOK) {
		return p.Write(data, opt)
	}
	err = putFile(p, data, opt)
	if errors.Is(err, fileio.ErrOwner) || errors.Is(err, syscall.EPERM) {
		opt.KeepOwner = false
		err = putFile(p, data, opt)
	}
	return err
}
