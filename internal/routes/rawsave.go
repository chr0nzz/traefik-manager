package routes

import (
	"context"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

type RawSaveInput struct {
	File         string
	Protocol     string
	Content      string
	ApplyRename  bool
	ApplyShared  bool
	Fingerprints any
}

type rawChange struct {
	dep   rawDep
	path  string
	file  string
	value any
}

type userText struct {
	data      any
	doc       *yamlrt.Doc
	originals []string
	src       *yamlrt.Source
	entries   map[rawDep]*userEntry
	order     []*userEntry
}

var userTemplate = regexp.MustCompile(`\{\{[^}]*\}\}`)

const userPrefix = "__TM_USER_"

func parseUserText(ctx context.Context, budget *Budget, content string) *userText {
	if strings.ContainsAny(content, "\r\ufeff") || strings.Contains(content, "TM_USER_") ||
		strings.Contains(content, "TM_TEMPLATE_") || strings.Contains(content, "__TM_") {
		stop("user text form")
	}
	u := &userText{}
	sanitized := userTemplate.ReplaceAllStringFunc(content, func(m string) string {
		k := userPrefix + strconv.Itoa(len(u.originals)) + "__"
		u.originals = append(u.originals, m)
		return k
	})
	for _, r := range sanitized {
		if !printable(r) {
			stop("not printable")
		}
	}
	docNode, prepaid, ok := countedDocument(budget, sanitized)
	if !ok || ctx.Err() != nil {
		stop("user text not one document")
	}
	if docNode.Kind == 0 || len(docNode.Content) == 0 {
		if settings.UnusualText(sanitized) != "" {
			stop("unusual text")
		}
		return u
	}
	if settings.UnusualYAML(sanitized, docNode) != "" {
		stop("unusual yaml")
	}
	root := docNode.Content[0]
	plainTree(root)
	c := &converter{ctx: ctx, restorer: yamlrt.NewRestorer(nil), budget: 2*len(sanitized) + 1<<20, req: budget, prepaid: prepaid}
	u.data = c.value(root, 0)
	if c.dup || ctx.Err() != nil {
		stop("duplicate keys in user text")
	}
	d, err := yamlrt.Parse([]byte(sanitized))
	if err != nil || d.Root == nil {
		stop("yamlrt refused user text")
	}
	u.doc = d
	return u
}

func (u *userText) value(s string) string {
	out, ok := u.restore(s)
	if !ok {
		stop("restored user templates too large")
	}
	return out
}

func (u *userText) restore(s string) (string, bool) {
	if len(u.originals) == 0 || !strings.Contains(s, userPrefix) {
		return s, true
	}
	var b strings.Builder
	last := 0
	for from := 0; ; {
		i := strings.Index(s[from:], userPrefix)
		if i < 0 {
			break
		}
		start := from + i
		j := start + len(userPrefix)
		k := j
		for k < len(s) && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		from = start + 1
		if k == j || k-j > 9 || !strings.HasPrefix(s[k:], "__") {
			continue
		}
		n, _ := strconv.Atoi(s[j:k])
		if n >= len(u.originals) || strconv.Itoa(n) != s[j:k] {
			continue
		}
		b.WriteString(s[last:start])
		b.WriteString(u.originals[n])
		last = k + 2
		from = last
		if b.Len() > yamlrt.MaxRestoreBytes {
			return "", false
		}
	}
	b.WriteString(s[last:])
	if b.Len() > yamlrt.MaxRestoreBytes {
		return "", false
	}
	return b.String(), true
}

func plainValue(v any, restore func(string) string) any {
	switch x := v.(type) {
	case *Dict:
		out := NewDict()
		for _, k := range x.Keys {
			out.Set(k, plainValue(x.M[k], restore))
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = plainValue(e, restore)
		}
		return out
	case string:
		return restore(x)
	}
	return v
}

func fileRestorer(tmpl map[string]string) func(string) string {
	if len(tmpl) == 0 {
		return func(s string) string { return s }
	}
	r := yamlrt.NewRestorer(tmpl)
	return func(s string) string {
		out, ok := r.RestoreLimited(s, MaxFileBytes)
		if !ok {
			stop("restore too large")
		}
		return out
	}
}

func svcOf(data *Dict, proto string, router *Dict, rname string) any {
	return rawSection(data, proto, "services").GetOr(svcKey(router.GetOr("service", rname)), nil)
}

func (r *rawRun) renamedShared(newData, cfg *Dict, target string) (string, string) {
	pairs := [][2]string{{"http", "middlewares"}, {"tcp", "middlewares"}, {"http", "serversTransports"}, {"tcp", "serversTransports"}}
	for _, pk := range pairs {
		scope, kind := pk[0], pk[1]
		present := rawSection(newData, scope, kind)
		routers := rawSection(newData, scope, "routers")
		if routers == nil {
			continue
		}
		undefined := -1
		for _, rn := range routers.Keys {
			router, ok := routers.M[rn].(*Dict)
			if !ok {
				continue
			}
			svc := svcOf(newData, scope, router, rn)
			for _, dep := range dependencyNames(scope, router, svc) {
				r.spend(1)
				if dep.kind != kind || dep.scope != scope || present.Has(dep.name) {
					continue
				}
				_, path := r.find(dep, cfg, target)
				if path == "" || samePath(path, target) || present == nil {
					continue
				}
				if undefined < 0 {
					undefined = 0
					for _, cand := range present.Keys {
						if _, where := r.find(rawDep{scope, kind, cand}, cfg, target); where == "" {
							undefined = 1
							break
						}
					}
				}
				if undefined == 1 {
					return dep.name, pyBasename(path)
				}
			}
		}
	}
	return "", ""
}

const usersShown = 10

func usedBy(routes []string) map[string]any {
	shown := routes
	if len(shown) > usersShown {
		shown = shown[:usersShown]
	}
	list := make([]any, len(shown))
	for i, r := range shown {
		list[i] = r
	}
	return map[string]any{"count": len(routes), "routes": list}
}

func (r *rawRun) renamedCopy(newData, cfg *Dict, target, routeName string, u *userText) map[string]any {
	for _, proto := range []string{"http", "tcp"} {
		oldRouters := rawSection(cfg, proto, "routers")
		newRouters := rawSection(newData, proto, "routers")
		if newRouters == nil {
			continue
		}
		for _, name := range newRouters.Keys {
			newRouter, ok1 := newRouters.M[name].(*Dict)
			oldRouter, ok2 := oldRouters.GetOr(name, nil).(*Dict)
			if !ok1 || !ok2 {
				continue
			}
			kept := map[rawDep]bool{}
			for _, d := range dependencyNames(proto, newRouter, svcOf(newData, proto, newRouter, name)) {
				kept[d] = true
			}
			for _, d := range dependencyNames(proto, oldRouter, svcOf(cfg, proto, oldRouter, name)) {
				if kept[d] || (d.kind != "middlewares" && d.kind != "serversTransports") {
					continue
				}
				oldBody, oldPath := r.find(d, cfg, target)
				if oldBody == nil {
					continue
				}
				there := plainValue(oldBody, fileRestorer(r.load(oldPath).tmpl))
				cands := rawSection(newData, d.scope, d.kind)
				if cands == nil {
					continue
				}
				for _, cand := range cands.Keys {
					r.spend(1)
					if cand == d.name {
						continue
					}
					if _, where := r.find(rawDep{d.scope, d.kind, cand}, cfg, target); where != "" {
						continue
					}
					if !pyEq(r.userPlain(u, d.scope, d.kind, cand, cands.M[cand]), there) {
						continue
					}
					others := shownUsers(slices.DeleteFunc(slices.Clone(r.routeUsers(d)), func(u routeUser) bool { return !u.disabled && u.name == routeName }))
					return map[string]any{"from": d.name, "to": cand, "kind": d.kind, "file": pyBasename(oldPath), "usedBy": usedBy(others)}
				}
			}
		}
	}
	return nil
}

func (r *rawRun) userPlain(u *userText, scope, kind, name string, v any) any {
	if r.plain == nil {
		r.plain = map[rawDep]any{}
	}
	key := rawDep{scope, kind, name}
	if p, ok := r.plain[key]; ok {
		return p
	}
	p := plainValue(v, u.value)
	r.plain[key] = p
	return p
}

func dependencyScopes(data *Dict) [][2]string {
	var out [][2]string
	for _, proto := range rawProtos {
		for _, kind := range []string{"serversTransports", "middlewares"} {
			if rawSection(data, proto, kind).Len() > 0 {
				out = append(out, [2]string{proto, kind})
			}
		}
	}
	if rawSection(data, "tls", "options").Len() > 0 {
		out = append(out, [2]string{"tls", "options"})
	}
	return out
}

func (r *rawRun) sameDefinition(dep rawDep, edited, defined any, path string, u *userText) bool {
	f := r.load(path)
	if !r.text {
		return pyEq(plainValue(edited, u.value), plainValue(defined, fileRestorer(f.tmpl)))
	}
	c, e := r.entry(f, dep)
	return r.sameEntry(u.entries[dep], f, c, e)
}

func (r *rawRun) definedElsewhere(newData, cfg *Dict, target string, u *userText) ([]rawChange, []rawChange) {
	var unchanged, changed []rawChange
	for _, sk := range dependencyScopes(newData) {
		sec := rawSection(newData, sk[0], sk[1])
		for _, name := range sec.Keys {
			edited := sec.M[name]
			dep := rawDep{sk[0], sk[1], name}
			defined, path := r.find(dep, cfg, target)
			if path == "" || samePath(path, target) {
				continue
			}
			c := rawChange{dep: dep, path: path, file: pyBasename(path), value: edited}
			if r.sameDefinition(dep, edited, defined, path, u) {
				unchanged = append(unchanged, c)
			} else {
				changed = append(changed, c)
			}
		}
	}
	return unchanged, changed
}

func (r *rawRun) sharedHere(newData *Dict, f *rawFile, own routeUser, u *userText) []rawChange {
	var out []rawChange
	scopes := dependencyScopes(newData)
	for _, proto := range rawProtos {
		if rawSection(newData, proto, "services").Len() > 0 {
			scopes = append(scopes, [2]string{proto, "services"})
		}
	}
	for _, sk := range scopes {
		sec := rawSection(newData, sk[0], sk[1])
		for _, name := range sec.Keys {
			dep := rawDep{sk[0], sk[1], name}
			defined, ok := rawSection(f.data, dep.scope, dep.kind).Get(name)
			if newDefault := !ok && dep.kind == "options" && name == defaultProfile; newDefault {
				if _, where := r.find(dep, f.data, f.path); where != "" || !r.usersOf(dep, own).others {
					continue
				}
			} else if !ok || defined == nil || r.sameHere(dep, sec.M[name], defined, f, u) || !r.usersOf(dep, own).others {
				continue
			}
			out = append(out, rawChange{dep: dep, path: f.path, file: pyBasename(f.path), value: sec.M[name]})
		}
	}
	return out
}

func (r *rawRun) sameHere(dep rawDep, edited, defined any, f *rawFile, u *userText) bool {
	if r.text && f.src.Section(dep.scope, dep.kind).Entry(dep.name) != nil {
		return r.sameDefinition(dep, edited, defined, f.path, u)
	}
	return pyEq(plainValue(edited, u.value), plainValue(defined, fileRestorer(f.tmpl)))
}

func (r *rawRun) missingReferences(newData, cfg *Dict, target string, untouched []rawChange) []rawDep {
	var missing []rawDep
	skip := map[rawDep]bool{}
	for _, c := range untouched {
		skip[c.dep] = true
	}
	check := func(scope, kind string, raw any) {
		name := fileReference(raw)
		if name == "" || (kind == "options" && name == "default") {
			return
		}
		if r.referenceExists(newData, cfg, target, rawDep{scope, kind, name}) {
			return
		}
		for _, m := range missing {
			if m.kind == kind && m.name == name {
				return
			}
		}
		missing = append(missing, rawDep{scope, kind, name})
	}
	for _, proto := range rawProtos {
		if routers := rawSection(newData, proto, "routers"); routers != nil {
			for _, rn := range routers.Keys {
				router, ok := routers.M[rn].(*Dict)
				if !ok {
					continue
				}
				for _, x := range rawToList(router.GetOr("middlewares", nil)) {
					check(proto, "middlewares", x)
				}
				check(proto, "services", router.GetOr("service", rn))
				if tls, ok := router.M["tls"].(*Dict); ok {
					check("tls", "options", tls.GetOr("options", nil))
				}
			}
		}
		if svcs := rawSection(newData, proto, "services"); svcs != nil {
			for _, sn := range svcs.Keys {
				check(proto, "serversTransports", transportName(svcs.M[sn]))
			}
		}
		if mws := rawSection(newData, proto, "middlewares"); mws != nil {
			for _, mn := range mws.Keys {
				mw, ok := mws.M[mn].(*Dict)
				if !ok || skip[rawDep{proto, "middlewares", mn}] {
					continue
				}
				if chain, ok := mw.M["chain"].(*Dict); ok {
					for _, x := range rawToList(chain.GetOr("middlewares", nil)) {
						check(proto, "middlewares", x)
					}
				}
				for _, s := range middlewareServiceRefs(mw) {
					check(proto, "services", s)
				}
			}
		}
	}
	return missing
}

var missingMessages = map[string]string{
	"middlewares":       "The middleware %(name)s is not defined anywhere. Create it first, or correct the name.",
	"services":          "The service %(name)s is not defined anywhere. Create it first, or correct the name.",
	"serversTransports": "The serversTransport %(name)s is not defined anywhere. Create it first, or correct the name.",
	"options":           "The TLS options %(name)s are not defined anywhere. Create them first, or correct the name.",
}

func (r *rawRun) msg(id string, params ...i18n.Param) string {
	return i18n.Render(&i18n.Spec{ID: id, Params: params}, r.env.T)
}

func p(k string, v any) i18n.Param { return i18n.Param{Key: k, Value: v} }

func conflict(body map[string]any) *RawReply {
	body["ok"] = false
	return &RawReply{Status: 409, Body: body}
}

type RawSaveResult struct {
	Reply  *RawReply
	commit func() *RawReply
	plan   *rawPlan
}

func (r *RawSaveResult) Writes() bool { return r.commit != nil }

func (r *RawSaveResult) Commit() *RawReply {
	if r.commit == nil {
		return r.Reply
	}
	return r.commit()
}

func rawSave(r *rawRun, routeID string, in RawSaveInput) (*RawReply, func() *RawReply) {
	env := r.env
	if settings.PyStrip(in.Content) == "" {
		return r.emptyContent(), nil
	}
	rname, cf := splitRouteID(routeID)
	u := parseUserText(env.Ctx, r.budget, in.Content)
	if len(r.comments(in.Content)) > 0 {
		stop("comments in the user text")
	}
	newData, ok := u.data.(*Dict)
	if !ok {
		return r.invalid("Expected a YAML mapping"), nil
	}
	files, target := r.listed(cf), ""
	named := env.Protocol != ""
	r.pickType(files, rname, newData)
	if files = r.oneFile(cf, rname); (cf != "" || r.env.File != "") && len(files) == 1 {
		target = files[0]
	}
	if target == "" {
		for _, path := range files {
			f := r.load(path)
			if f.raises {
				stop("load raises")
			}
			for _, proto := range r.typesHere() {
				if routersHave(protoBlock(f.data, proto), rname) {
					target = path
					break
				}
			}
			if target != "" {
				break
			}
		}
	}
	if target == "" {
		return env.notFound(map[string]any{"ok": false, "error": env.T.Gettext("Route not found")}), nil
	}
	f := r.load(target)
	if f.raises {
		stop("target raises")
	}
	if f.unmapped {
		return r.notAMap(target), nil
	}
	r.notAStore(f)
	if named && r.routeProto(f.data, rname) == "" {
		return env.notFound(map[string]any{"ok": false, "error": env.T.Gettext("Route not found")}), nil
	}
	if u.doc != nil {
		onlyRouteSections(newData, u.doc.Root, u.value)
	}
	reply, elsewhere, changed := r.decide(newData, f, rname, u, in)
	if reply != nil {
		return reply, nil
	}
	plan := r.edit(f, rname, newData, u, elsewhere, changed)
	return nil, r.commit(plan, r.preflight(plan), rname, target)
}

func (r *rawRun) comments(text string) map[string]int {
	if !strings.Contains(text, "#") {
		return nil
	}
	src, p := yamlrt.ParseSource(text, yamlrt.NewTextHider(), r.charge)
	if p != nil {
		stop("comments cannot be counted")
	}
	return src.CommentCount()
}

func (r *rawRun) keptComments(f *rawFile, out []byte) []byte {
	now := r.comments(string(out))
	for text, n := range r.comments(f.text) {
		if now[text] != n {
			stop("a comment would be lost")
		}
	}
	return out
}

func (r *rawRun) hasRoute(f *rawFile, proto, name, shown string) bool {
	routers := rawSection(f.data, proto, "routers")
	if name == shown {
		return routers.Has(name)
	}
	r.spend(routers.Len())
	restore := fileRestorer(f.tmpl)
	for _, k := range routers.keys() {
		if restore(k) == shown {
			return true
		}
	}
	return false
}

func (r *rawRun) freeNames(newData *Dict, f *rawFile, rname string, u *userText) {
	own := r.routeProto(f.data, rname)
	for _, proto := range rawProtos {
		for _, name := range rawSection(newData, proto, "routers").keys() {
			if name == rname && proto == own {
				continue
			}
			shown := u.value(name)
			if file := r.disabledIn(proto, shown); file != "" {
				refuse("raw_route_taken", map[string]any{"name": shown, "file": file})
			}
			for _, path := range append([]string{f.path}, r.env.Paths...) {
				o := r.load(path)
				r.spend(1)
				if o.raises || o.refused != nil {
					refuse("raw_name_unchecked", map[string]any{"name": shown, "file": pyBasename(path)})
				}
				if r.hasRoute(o, proto, name, shown) {
					refuse("raw_route_taken", map[string]any{"name": shown, "file": pyBasename(path)})
				}
			}
		}
	}
}

func (r *rawRun) disabledIn(proto, name string) (file string) {
	disabled := plainDict(r.env.Disabled)
	r.spend(disabled.Len())
	for _, key := range disabled.keys() {
		agent, id := snapshotScope(key)
		if agent != "" || disabledRouterName(id) != name {
			continue
		}
		snap := asDict(disabled.M[key])
		if kind, _ := ownRef(snap.GetOr("protocol", "http")); orText(kind, "http") != proto {
			continue
		}
		if file, _ = ownRef(snap.GetOr("configFile", nil)); file == "" {
			file, _ = splitID(id)
		}
		if file = pyBasename(file); file == "" {
			file = i18n.SettingsFile()
		}
		return file
	}
	return ""
}

func (r *rawRun) decide(newData *Dict, f *rawFile, rname string, u *userText, in RawSaveInput) (*RawReply, []rawChange, []rawChange) {
	cfg, target := f.data, f.path
	r.freeNames(newData, f, rname, u)
	if name, file := r.renamedShared(newData, cfg, target); name != "" {
		return conflict(map[string]any{"renamed": name,
			"error": r.msg("Renaming %(name)s here would leave it behind in %(file)s. Rename it on the Middlewares tab.", p("name", name), p("file", file))}).
			coded("shared_definition_renamed", map[string]any{"name": name, "file": file}), nil, nil
	}
	if copied := r.renamedCopy(newData, cfg, target, rname, u); copied != nil && !in.ApplyRename {
		return conflict(map[string]any{"renamedCopy": copied}).
			coded("raw_copy_confirm", map[string]any{"from": copied["from"], "to": copied["to"], "file": copied["file"]}), nil, nil
	}
	elsewhere, changed := r.definedElsewhere(newData, cfg, target, u)
	for _, c := range changed {
		if !accessible(c.path, wOK) {
			return conflict(map[string]any{"readOnly": c.file,
				"error": r.msg("%(name)s is defined in %(file)s, which is read-only here.", p("name", c.dep.name), p("file", c.file))}).
				coded("shared_definition_read_only", map[string]any{"name": c.dep.name, "file": c.file}), nil, nil
		}
	}
	if len(changed) > 0 {
		sent, isMap := in.Fingerprints.(yamlrt.Map)
		if !isMap && truthy(in.Fingerprints) {
			return r.staleReply(changed[0].file), nil, nil
		}
		for _, c := range changed {
			was, _ := sent.Get(c.file)
			if !settings.Truthy(was) {
				continue
			}
			if s, ok := was.(string); ok && s == fingerprint(c.path) {
				continue
			}
			return r.staleReply(c.file), nil, nil
		}
	}
	if missing := r.missingReferences(newData, cfg, target, elsewhere); len(missing) > 0 {
		if !r.text && strings.Contains(missing[0].name, "__TM_") {
			stop("missing reference with a template")
		}
		for _, path := range r.env.Paths {
			if o := r.load(path); o.raises || o.refused != nil {
				refuse("raw_reference_unknown", map[string]any{"name": missing[0].name, "file": pyBasename(path)})
			}
		}
		list := make([]any, len(missing))
		for i, m := range missing {
			list[i] = map[string]any{"kind": m.kind, "name": m.name}
		}
		return conflict(map[string]any{"error": r.msg(missingMessages[missing[0].kind], p("name", missing[0].name)),
			"missingReferences": list}).coded(missingCodes[missing[0].kind], map[string]any{"name": missing[0].name}), nil, nil
	}
	ask, own := changed, routeUser{proto: r.routeProto(cfg, rname), name: rname, file: target}
	if !in.ApplyShared {
		ask = append(slices.Clone(changed), r.sharedHere(newData, f, own, u)...)
	}
	if len(ask) > 0 && !in.ApplyShared {
		prompt := make([]any, len(ask))
		for i, c := range ask {
			prompt[i] = map[string]any{"name": c.dep.name, "kind": c.dep.kind, "file": c.file, "usedBy": usedBy(r.usersOf(c.dep, own).names)}
		}
		return conflict(map[string]any{"needsConfirm": true, "sharedChanges": prompt}).
			coded("raw_shared_confirm", map[string]any{"name": ask[0].dep.name, "file": ask[0].file}), nil, nil
	}
	return nil, elsewhere, changed
}

func (r *rawRun) staleReply(file string) *RawReply {
	return conflict(map[string]any{"stale": file,
		"error": r.msg("%(file)s changed on disk since this editor opened. Reopen it and make the change again.", p("file", file))}).
		coded("shared_file_changed", map[string]any{"file": file})
}

func (r *rawRun) notAMap(path string) *RawReply {
	msg := r.unreadableMsg(path)
	return conflict(map[string]any{"error": msg, "message": msg}).coded("raw_not_a_map", map[string]any{"file": pyBasename(path)})
}

var missingCodes = map[string]string{
	"middlewares":       "middleware_not_defined",
	"services":          "service_not_defined",
	"serversTransports": "transport_not_defined",
	"options":           "tls_options_not_defined",
}

type editDoc struct {
	f        *rawFile
	data     *Dict
	doc      *yamlrt.Doc
	spans    map[string][2]int
	last     string
	dirty    map[string]bool
	appended bool
	entity   bool
}

func newEditDoc(f *rawFile) *editDoc {
	e := &editDoc{f: f, data: f.data, doc: f.doc, spans: map[string][2]int{}, dirty: map[string]bool{}}
	root := f.doc.Root
	if root == nil || root.Kind != yaml.MappingNode {
		stop("document root")
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		k := root.Content[i].Value
		e.spans[k] = [2]int{root.Content[i].Line, nextEntryLine(root, i)}
		e.last = k
	}
	return e
}

func (e *editDoc) root() *yaml.Node { return e.doc.Root }

func (e *editDoc) setdefault(d *Dict, n *yaml.Node, key, top string) (*Dict, *yaml.Node) {
	if v, ok := d.Get(key); ok {
		vd, isDict := v.(*Dict)
		if !isDict {
			stop("setdefault on a value that is not a map")
		}
		vn := yamlrt.Lookup(n, key)
		if vn == nil || vn.Kind != yaml.MappingNode {
			stop("node out of step")
		}
		return vd, vn
	}
	nd, nn := NewDict(), yamlrt.NewMapping()
	d.Set(key, nd)
	n.Content = append(n.Content, yamlrt.NewKey(key), nn)
	if n == e.root() {
		e.appended = true
	}
	e.dirty[top] = true
	return nd, nn
}

func (e *editDoc) update(d *Dict, n *yaml.Node, src *Dict, srcNode *yaml.Node, top string) {
	if srcNode == nil || srcNode.Kind != yaml.MappingNode {
		stop("user node out of step")
	}
	for _, k := range src.Keys {
		i := mappingIndex(srcNode, k)
		if i < 0 {
			stop("user key out of step")
		}
		d.Set(k, src.M[k])
		if err := e.doc.SetNode(n, srcNode.Content[i], srcNode.Content[i+1]); err != nil {
			stop("set node")
		}
		e.dirty[top] = true
	}
}

func (e *editDoc) remove(d *Dict, n *yaml.Node, key, top string) {
	if !d.Has(key) {
		return
	}
	d.Delete(key)
	if !e.doc.Delete(n, key) {
		stop("node out of step")
	}
	e.dirty[top] = true
}

func mappingIndex(m *yaml.Node, key string) int {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return i
		}
	}
	return -1
}

