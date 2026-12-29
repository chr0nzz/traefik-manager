package routes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/dynconfig"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

type RawEnv struct {
	Ctx       context.Context
	Paths     []string
	ActiveDir string
	OwnState  func(string) bool
	Realpath  func(string) string
	BackupDir string
	Keep      int
	Now       func() time.Time
	Info      *log.Logger
	Warn      *log.Logger
	T         *i18n.Translations
	Budget    *Budget
	Held      func() int
	Rewind    func(mark int)
	Disabled  yamlrt.Map
	Store     func(string) bool
	Open      func(path string) (*fileio.Place, error)
	Put       func(p *fileio.Place, data []byte) error
	Protocol  string

	EntryPoints func() (points []EntryPoint, known bool)
	Live        func(proto string, names []string) []string

	limit    int64
	first    string
	refusals map[string]refusal
	found    *foundTarget
}

type foundTarget struct {
	path  string
	asked bool
}

type RawReply struct {
	Status  int
	Outcome RawOutcome
	Code    string
	Params  map[string]any
	Body    map[string]any
	Saved   string
}

type rawFile struct {
	path     string
	exists   bool
	raises   bool
	unmapped bool
	missing  bool
	problem  string
	broken   bool
	odd      bool
	before   yamlrt.Map
	text     string
	data     *Dict
	doc      *yamlrt.Doc
	tmpl     map[string]string
	restore  func(string) string
	src      *yamlrt.Source
	refused  *refusal
	print    string
}

type rawDep struct {
	scope, kind, name string
}

type rawRun struct {
	env    *RawEnv
	files  map[string]*rawFile
	using  map[rawDep][]routeUser
	found  map[rawFind]rawFound
	plain  map[rawDep]any
	graph  *useGraph
	work   int
	budget *Budget
	text   bool
	typed  bool
	hider  *yamlrt.TextHider
	cmp    *yamlrt.Comparer
	where  map[string]any
}

type rawFind struct {
	dep     rawDep
	own     *Dict
	ownPath string
}

type rawFound struct {
	value any
	path  string
}

const maxRawWork = 4 << 20

func (r *rawRun) spend(n int) {
	r.work += n
	if r.work > maxRawWork {
		stop("raw checks too large")
	}
}

var rawProtos = []string{"http", "tcp", "udp"}

func newRawRun(env *RawEnv) *rawRun {
	if env.Ctx == nil {
		env.Ctx = context.Background()
	}
	for _, p := range env.Paths {
		if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || !utf8.ValidString(p) {
			stop("config path form")
		}
	}
	if env.ActiveDir != "" && (!strings.HasPrefix(env.ActiveDir, "/") || strings.HasPrefix(env.ActiveDir, "//")) {
		stop("config dir form")
	}
	return &rawRun{env: env, budget: orNew(env.Budget), files: map[string]*rawFile{}, using: map[rawDep][]routeUser{}, found: map[rawFind]rawFound{}}
}

func pyAbs(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") && !strings.HasPrefix(p, "///") {
		stop("abspath form")
	}
	return filepath.Clean(p)
}

func pyBasename(p string) string { return p[strings.LastIndex(p, "/")+1:] }

func samePath(a, b string) bool { return pyAbs(a) == pyAbs(b) }

func (r *rawRun) load(path string) *rawFile {
	if f, ok := r.files[path]; ok {
		return f
	}
	var f *rawFile
	if r.text {
		f = r.readText(path)
		if r.typed && f.refused == nil {
			r.typedValues(f)
		}
		if r.budget.left < 0 {
			panic(r.tooLarge(pyBasename(path)))
		}
	} else {
		f = r.read(path)
	}
	r.files[path] = f
	return f
}

func readRegular(path string) ([]byte, bool) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil || !st.Mode().IsRegular() {
		stop("not a regular file")
	}
	b, err := io.ReadAll(io.LimitReader(fh, MaxFileBytes+1))
	if err != nil {
		return nil, false
	}
	if len(b) > MaxFileBytes {
		stop("file too large")
	}
	return b, true
}

