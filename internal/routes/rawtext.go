package routes

import (
	"errors"
	"io/fs"
	"sort"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

const maxAnchorNodes = 1 << 18

var rawKinds = []string{"routers", "services", "serversTransports", "middlewares"}

func kindsOf(scope string) []string {
	if scope == "tls" {
		return []string{"options"}
	}
	return rawKinds
}

var rawScopes = []string{"http", "tcp", "udp", "tls"}

func newTextRun(env *RawEnv) *rawRun {
	r := newRawRun(env)
	r.text, r.hider, r.cmp = true, yamlrt.NewTextHider(), &yamlrt.Comparer{Left: 4 * maxRawWork}
	r.where = map[string]any{"file": "", "name": "", "line": int64(1)}
	return r
}

func (r *rawRun) charge(hidden string) bool {
	if !r.budget.take(int64(rawByteCost) * int64(len(hidden))) {
		return false
	}
	_, ok := r.budget.chargeNodes(hidden)
	return ok
}

func (r *rawRun) tooLarge(file string) refusal {
	return refusal{status: 409, code: "raw_too_large", params: map[string]any{"file": file}}
}

func (r *rawRun) readText(path string) *rawFile {
	if r.env.Ctx.Err() != nil {
		refuse("raw_stopped", nil)
	}
	name := pyBasename(path)
	f := &rawFile{path: path, data: NewDict()}
	unreadable := &refusal{status: 409, code: "raw_file_unreadable", params: map[string]any{"file": name}}
	place, err := r.env.open(path)
	defer place.Close()
	var was *fileio.Content
	if err == nil {
		was, err = place.Read(MaxFileBytes)
	}
	var link refusing
	switch {
	case errors.Is(err, fs.ErrNotExist):
		f.src, _ = yamlrt.ParseSource("", r.hider, nil)
		return f
	case errors.Is(err, fileio.ErrTooLarge):
		large := r.tooLarge(name)
		f.exists, f.refused = true, &large
		return f
	case errors.As(err, &link):
		code, params := link.Refused()
		f.exists, f.refused = true, &refusal{status: 409, code: code, params: params}
		return f
	case err != nil:
		f.exists, f.refused = true, unreadable
		return f
	}
	b := was.Data
	f.exists = true
	f.print, f.disk = digest(b), string(b)
	src, p := yamlrt.ParseSource(string(b), r.hider, r.charge)
	if p != nil {
		ref := problemRefusal(name, p)
		f.refused = &ref
		return f
	}
	f.src = src
	if src.Root == nil {
		return f
	}
	if src.Root.Kind != yaml.MappingNode {
		f.unmapped = true
		return f
	}
	if r.typed {
		return f
	}
	ref, why := caught(func() { f.data = r.values(src.Root) })
	if why != "" {
		large := r.tooLarge(name)
		ref = &large
	}
	if ref != nil {
		f.refused, f.data = ref, NewDict()
	}
	return f
}

func (r *rawRun) values(n *yaml.Node) *Dict {
	d, _ := r.valueOf(n, 0).(*Dict)
	if d == nil {
		d = NewDict()
	}
	return d
}

func (r *rawRun) valueOf(n *yaml.Node, depth int) any {
	if depth > maxDepth {
		stop("too deep")
	}
	r.budget.spend(valueCost)
	switch n.Kind {
	case yaml.AliasNode:
		if n.Alias == nil {
			return nil
		}
		return r.valueOf(n.Alias, depth+1)
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			out = append(out, r.valueOf(c, depth+1))
		}
		return out
	case yaml.MappingNode:
		d := NewDict()
		var merges []any
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind == yaml.AliasNode && k.Alias != nil {
				k = k.Alias
			}
			if k.Kind != yaml.ScalarNode {
				continue
			}
			v := r.valueOf(n.Content[i+1], depth+1)
			if k.ShortTag() == "!!merge" {
				if l, ok := v.([]any); ok {
					merges = append(merges, l...)
				} else {
					merges = append(merges, v)
				}
				continue
			}
			d.Set(r.hider.Show(k.Value), v)
		}
		for _, m := range merges {
			if md, ok := m.(*Dict); ok {
				for _, k := range md.Keys {
					d.SetDefault(k, md.M[k])
				}
			}
		}
		return d
	case yaml.ScalarNode:
		if n.ShortTag() == "!!null" {
			return nil
		}
		return r.hider.Show(n.Value)
	}
	return nil
}