func (e *editDoc) strip() {
	root := e.root()
	for _, proto := range rawProtos {
		v, ok := e.data.Get(proto)
		if !ok {
			continue
		}
		block, isDict := v.(*Dict)
		if !isDict {
			stop("strip of a block that is not a map")
		}
		bn := yamlrt.Lookup(root, proto)
		for _, s := range []string{"routers", "services", "middlewares", "serversTransports"} {
			if sv, ok := block.Get(s); ok && !truthy(sv) {
				e.remove(block, bn, s, proto)
			}
		}
		if block.Len() == 0 {
			e.remove(e.data, root, proto, proto)
		}
	}
	if tls, ok := e.data.M["tls"].(*Dict); ok {
		tn := yamlrt.Lookup(root, "tls")
		for _, s := range []string{"options", "certificates", "stores"} {
			if sv, ok := tls.Get(s); ok && !truthy(sv) {
				e.remove(tls, tn, s, "tls")
			}
		}
		if tls.Len() == 0 {
			e.remove(e.data, root, "tls", "tls")
		}
	}
}

func (e *editDoc) checkNotes() {
	if !e.doc.HasNotes() {
		return
	}
	if len(e.root().Content) == 0 {
		stop("document emptied with comments")
	}
	if e.entity && !e.doc.OddNotes() {
		return
	}
	for top := range e.dirty {
		if sp, ok := e.spans[top]; ok && e.doc.NotesIn(sp[0], sp[1]) {
			stop("comments in an edited section")
		}
	}
	if e.appended && e.last != "" {
		sp := e.spans[e.last]
		if e.doc.NotesIn(sp[0], sp[1]) {
			stop("comments before an appended section")
		}
	}
}

