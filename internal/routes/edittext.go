package routes

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/agenterrors"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

const (
	entryDepth = 2
	sourceKey  = "source"
	savedCopy  = "The saved copy of the disabled route %(name)s in manager.yml cannot be used, so nothing was saved. Delete that route, or correct it in manager.yml"
	otherName  = "This agent has one config file, %(file)s, and does not say whether it can hold others, so nothing was saved. Choose %(file)s, or update the agent"
	noDomain   = "Choose a domain, or write a rule"
	whyShape   = "shape"
)

type seenAgent struct{ cfgs *AgentConfigs }

func (e *EditEnv) again() *EditEnv {
	env := *e
	raw := *e.Raw
	env.Raw = &raw
	return &env
}

func needsText(names []string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return yamlrt.HasTemplate(n) || strings.Contains(n, markerText) })
}

func (e *EditEnv) attempt(run func(er *editRun) *EditResult, names ...string) (*EditResult, error) {
	limit, mark := orNew(e.Raw.Budget).Left(), 0
	if e.Raw.Held != nil {
		mark = e.Raw.Held()
	}
	seen := &seenAgent{}
	if !e.onlyText && !needsText(names) {
		env := e.again()
		env.Raw.Budget, env.seen = NewBudgetOf(limit), seen
		var res *EditResult
		ref, b := bailed(func() {
			er := newEditRun(env)
			res = er.keepTexts(run(er))
		})
		if ref == nil && b == nil {
			return res, nil
		}
		if b != nil && b.body || env.Raw.Ctx != nil && env.Raw.Ctx.Err() != nil {
			return nil, b.err()
		}
		if e.Raw.Rewind != nil {
			e.Raw.Rewind(mark)
		}
	}
	env := e.again()
	env.Raw = env.Raw.forEditor()
	env.Raw.Budget, env.seen = NewBudgetOf(limit), seen
	var res *EditResult
	var er *editRun
	ref, b := bailed(func() {
		er = newTextEditRun(env)
		for _, name := range names {
			if er.name == "" {
				er.name = name
			}
		}
		res = er.keepTexts(run(er))
	})
	switch {
	case ref != nil:
		if ref.told != nil {
			return ref.told, nil
		}
		return er.turnedDown(*ref), nil
	case b != nil && b.body:
		return nil, b.err()
	case b != nil:
		return er.unfit(b.why), nil
	}
	return res, nil
}

func (er *editRun) keptText(old, now yamlrt.Map, names map[string][2]string) yamlrt.Map {
	own, _ := mapGet(old, sourceKey, nil).(yamlrt.Map)
	if len(own) == 0 {
		return now
	}
	next := map[string]string{}
	for _, part := range []string{"router", "service"} {
		text, _ := mapGet(own, part, "").(string)
		was, okWas := looseValue(mapGet(old, part, nil)).(yamlrt.Map)
		is, okIs := looseValue(mapGet(now, part, nil)).(yamlrt.Map)
		if text == "" || !okWas || !okIs || len(is) == 0 || len(text) > MaxFileBytes {
			continue
		}
		if yamlrt.SameValue(was, is) && names[part][0] == names[part][1] {
			next[part] = text
			continue
		}
		src, bad := yamlrt.ParseSource(text, yamlrt.NewTextHider(), er.r.charge)
		if bad != nil {
			continue
		}
		before := yamlrt.Map{{Key: names[part][0], Value: was}}
		if have, ok := src.Values(er.r.budget.valueRoom()); !ok || !yamlrt.SameValue(have, before) {
			continue
		}
		if text, bad := src.Patch(before, yamlrt.Map{{Key: names[part][1], Value: is}}, yamlrt.PatchOptions{Limit: er.r.budget.valueRoom(), Charge: er.r.charge}); bad == nil {
			next[part] = text
		}
	}
	out := yamlrt.Map{}
	for _, it := range now {
		if it.Key != sourceKey {
			out = append(out, it)
		}
	}
	return withSource(out, next["router"], next["service"])
}

func routeNames(key string, snap yamlrt.Map) map[string]string {
	_, id := snapshotScope(key)
	name := disabledRouterName(id)
	router, _ := mapGet(snap, "router", nil).(yamlrt.Map)
	service, _ := mapGet(router, "service", name).(string)
	return map[string]string{"router": name, "service": svcKey(service)}
}