func (r *rawRun) entry(f *rawFile, dep rawDep) (*yamlrt.Section, *yamlrt.Entry) {
	name := pyBasename(f.path)
	c := f.src.Top()
	line := 1
	for i, k := range []string{dep.scope, dep.kind, dep.name} {
		switch c.Form {
		case yamlrt.Aliased:
			refuse("raw_from_anchor", named(dep.name, name, line))
		case yamlrt.Odd:
			refuse("raw_section_form", named([]string{pyBasename(f.path), dep.scope, dep.kind}[i], name, line))
		}
		e := c.Entry(k)
		if e == nil {
			refuse("raw_from_anchor", named(dep.name, name, line))
		}
		if i == 2 {
			return c, e
		}
		line, c = e.Key.Line, f.src.Inside(e)
	}
	return nil, nil
}

func (r *rawRun) routeProto(data *Dict, rname string) string {
	for _, proto := range r.typesHere() {
		if rawSection(data, proto, "routers").Has(rname) {
			return proto
		}
	}
	return ""
}

func (r *rawRun) whereIs(f *rawFile, dep rawDep) {
	r.where = named(dep.name, pyBasename(f.path), 1)
	if e := f.src.Section(dep.scope, dep.kind).Entry(dep.name); e != nil {
		r.where["line"] = int64(e.Key.Line)
	}
}

func (r *rawRun) getText(routeID string) *RawReply {
	rname, cf := splitRouteID(routeID)
	for _, p := range r.oneFile(cf, rname) {
		f := r.load(p)
		if f.refused != nil {
			panic(*f.refused)
		}
		r.notAStore(f)
		if proto := r.routeProto(f.data, rname); proto != "" {
			return r.showText(f, proto, rname)
		}
	}
	return r.env.notFound(map[string]any{"error": r.env.T.Gettext("Route not found")})
}

type shownKind struct {
	name  string
	lines []string
}

type shownScope struct {
	name  string
	kinds []*shownKind
}

type rawView struct {
	scopes []*shownScope
	data   *Dict
}

func (s *rawView) add(dep rawDep, lines []string, v any) {
	var sc *shownScope
	for _, x := range s.scopes {
		if x.name == dep.scope {
			sc = x
		}
	}
	if sc == nil {
		sc = &shownScope{name: dep.scope}
		s.scopes = append(s.scopes, sc)
		s.data.Set(dep.scope, NewDict())
	}
	var k *shownKind
	for _, x := range sc.kinds {
		if x.name == dep.kind {
			k = x
		}
	}
	if k == nil {
		k = &shownKind{name: dep.kind}
		sc.kinds = append(sc.kinds, k)
		s.data.M[dep.scope].(*Dict).Set(dep.kind, NewDict())
	}
	k.lines = append(k.lines, lines...)
	s.data.M[dep.scope].(*Dict).M[dep.kind].(*Dict).Set(dep.name, v)
}

func (s *rawView) String() string {
	var b strings.Builder
	for _, sc := range s.scopes {
		b.WriteString(sc.name + ":\n")
		for _, k := range sc.kinds {
			b.WriteString("  " + k.name + ":\n")
			for _, l := range k.lines {
				b.WriteString(l + "\n")
			}
		}
	}
	return b.String()
}

func (r *rawRun) showEntry(out *rawView, f *rawFile, dep rawDep, v any) {
	r.whereIs(f, dep)
	c, e := r.entry(f, dep)
	if c.Form == yamlrt.Flow && f.src.InlineComments(c) {
		refuse("raw_inline_comment", named(dep.kind, pyBasename(f.path), e.Key.Line))
	}
	out.add(dep, f.src.EntryLines(c, e, 4), v)
}