func (e *editDoc) text(u *userText) []byte {
	e.checkNotes()
	e.doc.Adopt(u.doc)
	plain, err := e.doc.BytesWith(nil)
	if err != nil {
		stop("dump failed")
	}
	checkWidth(string(plain))
	b, err := e.doc.BytesWith(e.f.tmpl)
	if err != nil {
		stop("restored templates too large")
	}
	out, ok := u.restore(string(b))
	if !ok {
		stop("restored user templates too large")
	}
	return []byte(out)
}

type rawWrite struct {
	path     string
	data     []byte
	log      string
	noBackup bool
	print    string
	known    bool
}

type rawPlan struct {
	writes []rawWrite
}

func userSection(u *userText, scope, kind string) *yaml.Node {
	n := u.doc.Path(scope, kind)
	if n == nil || n.Kind != yaml.MappingNode {
		stop("user section out of step")
	}
	return n
}

func (r *rawRun) edit(f *rawFile, rname string, newData *Dict, u *userText, elsewhere, changed []rawChange) *rawPlan {
	if u.doc == nil || u.doc.HasNotes() {
		stop("comments in the user text")
	}
	nodes := map[rawDep][2]*yaml.Node{}
	for _, c := range append(append([]rawChange{}, elsewhere...), changed...) {
		sec := rawSection(newData, c.dep.scope, c.dep.kind)
		if sec.Has(c.dep.name) {
			sn := userSection(u, c.dep.scope, c.dep.kind)
			i := mappingIndex(sn, c.dep.name)
			if i < 0 {
				stop("user node out of step")
			}
			nodes[c.dep] = [2]*yaml.Node{sn.Content[i], sn.Content[i+1]}
			sec.Delete(c.dep.name)
			u.doc.Delete(sn, c.dep.name)
		}
	}
	plan := &rawPlan{}
	paths := map[string]bool{}
	for _, c := range changed {
		paths[c.path] = true
	}
	ordered := make([]string, 0, len(paths))
	for k := range paths {
		ordered = append(ordered, k)
	}
	sort.Strings(ordered)
	for _, path := range ordered {
		sf := r.load(path)
		if sf.raises || sf.unmapped {
			stop("shared file raises")
		}
		e := newEditDoc(sf)
		for _, c := range changed {
			if c.path != path {
				continue
			}
			holder, hn := e.setdefault(e.data, e.root(), c.dep.scope, c.dep.scope)
			kd, kn := e.setdefault(holder, hn, c.dep.kind, c.dep.scope)
			vn, ok := nodes[c.dep]
			if !ok {
				stop("shared value node")
			}
			kd.Set(c.dep.name, c.value)
			if err := e.doc.SetNode(kn, vn[0], vn[1]); err != nil {
				stop("set node")
			}
			e.dirty[c.dep.scope] = true
		}
		e.strip()
		plan.writes = append(plan.writes, rawWrite{path: path, print: sf.print, known: true, data: r.keptComments(sf, e.text(u)), log: "Shared definitions written to " + path + " from a route raw save"})
	}
	e := newEditDoc(f)
	root := e.root()
	for _, proto := range r.typesHere() {
		block := protoBlock(e.data, proto)
		if block == nil {
			continue
		}
		bn := yamlrt.Lookup(root, proto)
		routers := subDict(block, "routers")
		old, had := routers.Get(rname)
		if had {
			e.remove(routers, yamlrt.Lookup(bn, "routers"), rname, proto)
		}
		if truthy(old) {
			od, ok := old.(*Dict)
			if !ok {
				stop("old router is not a map")
			}
			services := subDict(block, "services")
			svc := svcKey(od.GetOr("service", rname))
			if strings.Contains(svc, "__TM_") {
				stop("service name with a template")
			}
			if services.Has(svc) && (rawSection(newData, proto, "services").Has(svc) || !r.serviceStays(f.path, proto, svc, rname, newData)) {
				e.remove(services, yamlrt.Lookup(bn, "services"), svc, proto)
			}
		}
		if had {
			break
		}
	}
	for _, proto := range rawProtos {
		np := newData.GetOr(proto, nil)
		if !truthy(np) {
			continue
		}
		npd, ok := np.(*Dict)
		if !ok {
			stop("user protocol block is not a map")
		}
		unode := u.doc.Path(proto)
		section, sn := e.setdefault(e.data, root, proto, proto)
		for _, s := range []string{"routers", "services"} {
			v := npd.GetOr(s, nil)
			if !truthy(v) {
				continue
			}
			vd, ok := v.(*Dict)
			if !ok {
				stop("user section is not a map")
			}
			td, tn := e.setdefault(section, sn, s, proto)
			e.update(td, tn, vd, yamlrt.Lookup(unode, s), proto)
		}
		for _, s := range []string{"serversTransports", "middlewares"} {
			v := npd.GetOr(s, nil)
			if !truthy(v) {
				continue
			}
			vd, ok := v.(*Dict)
			if !ok {
				stop("user section is not a map")
			}
			td, tn := e.setdefault(section, sn, s, proto)
			e.update(td, tn, vd, yamlrt.Lookup(unode, s), proto)
		}
	}
	if tv := newData.GetOr("tls", nil); truthy(tv) {
		td, ok := tv.(*Dict)
		if !ok {
			stop("user tls is not a map")
		}
		if ov := td.GetOr("options", nil); truthy(ov) {
			od, ok := ov.(*Dict)
			if !ok {
				stop("user tls options is not a map")
			}
			tls, tn := e.setdefault(e.data, root, "tls", "tls")
			opts, on := e.setdefault(tls, tn, "options", "tls")
			e.update(opts, on, od, u.doc.Path("tls", "options"), "tls")
		}
	}
	e.strip()
	plan.writes = append(plan.writes, rawWrite{path: f.path, print: f.print, known: true, data: r.keptComments(f, e.text(u))})
	return plan
}