func (r *rawRun) read(path string) *rawFile {
	if r.env.Ctx.Err() != nil {
		stop("cancelled")
	}
	f := &rawFile{path: path}
	st, err := os.Stat(path)
	if err != nil {
		f.data, f.doc = NewDict(), dynconfig.Empty()
		return f
	}
	f.exists = true
	if st.IsDir() {
		f.raises = true
		return f
	}
	if !st.Mode().IsRegular() {
		stop("not a regular file")
	}
	b, ok := readRegular(path)
	if !ok || !utf8.Valid(b) {
		f.raises = true
		return f
	}
	r.budget.spend(rawByteCost * len(b))
	f.print = digest(b)
	f.text = normalized(b)
	data, doc, tmpl, raises := parseRawText(r.env.Ctx, r.budget, f.text)
	f.tmpl = tmpl
	if raises {
		f.raises, f.problem = true, dupError
		return f
	}
	if d, ok := data.(*Dict); ok && d.Len() > 0 {
		normalizeEmpty(d)
		dynconfig.Normalize(doc)
		f.data, f.doc = d, doc
	} else {
		_, isDict := data.(*Dict)
		f.unmapped = !isDict && truthy(data)
		f.data, f.doc = NewDict(), dynconfig.Empty()
	}
	return f
}

func (r *rawRun) unreadableMsg(path string) string {
	return r.msg("%(file)s could not be parsed, so nothing was saved. Fix the file first: %(error)s",
		p("file", pyBasename(path)), p("error", r.msg("it is not a map of sections")))
}

func parseRawText(ctx context.Context, budget *Budget, text string) (data any, doc *yamlrt.Doc, tmpl map[string]string, raises bool) {
	if strings.HasPrefix(text, "\ufeff") {
		stop("bom")
	}
	sanitized, mapping := yamlrt.SanitizeTemplates(text)
	if strings.Contains(sanitized, "TM_USER_") || strings.Contains(text, "__TM_") {
		stop("placeholder text in the source")
	}
	for _, r := range sanitized {
		if !printable(r) {
			stop("not printable")
		}
	}
	docNode, prepaid, ok := countedDocument(budget, sanitized)
	if ctx.Err() != nil {
		stop("cancelled")
	}
	if !ok {
		stopBroken(sanitized)
	}
	if docNode.Kind == 0 || len(docNode.Content) == 0 {
		if settings.UnusualText(sanitized) != "" {
			stop("unusual text")
		}
		d, err := yamlrt.Parse([]byte(text))
		if err != nil {
			stop("yamlrt refused")
		}
		return nil, d, mapping, false
	}
	if settings.UnusualYAML(sanitized, docNode) != "" {
		stop("unusual yaml")
	}
	root := docNode.Content[0]
	plainTree(root)
	c := &converter{ctx: ctx, restorer: yamlrt.NewRestorer(nil), budget: 2*len(sanitized) + 1<<20, req: budget, prepaid: prepaid}
	data = c.value(root, 0)
	if ctx.Err() != nil {
		stop("cancelled")
	}
	if c.dup {
		return nil, nil, mapping, true
	}
	d, err := yamlrt.Parse([]byte(text))
	if err != nil || d.Root == nil {
		stop("yamlrt refused")
	}
	return data, d, mapping, false
}

func rawSection(cfg any, scope, kind string) *Dict {
	c, ok := cfg.(*Dict)
	if !ok {
		return nil
	}
	s, ok := c.M[scope].(*Dict)
	if !ok {
		return nil
	}
	h, _ := s.M[kind].(*Dict)
	return h
}

func strOr(v any) string {
	if !truthy(v) {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		stop("str of a value that is not text")
	}
	return s
}

func rawToList(v any) []any {
	switch x := v.(type) {
	case nil:
		return nil
	case []any:
		return x
	case string:
		return []any{x}
	case *Dict:
		return iterate(x)
	}
	return nil
}

func transportName(svc any) string {
	s, ok := svc.(*Dict)
	if !ok {
		return ""
	}
	lb, ok := s.M["loadBalancer"].(*Dict)
	if !ok {
		return ""
	}
	return strOr(lb.M["serversTransport"])
}