func (r *rawRun) showText(f *rawFile, proto, rname string) *RawReply {
	dep := rawDep{proto, "routers", rname}
	r.whereIs(f, dep)
	router, ok := rawSection(f.data, proto, "routers").M[rname].(*Dict)
	if !ok {
		refuse("raw_section_form", r.where)
	}
	out := &rawView{data: NewDict()}
	r.showEntry(out, f, dep, router)
	sname := svcKey(strOr(router.GetOr("service", rname)))
	svc := rawSection(f.data, proto, "services").GetOr(sname, nil)
	if svc != nil {
		r.showEntry(out, f, rawDep{proto, "services", sname}, svc)
	}
	origins := NewDict()
	r.whereIs(f, dep)
	for _, d := range dependencyNames(proto, router, svc) {
		v, path := r.find(d, f.data, f.path)
		if path == "" || rawSection(out.data, d.scope, d.kind).Has(d.name) {
			continue
		}
		r.showEntry(out, r.load(path), d, v)
		if !origins.Has(d.scope) {
			origins.Set(d.scope, NewDict())
		}
		kinds := origins.M[d.scope].(*Dict)
		if !kinds.Has(d.kind) {
			kinds.Set(d.kind, NewDict())
		}
		kinds.M[d.kind].(*Dict).Set(d.name, pyBasename(path))
	}
	r.whereIs(f, dep)
	return &RawReply{Status: 200, Outcome: RawShown, Body: map[string]any{
		"raw": out.String(), "configFile": pyBasename(f.path), "proto": proto,
		"origins": Plain(origins), "fingerprints": r.fingerprints(origins, f.path),
		"warnings": r.referenceWarnings(out.data, origins, f.data, f.path),
	}}
}

type userEntry struct {
	dep           rawDep
	c             *yamlrt.Section
	e             *yamlrt.Entry
	before, after []string
	comments      []string
}

func (u *userText) collect() {
	u.entries = map[rawDep]*userEntry{}
	for _, scope := range rawScopes {
		for _, kind := range kindsOf(scope) {
			c := u.src.Section(scope, kind)
			switch c.Form {
			case yamlrt.Aliased, yamlrt.Odd:
				refuse("raw_text_section", map[string]any{"name": scope + "." + kind, "line": int64(max(c.Line, 1))})
			}
			for _, e := range c.Entries {
				if e.Key.Kind != yaml.ScalarNode || e.Key.ShortTag() == "!!merge" {
					refuse("raw_text_section", map[string]any{"name": scope + "." + kind, "line": int64(max(c.Line, 1))})
				}
				ue := &userEntry{dep: rawDep{scope, kind, e.Name}, c: c, e: e}
				if c.Form == yamlrt.Block {
					ue.comments = u.src.CommentsIn(e.Head, e.End)
				}
				u.order = append(u.order, ue)
				u.entries[ue.dep] = ue
			}
		}
	}
	byLine := append([]*userEntry(nil), u.order...)
	sort.SliceStable(byLine, func(i, j int) bool { return byLine[i].e.Key.Line < byLine[j].e.Key.Line })
	inside := func(line int) bool {
		i := sort.Search(len(byLine), func(i int) bool { return byLine[i].e.Key.Line > line })
		for _, j := range []int{i - 1, i} {
			if j >= 0 && j < len(byLine) && byLine[j].c.Form == yamlrt.Block && line >= byLine[j].e.Head && line < byLine[j].e.End {
				return true
			}
		}
		return false
	}
	for _, cm := range u.src.Comments {
		if inside(cm.Line) {
			continue
		}
		if len(byLine) == 0 {
			refuse("raw_text_comment", map[string]any{"line": int64(cm.Line)})
		}
		i := sort.Search(len(byLine), func(i int) bool { return byLine[i].e.Key.Line > cm.Line })
		if i < len(byLine) {
			byLine[i].before = append(byLine[i].before, cm.Text)
		} else {
			last := byLine[len(byLine)-1]
			last.after = append(last.after, cm.Text)
		}
	}
	for _, ue := range u.order {
		ue.comments = append(append(append([]string(nil), ue.before...), ue.comments...), ue.after...)
	}
}

func (u *userText) lines(ue *userEntry, indent, step int) []string {
	var out []string
	for _, c := range ue.before {
		out = append(out, strings.Repeat(" ", indent)+c)
	}
	out = append(out, u.src.EntryLines(ue.c, ue.e, indent)...)
	for _, c := range ue.after {
		out = append(out, strings.Repeat(" ", indent+step)+c)
	}
	return out
}

func sameSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