func (er *editRun) keepTexts(res *EditResult) *EditResult {
	if !res.SaveDisabled {
		return res
	}
	kept := map[string]yamlrt.Map{}
	for _, it := range er.env.Disabled {
		if old, ok := it.Value.(yamlrt.Map); ok && mapGet(old, sourceKey, nil) != nil {
			kept[it.Key] = old
		}
	}
	for i, it := range res.DisabledAfter {
		old, there := kept[it.Key]
		now, ok := it.Value.(yamlrt.Map)
		if !there || !ok || mapGet(now, sourceKey, nil) == nil || yamlrt.SameValue(looseValue(old), looseValue(now)) {
			continue
		}
		res.DisabledAfter[i].Value = er.keptText(old, now, namePairs(routeNames(it.Key, old), routeNames(it.Key, now)))
	}
	return res
}

func namePairs(a, b map[string]string) map[string][2]string {
	return map[string][2]string{"router": {a["router"], b["router"]}, "service": {a["service"], b["service"]}}
}

func bailed(f func()) (ref *refusal, b *bail) {
	defer func() {
		switch v := recover().(type) {
		case nil:
		case refusal:
			ref = &v
		case bail:
			b = &v
		default:
			panic(v)
		}
	}()
	f()
	return nil, nil
}

func newTextEditRun(env *EditEnv) *editRun {
	r := newTextRun(env.Raw)
	r.typed = true
	er := &editRun{r: r, env: env, edits: map[*rawFile]*editDoc{}, text: true, extra: map[*rawFile]*yamlrt.PatchOptions{}}
	er.disabled, er.ledger = looseDict(env.Disabled), looseDict(env.Ledger)
	return er
}

func looseDict(m yamlrt.Map) *Dict { return FromPlain(looseValue(m)).(*Dict) }

func looseValue(v any) any {
	switch x := v.(type) {
	case yamlrt.Map:
		out := make(yamlrt.Map, len(x))
		for i, it := range x {
			out[i] = yamlrt.Item{Key: it.Key, Value: looseValue(it.Value)}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = looseValue(e)
		}
		return out
	case nil, bool, int, int64, float64, string, json.Number:
		return x
	}
	return settings.PyStr(v)
}

func emptyValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case yamlrt.Map:
		return len(x) == 0
	case []any:
		return len(x) == 0
	}
	return false
}

func normalSections(m yamlrt.Map) yamlrt.Map {
	out := make(yamlrt.Map, len(m))
	for i, it := range m {
		for _, ps := range protoSections {
			if ps.proto != it.Key {
				continue
			}
			if it.Value == nil {
				it.Value = yamlrt.Map{}
			}
			block, ok := it.Value.(yamlrt.Map)
			if !ok {
				break
			}
			next := slices.Clone(block)
			for j := range next {
				if next[j].Value == nil && slices.Contains(ps.sections, next[j].Key) {
					next[j].Value = yamlrt.Map{}
				}
			}
			it.Value = next
		}
		out[i] = it
	}
	return out
}

func tidySections(before, now yamlrt.Map) yamlrt.Map {
	out := yamlrt.Map{}
	for _, it := range now {
		block, ok := it.Value.(yamlrt.Map)
		i := slices.IndexFunc(protoSections, func(p struct {
			proto    string
			sections []string
		}) bool {
			return p.proto == it.Key
		})
		if !ok || i < 0 {
			out = append(out, it)
			continue
		}
		was, had := before.Get(it.Key)
		wasBlock, _ := was.(yamlrt.Map)
		next := yamlrt.Map{}
		for _, s := range block {
			old, there := wasBlock.Get(s.Key)
			if emptyValue(s.Value) && (slices.Contains(protoSections[i].sections, s.Key) || s.Key == "certificates") && !(there && emptyValue(old)) {
				continue
			}
			next = append(next, s)
		}
		if len(next) > 0 || had && emptyValue(was) {
			out = append(out, yamlrt.Item{Key: it.Key, Value: next})
		}
	}
	return out
}