func localMiddlewareNames(router *Dict) []string {
	var names []string
	for _, raw := range rawToList(router.GetOr("middlewares", nil)) {
		name := strOr(raw)
		provider := ""
		short := name
		if i := strings.IndexByte(name, '@'); i >= 0 {
			provider, short = name[i+1:], name[:i]
		}
		if provider != "" && provider != "file" {
			continue
		}
		if short != "" && !containsStr(names, short) {
			names = append(names, short)
		}
	}
	return names
}

func containsStr(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func tlsOption(router *Dict) string {
	tls, ok := router.M["tls"].(*Dict)
	if !ok {
		return ""
	}
	return beforeAt(strOr(tls.M["options"]))
}

func dependencyNames(proto string, router *Dict, svc any) []rawDep {
	var out []rawDep
	if t := transportName(svc); t != "" {
		out = append(out, rawDep{proto, "serversTransports", t})
	}
	for _, n := range localMiddlewareNames(router) {
		out = append(out, rawDep{proto, "middlewares", n})
	}
	if o := tlsOption(router); o != "" {
		out = append(out, rawDep{"tls", "options", o})
	}
	return out
}

func (r *rawRun) find(dep rawDep, own *Dict, ownPath string) (any, string) {
	key := rawFind{dep, own, ownPath}
	if hit, ok := r.found[key]; ok {
		return hit.value, hit.path
	}
	v, p := r.findUncached(dep, own, ownPath)
	r.found[key] = rawFound{v, p}
	return v, p
}

func (r *rawRun) findUncached(dep rawDep, own *Dict, ownPath string) (any, string) {
	r.spend(1 + len(r.env.Paths))
	if v, ok := rawSection(own, dep.scope, dep.kind).Get(dep.name); ok && v != nil {
		return v, ownPath
	}
	for _, p := range r.env.Paths {
		if ownPath != "" && samePath(p, ownPath) {
			continue
		}
		f := r.load(p)
		if f.raises {
			continue
		}
		if v, ok := rawSection(f.data, dep.scope, dep.kind).Get(dep.name); ok && v != nil {
			return v, p
		}
	}
	return nil, ""
}

func (r *rawRun) node(path string, keys ...string) *yaml.Node {
	f := r.load(path)
	if f.doc == nil {
		stop("no document")
	}
	n := f.doc.Path(keys...)
	if n == nil {
		stop("node missing")
	}
	return n
}

func nextEntryLine(m *yaml.Node, i int) int {
	if i+2 < len(m.Content) {
		return m.Content[i+2].Line
	}
	return 0
}

func entrySpan(doc *yamlrt.Doc, keys ...string) (int, int) {
	n := doc.Root
	start, end := 0, 0
	for _, k := range keys {
		if n == nil || n.Kind != yaml.MappingNode {
			stop("span path")
		}
		idx := -1
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == k {
				idx = i
				break
			}
		}
		if idx < 0 {
			stop("span key")
		}
		if l := nextEntryLine(n, idx); l != 0 {
			end = l
		}
		start = n.Content[idx].Line
		n = n.Content[idx+1]
	}
	return start, end
}

func quietSpan(doc *yamlrt.Doc, keys ...string) {
	start, end := entrySpan(doc, keys...)
	if doc.NotesIn(start, end) {
		stop("comments in the dumped part")
	}
}

func (r *rawRun) noComments(f *rawFile, dep rawDep) {
	if !strings.Contains(f.text, "#") {
		return
	}
	if f.src == nil {
		src, p := yamlrt.ParseSource(f.text, yamlrt.NewTextHider(), r.charge)
		if p != nil {
			stop("comments cannot be read")
		}
		f.src = src
	}
	c := f.src.Section(dep.scope, dep.kind)
	e := c.Entry(dep.name)
	if e == nil || c.Form != yamlrt.Block && len(f.src.Comments) > 0 || c.Form == yamlrt.Block && len(f.src.CommentsIn(e.Head, e.End)) > 0 {
		stop("comments at the shown entry")
	}
}

func shallowMap(n *yaml.Node) *yaml.Node {
	if n.Kind != yaml.MappingNode {
		stop("dict of a non-mapping")
	}
	m := yamlrt.NewMapping()
	m.Content = append([]*yaml.Node(nil), n.Content...)
	return m
}

type outTree struct {
	data *Dict
	root *yaml.Node
	docs []*yamlrt.Doc
}