func sameTexts(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (r *rawRun) sameEntry(ue *userEntry, f *rawFile, c *yamlrt.Section, e *yamlrt.Entry) bool {
	cmp := r.cmp
	same := cmp.Same(ue.e.Value, e.Value)
	if cmp.Spent() {
		panic(r.tooLarge(pyBasename(f.path)))
	}
	if !same {
		return false
	}
	var there []string
	if c.Form == yamlrt.Block {
		there = f.src.CommentsIn(e.Head, e.End)
	}
	if !sameTexts(ue.comments, there) {
		return false
	}
	d1, u1, d2, u2 := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	yamlrt.AnchorsIn(ue.e.Value, d1, u1)
	yamlrt.AnchorsIn(e.Value, d2, u2)
	return sameSet(d1, d2) && sameSet(u1, u2)
}

func (r *rawRun) userAnchors(target *rawFile, content string) []string {
	cmp := &yamlrt.Comparer{Left: maxAnchorNodes}
	taken, asked := map[string]bool{}, yamlrt.AliasNames(content)
	var out []string
	files := []*rawFile{target}
	for _, p := range r.env.Paths {
		if !samePath(p, target.path) {
			files = append(files, r.load(p))
		}
	}
	for _, f := range files {
		if f.refused != nil || f.src == nil {
			continue
		}
		anchors := f.src.Anchors()
		names := make([]string, 0, len(anchors))
		for n := range anchors {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			if taken[n] || !asked[n] {
				continue
			}
			nodes := anchors[n]
			for _, other := range nodes[1:] {
				if !cmp.Same(nodes[0], other) {
					refuse("raw_anchor_differs", map[string]any{"anchor": n, "file": pyBasename(f.path)})
				}
			}
			line, ok := cmp.AnchorLine(n, nodes[0])
			if !ok {
				panic(r.tooLarge(pyBasename(f.path)))
			}
			taken[n] = true
			out = append(out, line)
		}
	}
	return out
}

func (r *rawRun) invalid(detail string) *RawReply {
	return (&RawReply{Status: 400, Body: map[string]any{"ok": false,
		"error": r.msg("Invalid YAML: %(error)s", p("error", detail))}}).coded("invalid_yaml", map[string]any{"detail": detail})
}

func (r *rawRun) emptyContent() *RawReply {
	return (&RawReply{Status: 400, Body: map[string]any{"ok": false, "error": r.env.T.Gettext("No content")}}).coded("content_required", nil)
}

func (r *rawRun) saveText(routeID string, in RawSaveInput) (*RawReply, func() *RawReply) {
	if settings.PyStrip(in.Content) == "" {
		return r.emptyContent(), nil
	}
	rname, cf := splitRouteID(routeID)
	src, prob := yamlrt.ParseSource(in.Content, r.hider, r.charge)
	foreign := prob != nil && prob.Kind == yamlrt.BadSyntax && prob.Name != ""
	if prob != nil && prob.Kind == yamlrt.TooLarge {
		refuse("raw_text_large", nil)
	}
	if prob != nil && !foreign {
		return r.invalid(prob.Text()), nil
	}
	if !foreign && (src.Root == nil || src.Root.Kind != yaml.MappingNode) {
		return r.invalid("Expected a YAML mapping"), nil
	}
	files, target := r.listed(cf), ""
	sent := NewDict()
	if !foreign && r.env.Protocol == "" {
		caught(func() { sent = r.values(src.Root) })
	}
	named := r.env.Protocol != ""
	r.pickType(files, rname, sent)
	if files = r.oneFile(cf, rname); (cf != "" || r.env.File != "") && len(files) == 1 {
		target = files[0]
	}
	if target == "" {
		for _, p := range files {
			f := r.load(p)
			if f.refused != nil {
				panic(*f.refused)
			}
			if r.routeProto(f.data, rname) != "" {
				target = p
				break
			}
		}
	}
	if target == "" {
		return r.env.notFound(map[string]any{"ok": false, "error": r.env.T.Gettext("Route not found")}), nil
	}
	f := r.load(target)
	if f.refused != nil {
		panic(*f.refused)
	}
	if f.unmapped {
		return r.notAMap(target), nil
	}
	r.notAStore(f)
	if named && r.routeProto(f.data, rname) == "" {
		return r.env.notFound(map[string]any{"ok": false, "error": r.env.T.Gettext("Route not found")}), nil
	}
	if foreign {
		with, again := yamlrt.ParseSourceWith(r.userAnchors(f, in.Content), in.Content, r.hider, r.charge)
		if again != nil {
			if again.Name == "" {
				prob = again
			}
			return r.invalid(prob.Text()), nil
		}
		src = with
	}
	u := &userText{src: src}
	var newData *Dict
	if _, why := caught(func() {
		newData = NewDict()
		if src.Root != nil {
			newData = r.values(src.Root)
		}
	}); why != "" {
		refuse("raw_text_large", nil)
	}
	u.data = newData
	r.whereIs(f, rawDep{firstText(r.routeProto(f.data, rname), "http"), "routers", rname})
	onlyRouteSections(newData, src.Root, r.hider.Show)
	u.collect()
	reply, elsewhere, changed := r.decide(newData, f, rname, u, in)
	if reply != nil {
		return reply, nil
	}
	plan := r.planText(f, rname, newData, u, elsewhere, changed)
	return nil, r.commit(plan, r.ready(plan), rname, target)
}

func firstText(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func onlyRouteSections(data *Dict, root *yaml.Node, show func(string) string) {
	lineOf := func(keys ...string) int64 {
		n, line := root, 1
		for _, k := range keys {
			if n == nil || n.Kind != yaml.MappingNode {
				break
			}
			for i := 0; i+1 < len(n.Content); i += 2 {
				if show(n.Content[i].Value) == k {
					line, n = n.Content[i].Line, n.Content[i+1]
					break
				}
			}
		}
		return int64(line)
	}
	for _, scope := range data.Keys {
		v := data.M[scope]
		if !truthy(v) {
			continue
		}
		if !containsStr(rawScopes, scope) {
			refuse("raw_extra_section", map[string]any{"name": scope, "line": lineOf(scope)})
		}
		block, ok := v.(*Dict)
		if !ok {
			refuse("raw_text_section", map[string]any{"name": scope, "line": lineOf(scope)})
		}
		for _, kind := range block.Keys {
			kv := block.M[kind]
			if !truthy(kv) {
				continue
			}
			if !containsStr(kindsOf(scope), kind) {
				refuse("raw_extra_section", map[string]any{"name": scope + "." + kind, "line": lineOf(scope, kind)})
			}
			if _, ok := kv.(*Dict); !ok {
				refuse("raw_text_section", map[string]any{"name": scope + "." + kind, "line": lineOf(scope, kind)})
			}
		}
	}
}

func serviceChildren(svc any) []string {
	d, _ := svc.(*Dict)
	var out []string
	add := func(v any) {
		if s, ok := v.(string); ok && s != "" {
			out = append(out, svcKey(s))
		}
	}
	list := func(v any) {
		l, _ := v.([]any)
		for _, c := range l {
			cd, _ := c.(*Dict)
			add(cd.GetOr("name", nil))
		}
	}
	for _, k := range []string{"weighted", "highestRandomWeight"} {
		b, _ := d.GetOr(k, nil).(*Dict)
		list(b.GetOr("services", nil))
	}
	m, _ := d.GetOr("mirroring", nil).(*Dict)
	add(m.GetOr("service", nil))
	list(m.GetOr("mirrors", nil))
	fo, _ := d.GetOr("failover", nil).(*Dict)
	add(fo.GetOr("service", nil))
	add(fo.GetOr("fallback", nil))
	return out
}

func (r *rawRun) serviceUsedBy(cfg *Dict, proto, svc, skipRouter string) bool {
	routers := rawSection(cfg, proto, "routers")
	services := rawSection(cfg, proto, "services")
	mws := rawSection(cfg, proto, "middlewares")
	r.spend(routers.Len() + services.Len() + mws.Len())
	for _, rn := range routers.keys() {
		router, ok := routers.M[rn].(*Dict)
		if ok && rn != skipRouter && svcKey(router.GetOr("service", rn)) == svc {
			return true
		}
	}
	for _, sn := range services.keys() {
		if sn != svc && containsStr(serviceChildren(services.M[sn]), svc) {
			return true
		}
	}
	for _, mn := range mws.keys() {
		for _, ref := range middlewareServiceRefs(mws.M[mn]) {
			if fileReference(ref) == svc {
				return true
			}
		}
	}
	return false
}

func (r *rawRun) serviceStays(target, proto, svc, rname string, newData *Dict) bool {
	if r.serviceUsedBy(newData, proto, svc, "") {
		return true
	}
	for _, p := range r.env.Paths {
		f := r.load(p)
		if f.raises || f.refused != nil {
			return true
		}
		skip := ""
		if samePath(p, target) {
			skip = rname
		}
		if r.serviceUsedBy(f.data, proto, svc, skip) {
			return true
		}
	}
	used := false
	_, why := caught(func() {
		er := &editRun{r: r, disabled: plainDict(r.env.Disabled)}
		used = er.inDisabledSnapshots(svc, rname)
	})
	return used || why != ""
}