func (r *rawRun) typedValues(f *rawFile) {
	m, ok := f.src.Values(r.budget.valueRoom())
	if !ok {
		stop(whyValues)
	}
	r.budget.spend(2 * valueCost * countValues(m))
	f.before = normalSections(m)
	f.data = FromPlain(f.before).(*Dict)
	doc, err := yamlrt.DocOf(f.before)
	if err != nil {
		stop("value node")
	}
	f.doc = doc
}

func countValues(v any) int {
	n := 1
	switch x := v.(type) {
	case yamlrt.Map:
		for _, it := range x {
			n += countValues(it.Value)
		}
	case []any:
		for _, e := range x {
			n += countValues(e)
		}
	}
	return n
}

func (r *rawRun) agentText(name, content string) *rawFile {
	f := &rawFile{path: name, exists: true, text: content, data: NewDict()}
	turn := func(ref refusal) *rawFile {
		f.refused, f.broken, f.problem = &ref, true, agenterrors.Render(ref.code, ref.params, r.env.T)
		return f
	}
	if len(content) > MaxFileBytes {
		return turn(r.tooLarge(name))
	}
	if !utf8.ValidString(content) {
		return turn(refusal{status: 409, code: "raw_file_unreadable", params: map[string]any{"file": name}})
	}
	src, p := yamlrt.ParseSource(content, r.hider, r.charge)
	if p != nil {
		return turn(problemRefusal(name, p))
	}
	f.src = src
	if src.Root != nil && src.Root.Kind != yaml.MappingNode {
		f.unmapped, f.problem = true, notAMap
	}
	r.typedValues(f)
	return f
}

func (er *editRun) loadAgent(load AgentLoad) *AgentConfigs {
	seen := er.env.seen
	if er.text && seen != nil && seen.cfgs != nil {
		return seen.cfgs
	}
	cfgs, ok := load()
	if !ok {
		stopBody("agent configs")
	}
	if seen != nil {
		seen.cfgs = cfgs
	}
	return cfgs
}

func (er *editRun) agentFiles(cfgs *AgentConfigs) *agentSet {
	if !er.text {
		for _, f := range cfgs.Files {
			if f.file.odd {
				stop("agent text form")
			}
		}
		return listAgentSet(cfgs)
	}
	texts := &AgentConfigs{Single: cfgs.Single, SingleKnown: cfgs.SingleKnown, Unseen: cfgs.Unseen}
	for _, f := range cfgs.Files {
		texts.Files = append(texts.Files, AgentFile{Name: f.Name, file: er.r.agentText(f.Name, f.file.text)})
	}
	set := listAgentSet(texts)
	set.er = er
	er.agents = append(er.agents, set)
	return set
}

func (er *editRun) mustLoad(load AgentLoad) *agentSet {
	set := er.agentFiles(er.loadAgent(load))
	for _, name := range set.names {
		if f := set.files[name]; f.refused != nil {
			panic(*f.refused)
		} else if f.broken {
			stop("broken agent file")
		}
	}
	return set
}

func (er *editRun) options(f *rawFile) *yamlrt.PatchOptions {
	if er.extra[f] == nil {
		er.extra[f] = &yamlrt.PatchOptions{Sections: entryDepth, Lines: map[string][]string{}, Notes: map[string][]string{},
			Normal: normalSections, Charge: er.r.charge}
	}
	return er.extra[f]
}

func (er *editRun) carry(from *rawFile, was []string, to *rawFile, now []string) {
	if !er.text || from == to || from.src == nil {
		return
	}
	if notes := from.src.PathComments(was...); len(notes) > 0 {
		er.options(to).Notes[yamlrt.PathKey(now...)] = notes
	}
}

func (er *editRun) patched(f *rawFile) string {
	if f.refused != nil {
		panic(*f.refused)
	}
	if f.unmapped {
		refuse("raw_not_a_map", map[string]any{"file": pyBasename(f.path)})
	}
	if f.src == nil {
		f.src, _ = yamlrt.ParseSource("", er.r.hider, nil)
	}
	now := tidySections(f.before, toYAMLValue(f.data).(yamlrt.Map))
	opt := er.options(f)
	opt.Limit = er.r.budget.valueRoom()
	text, p := f.src.Patch(f.before, now, *opt)
	if p != nil && len(opt.Lines) > 0 {
		plain := *opt
		plain.Lines = nil
		text, p = f.src.Patch(f.before, now, plain)
	}
	if p != nil {
		panic(er.patchRefusal(f, p))
	}
	return text
}