func newOut() *outTree { return &outTree{data: NewDict(), root: yamlrt.NewMapping()} }

func (o *outTree) child(d *Dict, n *yaml.Node, key string) (*Dict, *yaml.Node) {
	if v, ok := d.Get(key); ok {
		cd := v.(*Dict)
		return cd, yamlrt.Lookup(n, key)
	}
	cd, cn := NewDict(), yamlrt.NewMapping()
	d.Set(key, cd)
	n.Content = append(n.Content, yamlrt.NewKey(key), cn)
	return cd, cn
}

func (o *outTree) put(d *Dict, n *yaml.Node, key *yaml.Node, v *Dict, vn *yaml.Node) {
	if d.Has(key.Value) {
		stop("duplicate key in the dump")
	}
	d.Set(key.Value, v)
	n.Content = append(n.Content, key, vn)
}

func valueKey(n *yaml.Node) *yaml.Node {
	if n.Kind != yaml.ScalarNode {
		stop("key from a non-scalar")
	}
	k := *n
	k.HeadComment, k.LineComment, k.FootComment = "", "", ""
	return &k
}

func fingerprint(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	if !st.Mode().IsRegular() && !st.IsDir() {
		stop("fingerprint of a special file")
	}
	b, ok := readRegularOrDir(path)
	if !ok {
		return ""
	}
	return digest(b)[:16]
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func readRegularOrDir(path string) ([]byte, bool) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil || st.IsDir() {
		return nil, false
	}
	if !st.Mode().IsRegular() {
		stop("special file")
	}
	b, err := io.ReadAll(io.LimitReader(fh, MaxFileBytes+1))
	if err != nil {
		return nil, false
	}
	if len(b) > MaxFileBytes {
		stop("file too large")
	}
	return b, true
}

func (r *rawRun) fingerprints(origins *Dict, own string) map[string]any {
	prints := map[string]any{pyBasename(own): fingerprint(own)}
	for _, sk := range origins.Keys {
		kinds := origins.M[sk].(*Dict)
		for _, kk := range kinds.Keys {
			names := kinds.M[kk].(*Dict)
			for _, nk := range names.Keys {
				where := names.M[nk].(string)
				if _, ok := prints[where]; ok {
					continue
				}
				for _, p := range r.env.Paths {
					if pyBasename(p) == where {
						prints[where] = fingerprint(p)
						break
					}
				}
			}
		}
	}
	return prints
}

func fileReference(raw any) string {
	name := settings.PyStrip(strOr(raw))
	i := strings.IndexByte(name, '@')
	if i < 0 {
		return name
	}
	if name[i+1:] == "file" {
		return name[:i]
	}
	return ""
}