func (er *editRun) patchRefusal(f *rawFile, p *yamlrt.PatchProblem) refusal {
	file := pyBasename(f.path)
	name := p.Name
	if name == "" {
		name = file
	}
	params := named(name, file, p.Line)
	switch p.Kind {
	case yamlrt.FromAnchor:
		return refusedWith("raw_from_anchor", params)
	case yamlrt.SectionShape:
		return refusedWith("raw_section_form", params)
	case yamlrt.InlineComment:
		return refusedWith("raw_inline_comment", params)
	case yamlrt.AnchorUsed:
		params["anchor"] = p.Anchor
		return refusedWith("raw_anchor_used", params)
	case yamlrt.PatchTooLarge:
		return er.r.tooLarge(file)
	}
	return refusedWith("raw_unsafe", params)
}

func (er *editRun) turnedDown(f refusal) *EditResult {
	res := &EditResult{Status: f.status, run: er.r}
	msg := agenterrors.Render(f.code, f.params, er.r.env.T)
	res.Body = map[string]any{"ok": false, "message": msg, "error": msg, "code": f.code, "params": f.params}
	return res
}

func (er *editRun) loaded() []*rawFile {
	var out []*rawFile
	for _, path := range er.r.env.Paths {
		if f := er.r.files[path]; f != nil {
			out = append(out, f)
		}
	}
	for _, f := range er.r.files {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	if n := len(er.agents); n > 0 {
		for _, name := range er.agents[n-1].names {
			out = append(out, er.agents[n-1].files[name])
		}
	}
	return out
}

func isTextOrNone(v any) bool {
	switch v.(type) {
	case *Dict, []any:
		return false
	}
	return true
}

func oddPart(m yamlrt.Map) []string {
	for _, ps := range protoSections {
		v, ok := m.Get(ps.proto)
		if !ok {
			continue
		}
		block, isMap := v.(yamlrt.Map)
		if !isMap {
			return []string{ps.proto}
		}
		for _, s := range ps.sections {
			sv, ok := block.Get(s)
			if !ok {
				continue
			}
			sec, isMap := sv.(yamlrt.Map)
			if !isMap {
				return []string{ps.proto, s}
			}
			for _, it := range sec {
				entry, isMap := it.Value.(yamlrt.Map)
				if !isMap {
					return []string{ps.proto, s, it.Key}
				}
				for _, key := range []string{"service", "loadBalancer", "middlewares"} {
					switch part, has := entry.Get(key); part.(type) {
					case yamlrt.Map:
						if key != "loadBalancer" {
							return []string{ps.proto, s, it.Key, key}
						}
					case []any:
						if key != "middlewares" {
							return []string{ps.proto, s, it.Key, key}
						}
					case nil:
					default:
						if has && key != "service" {
							return []string{ps.proto, s, it.Key, key}
						}
					}
				}
			}
		}
	}
	return nil
}

func (er *editRun) oddCopy() string {
	for _, key := range er.disabled.keys() {
		snap, ok := er.disabled.M[key].(*Dict)
		if !ok {
			return key
		}
		proto, _ := snap.GetOr("protocol", "http").(string)
		_, isMap := snap.GetOr("router", NewDict()).(*Dict)
		_, svcMap := snap.GetOr("service", NewDict()).(*Dict)
		if !slices.Contains(protos, proto) || !isMap || !svcMap && truthy(snap.M["service"]) {
			return key
		}
		for _, k := range []string{"configFile", "serviceConfigFile"} {
			if _, isText := snap.GetOr(k, "").(string); !isText && snap.M[k] != nil {
				return key
			}
		}
	}
	return ""
}

func (er *editRun) unfit(why string) *EditResult {
	files := er.loaded()
	if largeStops[why] {
		name, _ := er.r.where["file"].(string)
		if name == "" && len(files) > 0 {
			name = pyBasename(files[len(files)-1].path)
		}
		return er.turnedDown(er.r.tooLarge(name))
	}
	if key := er.oddCopy(); key != "" {
		return er.told("disabled_copy_odd", er.msg(savedCopy, p("name", disabledRouterName(key))))
	}
	for _, f := range files {
		if f.src == nil {
			continue
		}
		if at := oddPart(f.before); at != nil {
			return er.turnedDown(refusedWith("raw_section_form", named(strings.Join(at, "."), pyBasename(f.path), f.src.PathLine(at...))))
		}
	}
	_, plain := splitID(er.name)
	where := named(plain, i18n.SettingsFile(), 1)
	for _, f := range files {
		where = named(plain, pyBasename(f.path), 1)
		for _, proto := range protos {
			if rawSection(f.data, proto, "routers").Has(plain) && f.src != nil {
				return er.turnedDown(refusedWith("raw_section_form", named(plain, pyBasename(f.path), f.src.PathLine(proto, "routers", plain))))
			}
		}
	}
	return er.turnedDown(refusedWith("raw_unsafe", where))
}

func (er *editRun) told(code, msg string) *EditResult {
	res := &EditResult{Status: 409, run: er.r}
	res.Body = map[string]any{"ok": false, "message": msg, "error": msg, "code": code}
	return res
}

func (er *editRun) ownText(f *rawFile, keep any, path ...string) (string, bool) {
	src, tpl := f.src, holdsTemplate(keep) || yamlrt.HasTemplate(path[len(path)-1])
	if src == nil {
		if f.text == "" || !tpl {
			return "", false
		}
		parsed, p := yamlrt.ParseSource(f.text, yamlrt.NewTextHider(), er.r.charge)
		if p != nil {
			return "", false
		}
		src = parsed
	}
	lines, ok := src.PathLines(path...)
	if !ok || !tpl && len(src.PathComments(path...)) == 0 && !src.PathMarked(path...) {
		return "", false
	}
	return strings.Join(lines, "\n") + "\n", true
}

func withSource(snap yamlrt.Map, router, service string) yamlrt.Map {
	own := yamlrt.Map{}
	if router != "" {
		own = append(own, yamlrt.Item{Key: "router", Value: router})
	}
	if service != "" {
		own = append(own, yamlrt.Item{Key: "service", Value: service})
	}
	if len(own) == 0 {
		return snap
	}
	return append(snap, yamlrt.Item{Key: sourceKey, Value: own})
}

func (er *editRun) savedText(saved yamlrt.Map, part string) []string {
	own, _ := mapGet(saved, sourceKey, nil).(yamlrt.Map)
	text, _ := mapGet(own, part, "").(string)
	if text == "" || len(text) > MaxFileBytes {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

func (er *editRun) useSaved(f *rawFile, saved yamlrt.Map, part string, path ...string) {
	if !er.text {
		return
	}
	lines := er.savedText(saved, part)
	if lines == nil {
		return
	}
	text := strings.Join(lines, "\n") + "\n"
	src, p := yamlrt.ParseSnippet(text, er.r.hider, er.r.charge)
	if p != nil {
		return
	}
	own, ok := src.Values(er.r.budget.valueRoom())
	if !ok || len(own) != 1 || own[0].Key != path[len(path)-1] {
		return
	}
	if len(yamlrt.AliasNames(er.r.hider.Hide(text))) == 0 && !yamlrt.SameValue(own[0].Value, looseValue(mapGet(saved, part, nil))) {
		return
	}
	er.options(f).Lines[yamlrt.PathKey(path...)] = lines
}

func (er *editRun) plainName(name string) {
	if !er.text && strings.Contains(name, markerText) {
		stop("template in a name")
	}
}

func (er *editRun) saveText(f *rawFile) []byte {
	out := []byte(er.patched(f))
	for i := range er.pending {
		if er.pending[i].path == f.path {
			er.pending[i].data = out
			return out
		}
	}
	er.pending = append(er.pending, rawWrite{path: f.path, data: out, log: "Configuration saved: " + f.path, print: f.print, known: true})
	return out
}

func (r *rawRun) typedMissing(f *rawFile) {
	f.src, _ = yamlrt.ParseSource("", r.hider, nil)
	r.typedValues(f)
}

func (er *editRun) oneFile(name string) {
	panic(refusal{told: er.told("agent_one_file", er.msg(otherName, p("file", name)))})
}

func (er *editRun) hiddenIn() {
	paths := make([]string, 0, len(er.r.env.refusals))
	for path := range er.r.env.refusals {
		paths = append(paths, path)
	}
	if len(paths) > 0 {
		panic(er.r.env.refusals[slices.Min(paths)])
	}
}