func middlewareServiceRefs(mw any) []string {
	m, ok := mw.(*Dict)
	if !ok {
		return nil
	}
	blocks := []any{m.GetOr("errors", nil)}
	if tap, ok := m.M["tap"].(*Dict); ok {
		blocks = append(blocks, tap.GetOr("request", nil), tap.GetOr("response", nil))
	}
	var out []string
	for _, b := range blocks {
		bd, ok := b.(*Dict)
		if !ok {
			continue
		}
		s, ok := bd.M["service"].(string)
		if ok && settings.PyStrip(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

func (r *rawRun) referenceExists(newData, cfg *Dict, target string, dep rawDep) bool {
	if rawSection(newData, dep.scope, dep.kind).Has(dep.name) {
		return true
	}
	_, p := r.find(dep, cfg, target)
	return p != ""
}

func (r *rawRun) referenceWarnings(out, origins, cfg *Dict, target string) []any {
	warnings := []any{}
	for _, proto := range rawProtos {
		var where *Dict
		if o, ok := origins.M[proto].(*Dict); ok {
			where, _ = o.M["middlewares"].(*Dict)
		}
		mws := rawSection(out, proto, "middlewares")
		if mws == nil {
			continue
		}
		for _, name := range mws.Keys {
			mw, ok := mws.M[name].(*Dict)
			if !ok {
				continue
			}
			type ref struct {
				kind string
				raw  any
			}
			var refs []ref
			if chain, ok := mw.M["chain"].(*Dict); ok {
				for _, x := range rawToList(chain.GetOr("middlewares", nil)) {
					refs = append(refs, ref{"middlewares", x})
				}
			}
			for _, s := range middlewareServiceRefs(mw) {
				refs = append(refs, ref{"services", s})
			}
			for _, rf := range refs {
				missing := fileReference(rf.raw)
				if missing == "" || r.referenceExists(out, cfg, target, rawDep{proto, rf.kind, missing}) {
					continue
				}
				file := pyBasename(target)
				if where != nil {
					if w, ok := where.M[name].(string); ok {
						file = w
					} else if where.Has(name) {
						stop("origin of an odd type")
					}
				}
				warnings = append(warnings, map[string]any{"name": name, "kind": rf.kind, "missing": missing, "file": file})
			}
		}
	}
	return warnings
}

func splitRouteID(id string) (string, string) {
	if cf, name, ok := strings.Cut(id, "::"); ok {
		return name, cf
	}
	return id, ""
}

func (r *rawRun) realpath(p string) string {
	if r.env.Realpath == nil {
		stop("no realpath")
	}
	return r.env.Realpath(p)
}

func (r *rawRun) resolveQuietly(name string) string {
	warn := r.env.Warn
	r.env.Warn = nil
	defer func() { r.env.Warn = warn }()
	return r.resolve(name)
}

func (r *rawRun) resolve(cf string) string {
	s := settings.PyStrip(cf)
	for _, p := range r.env.Paths {
		if s == p || s == pyBasename(p) {
			return p
		}
	}
	if r.env.ActiveDir != "" && !strings.ContainsAny(s, "/\\") {
		if !strings.HasSuffix(s, ".yml") && !strings.HasSuffix(s, ".yaml") {
			s += ".yml"
		}
		candidate := r.env.ActiveDir
		if !strings.HasSuffix(candidate, "/") {
			candidate += "/"
		}
		candidate += s
		base := r.realpath(r.env.ActiveDir)
		if strings.HasPrefix(r.realpath(candidate), base+"/") && (r.env.OwnState == nil || !r.env.OwnState(candidate)) {
			return candidate
		}
	}
	if r.env.Warn != nil {
		r.env.Warn.Printf("Config file not in CONFIG_PATHS: %s", settings.PyRepr(s))
	}
	return ""
}

func protoBlock(cfg *Dict, proto string) *Dict {
	v, ok := cfg.Get(proto)
	if !ok {
		return nil
	}
	d, ok := v.(*Dict)
	if !ok {
		stop("protocol block is not a map")
	}
	return d
}

func subDict(block *Dict, key string) *Dict {
	if block == nil {
		return nil
	}
	v, ok := block.Get(key)
	if !ok {
		return nil
	}
	d, ok := v.(*Dict)
	if !ok {
		stop("section is not a map")
	}
	return d
}

func routersHave(block *Dict, rname string) bool {
	if block == nil {
		return false
	}
	v, ok := block.Get("routers")
	if !ok {
		return false
	}
	switch x := v.(type) {
	case *Dict:
		return x.Has(rname)
	case []any:
		for _, e := range x {
			if s, isStr := e.(string); isStr && s == rname {
				stop("router found in a list")
			}
		}
		return false
	case string:
		if strings.Contains(x, rname) {
			stop("router found in a string")
		}
		return false
	}
	stop("router lookup in a scalar")
	return false
}

func (r *rawRun) view(routeID string) *RawReply {
	env := r.env
	rname, cf := splitRouteID(routeID)
	scan := env.Paths
	if t := r.listed(cf); t != "" {
		scan = []string{t}
	}
	for _, p := range scan {
		f := r.load(p)
		if f.raises {
			stop("load raises")
		}
		r.notAStore(f)
		for _, proto := range r.typesHere() {
			block := protoBlock(f.data, proto)
			if !routersHave(block, rname) {
				continue
			}
			return r.get(f, proto, block, subDict(block, "routers"), rname)
		}
	}
	return env.notFound(map[string]any{"error": env.T.Gettext("Route not found")})
}

func (r *rawRun) get(f *rawFile, proto string, block, routers *Dict, rname string) *RawReply {
	router, ok := routers.M[rname].(*Dict)
	if !ok {
		stop("router is not a map")
	}
	svcName := router.GetOr("service", rname)
	services := subDict(block, "services")
	var svc any
	if services != nil {
		svc = services.M[svcKey(svcName)]
	}
	out := newOut()
	pd, pn := out.child(out.data, out.root, proto)
	rd, rn := out.child(pd, pn, "routers")
	quietSpan(f.doc, proto, "routers", rname)
	r.noComments(f, rawDep{proto, "routers", rname})
	out.put(rd, rn, yamlrt.NewKey(rname), router.Copy(), shallowMap(r.node(f.path, proto, "routers", rname)))
	if svc != nil {
		sname, ok := svcName.(string)
		if !ok {
			stop("service name is not text")
		}
		sd, isMap := svc.(*Dict)
		if !isMap {
			stop("service is not a map")
		}
		var key *yaml.Node
		if router.Has("service") {
			key = valueKey(r.node(f.path, proto, "routers", rname, "service"))
			if strings.Contains(sname, "@") {
				key = yamlrt.NewKey(svcKey(sname))
			}
		} else {
			key = yamlrt.NewKey(rname)
		}
		quietSpan(f.doc, proto, "services", svcKey(sname))
		r.noComments(f, rawDep{proto, "services", svcKey(sname)})
		sv, sn := out.child(pd, pn, "services")
		out.put(sv, sn, key, sd.Copy(), shallowMap(r.node(f.path, proto, "services", svcKey(sname))))
	}
	origins := r.addDependencies(out, f, proto, router, svc)
	merged := yamlrt.Merged(r.docs()...)
	text := string(merged.Dump(out.root))
	checkWidth(text)
	if len(f.tmpl) > 0 {
		restored, ok := yamlrt.NewRestorer(f.tmpl).RestoreLimited(text, MaxFileBytes)
		if !ok {
			stop("restore too large")
		}
		text = restored
	}
	return &RawReply{Status: 200, Outcome: RawShown, Body: map[string]any{
		"raw": text, "configFile": pyBasename(f.path), "proto": proto,
		"origins": Plain(origins), "fingerprints": r.fingerprints(origins, f.path),
		"warnings": r.referenceWarnings(out.data, origins, f.data, f.path),
	}}
}

func (r *rawRun) docs() []*yamlrt.Doc {
	keys := make([]string, 0, len(r.files))
	for k := range r.files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []*yamlrt.Doc
	for _, k := range keys {
		if d := r.files[k].doc; d != nil {
			out = append(out, d)
		}
	}
	return out
}

func (r *rawRun) addDependencies(out *outTree, f *rawFile, proto string, router *Dict, svc any) *Dict {
	origins := NewDict()
	for _, dep := range dependencyNames(proto, router, svc) {
		defined, path := r.find(dep, f.data, f.path)
		if path == "" {
			continue
		}
		dd, ok := defined.(*Dict)
		if !ok {
			stop("definition is not a map")
		}
		src := r.load(path)
		quietSpan(src.doc, dep.scope, dep.kind, dep.name)
		r.noComments(src, dep)
		sd, sn := out.child(out.data, out.root, dep.scope)
		kd, kn := out.child(sd, sn, dep.kind)
		if kd.Has(dep.name) {
			stop("dependency listed twice")
		}
		out.put(kd, kn, yamlrt.NewKey(dep.name), dd.Copy(), shallowMap(r.node(path, dep.scope, dep.kind, dep.name)))
		ov, _ := origins.Get(dep.scope)
		osd, _ := ov.(*Dict)
		if osd == nil {
			osd = NewDict()
			origins.Set(dep.scope, osd)
		}
		ok2, _ := osd.Get(dep.kind)
		okd, _ := ok2.(*Dict)
		if okd == nil {
			okd = NewDict()
			osd.Set(dep.kind, okd)
		}
		okd.Set(dep.name, pyBasename(path))
	}
	return origins
}

const maxLineWidth = 4000

func checkWidth(text string) {
	col := 0
	for _, r := range text {
		if r == '\n' {
			col = 0
			continue
		}
		col++
		if col > maxLineWidth {
			stop("line wider than the ruamel width")
		}
	}
}
