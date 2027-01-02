package routes

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/dynconfig"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type AgentFile struct {
	Name string
	file *rawFile
}

type AgentConfigs struct {
	Files       []AgentFile
	Single      bool
	SingleKnown bool
	Unseen      []string
}

type AgentLoad func() (*AgentConfigs, bool)

type AgentWrite struct {
	Name    string
	Content string
	Base    *string
}

type AgentResult struct {
	*EditResult
	AgentWrites []AgentWrite
}

const (
	notAMap          = "it is not a map of sections"
	defaultAgentFile = "dynamic.yml"
)

func LoadAgentFile(ctx context.Context, budget *Budget, name, content string) (af AgentFile, err error) {
	defer guard(&err, nil)
	return loadAgentFile(ctx, budget, name, content), nil
}

func ListAgentFile(ctx context.Context, budget *Budget, name, content string) (af AgentFile, err error) {
	defer guard(&err, nil)
	defer catchBroken(func(problem string) {
		af = AgentFile{Name: name, file: &rawFile{path: name, text: content, data: NewDict(), problem: problem, broken: true}}
	})
	return loadAgentFile(ctx, budget, name, content), nil
}

func OddAgentFile(name, content string) AgentFile {
	return AgentFile{Name: name, file: &rawFile{path: name, text: content, data: NewDict(), odd: true}}
}

func loadAgentFile(ctx context.Context, budget *Budget, name, content string) AgentFile {
	if len(content) > MaxFileBytes || !utf8.ValidString(content) || strings.HasPrefix(content, "\ufeff") {
		stop("agent text form")
	}
	hider := yamlrt.NewTextHider()
	hidden := hider.Hide(content)
	budget.spend(rawByteCost * (len(content) + len(hidden)))
	if strings.Contains(content, "\r") {
		hidden = normalized([]byte(hidden))
	}
	f := &rawFile{path: name, text: content}
	data, doc, raises := parseAgentText(ctx, budget, hidden, hider)
	if doc != nil && doc.HasNotes() && strings.Contains(content, "\r") {
		stop("comments in a file with carriage returns")
	}
	d, isMap := data.(*Dict)
	switch {
	case raises:
		f.problem = dupError
	case truthy(data) && !isMap:
		f.problem = notAMap
	}
	if isMap && d.Len() > 0 {
		normalizeEmpty(d)
		dynconfig.Normalize(doc)
		f.data, f.doc = d, doc
	} else {
		f.data, f.doc = NewDict(), emptyAgentDoc(hider)
	}
	return AgentFile{Name: name, file: f}
}

func emptyAgentDoc(h *yamlrt.TextHider) *yamlrt.Doc {
	d, err := yamlrt.ParseHidden("{}\n", h)
	if err != nil {
		stop("empty document")
	}
	return d
}

func parseAgentText(ctx context.Context, budget *Budget, hidden string, h *yamlrt.TextHider) (data any, doc *yamlrt.Doc, raises bool) {
	for _, r := range hidden {
		if !printable(r) {
			stop("not printable")
		}
	}
	docNode, prepaid, ok := countedDocument(budget, hidden)
	if ctx.Err() != nil {
		stop("cancelled")
	}
	if !ok {
		stopBroken(hidden)
	}
	if docNode.Kind == 0 || len(docNode.Content) == 0 {
		if settings.UnusualText(hidden) != "" {
			stop("unusual text")
		}
		return nil, nil, false
	}
	if settings.UnusualYAML(hidden, docNode) != "" {
		stop("unusual yaml")
	}
	root := docNode.Content[0]
	plainTree(root)
	c := &converter{ctx: ctx, restorer: yamlrt.NewRestorer(nil), budget: 2*len(hidden) + 1<<20, req: budget, prepaid: prepaid, show: h.Show}
	data = c.value(root, 0)
	if ctx.Err() != nil {
		stop("cancelled")
	}
	if c.dup {
		return nil, nil, true
	}
	d, err := yamlrt.ParseHidden(hidden, h)
	if err != nil || d.Root == nil {
		stop("yamlrt refused")
	}
	return data, d, false
}

type agentSet struct {
	names       []string
	files       map[string]*rawFile
	single      bool
	singleKnown bool
	unseen      []string
	er          *editRun
}

func listAgentSet(cfgs *AgentConfigs) *agentSet {
	as := &agentSet{files: map[string]*rawFile{}, single: cfgs.Single, singleKnown: cfgs.SingleKnown, unseen: cfgs.Unseen}
	for _, f := range cfgs.Files {
		if old, ok := as.files[f.Name]; ok {
			if old.problem != "" {
				stop("one unreadable file listed twice")
			}
		} else {
			as.names = append(as.names, f.Name)
		}
		as.files[f.Name] = f.file
	}
	return as
}

func (as *agentSet) data(name string) *Dict {
	if f := as.files[name]; f != nil {
		return f.data
	}
	return NewDict()
}

func (as *agentSet) configs() []*Dict {
	out := make([]*Dict, len(as.names))
	for i, name := range as.names {
		out[i] = as.files[name].data
	}
	return out
}

func (as *agentSet) realName(name string) string {
	if as.files[name] != nil || len(as.names) != 1 {
		return name
	}
	if !as.singleKnown {
		if as.er == nil {
			stop("one file under another name: the agent may write any name into it")
		}
		if name != defaultAgentFile {
			as.er.oneFile(as.names[0])
		}
		return as.names[0]
	}
	if as.single {
		return as.names[0]
	}
	return name
}

func (as *agentSet) onlyName(name string) string {
	if name != "" && len(as.names) == 1 && as.single {
		return as.names[0]
	}
	return name
}

func (as *agentSet) shown(file string) string {
	file = orText(file, defaultAgentFile)
	if as.files[file] == nil && len(as.names) == 1 {
		return as.names[0]
	}
	return file
}

func (as *agentSet) shownAs(chosen string) func(file string) bool {
	return func(file string) bool { return chosen != "" && as.shown(file) == as.onlyName(chosen) }
}

func (as *agentSet) place(file string) string { return as.onlyName(orText(file, defaultAgentFile)) }

func (as *agentSet) target(name string) *rawFile {
	if f := as.files[name]; f != nil {
		return f
	}
	f := &rawFile{path: name, data: NewDict(), doc: emptyAgentDoc(yamlrt.NewTextHider()), missing: true}
	if as.er != nil {
		as.er.r.typedMissing(f)
	}
	return f
}

func (as *agentSet) others(current string) func(func(*Dict) bool) bool {
	return func(f func(*Dict) bool) bool {
		for _, k := range as.names {
			if k != current && f(as.files[k].data) {
				return true
			}
		}
		return false
	}
}

func (er *editRun) agentProblem(f *rawFile) string {
	if f.refused != nil {
		return f.problem
	}
	if f.problem == "" {
		return ""
	}
	reason := f.problem
	if reason == notAMap {
		reason = er.msg(notAMap)
	}
	return er.msg("%(file)s could not be parsed, so nothing was saved. Fix the file first: %(error)s",
		p("file", pyBasename(f.path)), p("error", reason))
}

func agentText(f *rawFile) (hidden, shown string) {
	hidden, shown, err := f.doc.HiddenText()
	if err != nil {
		stop("agent dump")
	}
	checkWidth(hidden)
	return hidden, shown
}

func (er *editRun) agentWrite(f *rawFile) AgentWrite { return er.agentWriteWith(f, true) }

func (er *editRun) agentWriteWith(f *rawFile, strip bool) AgentWrite {
	if f.problem != "" {
		stop("write into an unreadable agent file")
	}
	if er.text {
		w := AgentWrite{Name: f.path, Content: er.patched(f)}
		if !f.missing {
			w.Base = &f.text
		}
		return w
	}
	e := er.editor(f)
	if strip {
		e.strip()
	}
	e.checkNotes()
	hidden, shown := agentText(f)
	er.r.budget.spend(rawByteCost * (len(hidden) + len(shown)))
	w := AgentWrite{Name: f.path, Content: shown}
	if !f.missing {
		w.Base = &f.text
	}
	return w
}

func toYAMLValue(v any) any {
	switch x := v.(type) {
	case *Dict:
		out := yamlrt.Map{}
		for _, k := range x.Keys {
			out = append(out, yamlrt.Item{Key: k, Value: toYAMLValue(x.M[k])})
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = toYAMLValue(e)
		}
		return out
	case yamlrt.Map:
		out := yamlrt.Map{}
		for _, it := range x {
			out = append(out, yamlrt.Item{Key: it.Key, Value: toYAMLValue(it.Value)})
		}
		return out
	case nil, bool, int64, float64, string, json.Number:
		return v
	}
	stop("value type for the agent dump")
	return nil
}

func dictCopy(v any) *Dict {
	switch x := v.(type) {
	case *Dict:
		return x.Copy()
	case string:
		if x == "" {
			return NewDict()
		}
	case []any:
		if len(x) == 0 {
			return NewDict()
		}
	}
	stop("dict of a value that is not a map")
	return nil
}

func withWrites(res *EditResult, err error) (*AgentResult, error) {
	if err != nil {
		return nil, err
	}
	return &AgentResult{EditResult: res, AgentWrites: res.AgentWrites}, nil
}

func AgentToggle(env *EditEnv, load AgentLoad, agentID, routeID string, enable bool) (*AgentResult, error) {
	return withWrites(env.attempt(func(er *editRun) *EditResult { return er.agentToggle(load, agentID, routeID, enable) }, routeID))
}

func (er *editRun) agentToggle(load AgentLoad, agentID, routeID string, enable bool) *EditResult {
	env := er.env
	_, rname := splitID(routeID)
	storeKey := "agent_" + agentID + "::" + routeID
	if enable {
		var all *agentSet
		files := func() *agentSet {
			if all == nil {
				all = er.mustLoad(load)
			}
			return all
		}
		key, told := er.storedKey(agentID, routeID, storedPlace{shown: func(file string) bool { return files().shown(file) == er.r.env.File }, there: func(file, name string) ([]*Dict, *EditResult) {
			names, unread := files().filesNamed(file)
			switch {
			case unread:
				return nil, er.nameUnchecked(file, name)
			case len(names) == 0:
				return nil, er.noRoute(name)
			}
			configs := make([]*Dict, len(names))
			for i, one := range names {
				configs[i] = files().files[one].data
			}
			return configs, nil
		}, clash: func(own string) bool { return files().onlyName(own) != files().onlyName(er.r.env.File) }})
		if told != nil {
			return told
		}
		storeKey = key
		if res := er.switchedOn(storeKey, rname, func() []*Dict { return er.mustLoad(load).configs() }); res != nil {
			return res
		}
		return er.agentEnable(load, agentID, storeKey, rname)
	}
	res := er.result()
	after := copyMap(env.Disabled)
	all := er.mustLoad(load)
	here := func(file string) bool { return file == er.r.env.File || all.shown(file) == er.r.env.File }
	cfPrefix, _ := splitID(routeID)
	if sent := er.r.env.File; sent != "" {
		if cfPrefix != "" && all.onlyName(cfPrefix) != all.onlyName(sent) {
			return er.noRoute(rname)
		}
		cfPrefix = sent
	}
	names, unread := all.filesNamed(cfPrefix)
	if unread {
		return er.nameUnchecked(cfPrefix, rname)
	}
	if len(names) == 0 && cfPrefix != "" {
		return er.offAlready(agentID, storeKey, rname, here)
	}
	configs := make([]*Dict, len(names))
	for i, name := range names {
		configs[i] = all.files[name].data
	}
	types, told := er.switchedOff(storeKey, rname, configs, nil, here)
	if told != nil {
		return told
	}
	if live := all.holding(names, rname, types); len(live) > 1 {
		return er.turnedDown(severalFiles(rname, live, "configFile"))
	}
	for _, fname := range names {
		f := all.files[fname]
		for _, prot := range types {
			routers := getDict(getDict(f.data, prot), "routers")
			if !routers.Has(rname) {
				continue
			}
			if msg := er.disabledTwin(storeKey, rname, prot); msg != "" {
				return er.refused(409, msg)
			}
			routerText, _ := er.ownText(f, snapshotValue(dictCopy(routers.M[rname]), nil), prot, "routers", rname)
			router := dictCopy(er.pop(f, routers, []string{prot, "routers"}, rname).value)
			svcName := svcKey(router.GetOr("service", rname))
			services := getDict(getDict(f.data, prot), "services")
			svc, serviceText := NewDict(), ""
			if services.Has(svcName) && !dictEmpty(services.M[svcName]) {
				serviceText, _ = er.ownText(f, snapshotValue(services.M[svcName], nil), prot, "services", svcName)
			}
			if er.shared(f.data, svcName, rname, all.others(fname)) {
				if services.Has(svcName) {
					svc = dictCopy(services.M[svcName])
				}
			} else if services.Has(svcName) {
				svc = dictCopy(er.pop(f, services, []string{prot, "services"}, svcName).value)
			}
			after = setItem(after, storeKey, withSource(yamlrt.Map{{Key: "protocol", Value: prot},
				{Key: "router", Value: toYAMLValue(router)}, {Key: "service", Value: toYAMLValue(svc)}, {Key: "configFile", Value: fname}}, routerText, serviceText))
			res.AgentWrites = []AgentWrite{er.agentWrite(f)}
			res.DisabledAfter, res.SaveDisabled = after, true
			return res
		}
	}
	if er.r.env.File != "" {
		return er.offAlready(agentID, storeKey, rname, here)
	}
	return res
}

func (er *editRun) agentEnable(load AgentLoad, agentID, storeKey, rname string) *EditResult {
	res := er.result()
	raw, ok := er.env.Disabled.Get(storeKey)
	if !ok {
		return res
	}
	saved, ok := raw.(yamlrt.Map)
	if !ok {
		stop("snapshot is not a map")
	}
	if !er.text {
		checkPlain(saved)
		if mapGet(saved, sourceKey, nil) != nil {
			stop("a snapshot with its own text")
		}
	}
	proto, ok := mapGet(saved, "protocol", "http").(string)
	if !ok {
		stop("protocol is not text")
	}
	router, ok := mapGet(saved, "router", yamlrt.Map{}).(yamlrt.Map)
	if !ok {
		stop("router snapshot is not a map")
	}
	svcName := svcKey(mapGet(router, "service", rname))
	cf, ok := mapGet(saved, "configFile", "dynamic.yml").(string)
	if !ok {
		stop("config file name is not text")
	}
	all := er.mustLoad(load)
	if res := er.liveTwin(rname, proto, all.texts(), slices.Clone(all.unseen)); res != nil {
		return res
	}
	name := ""
	if sent := er.r.env.File; sent != "" && all.files[cf] == nil && all.shown(cf) == sent {
		name = sent
	} else {
		name = all.realName(cf)
	}
	f := all.target(name)
	if msg := er.agentProblem(f); msg != "" {
		return er.refused(409, msg)
	}
	e := er.editor(f)
	block, bn := e.setdefault(f.data, e.root(), proto, proto)
	routers, rn := e.setdefault(block, bn, "routers", proto)
	saved, same, after := er.ownBack(agentID, rname, proto, saved, all.texts())
	er.setValue(e, routers, rn, rname, mapGet(saved, "router", router), proto)
	if same {
		er.useSaved(f, saved, "router", proto, "routers", rname)
	}
	er.useSaved(f, saved, "service", proto, "services", svcName)
	er.putBack(f, proto, svcName, mapGet(saved, "service", yamlrt.Map{}))
	res.AgentWrites = []AgentWrite{er.agentWrite(f)}
	res.DisabledAfter, res.SaveDisabled = delItem(copyMap(er.env.Disabled), storeKey), true
	after(res)
	return res
}

func AgentDelete(env *EditEnv, load AgentLoad, agentID string, in DeleteInput) (*AgentResult, error) {
	return withWrites(env.attempt(func(er *editRun) *EditResult { return er.agentDelete(load, agentID, in) }, in.RouterID))
}

func (er *editRun) agentDelete(load AgentLoad, agentID string, in DeleteInput) *EditResult {
	env := er.env
	in.AgentID = agentID
	_, plain := splitID(in.RouterID)
	ledger := &ledgerMap{m: copyMap(env.Ledger)}
	all := &agentSet{}
	row, stored := env.Disabled.Get(in.prefix() + in.RouterID)
	if in.wants(true) || stored && in.ConfigFile != "" && !slices.Contains(storedFiles(in.RouterID, row), in.ConfigFile) {
		all = er.mustLoad(load)
	}
	res := er.result()
	snapshot := in.snapshot(env.Disabled, "agent_"+agentID+"::")
	if snapshot == nil {
		in.ConfigFile = all.onlyName(in.ConfigFile)
	}
	own, _ := splitID(in.RouterID)
	in.clash = in.ConfigFile != "" && own != "" && all.onlyName(own) != all.onlyName(in.ConfigFile)
	other := in.clash || !in.wants(true)
	if in.ConfigFile == "" {
		in.ConfigFile = all.onlyName(in.chosenFile())
	}
	here := func(file string) bool {
		return in.ConfigFile == "" || file == in.ConfigFile || all.place(file) == all.onlyName(in.ConfigFile)
	}
	in.shown = all.shownAs(in.ConfigFile)
	var searched []*Dict
	for _, fname := range all.names {
		if !other && (in.ConfigFile == "" || fname == in.ConfigFile) {
			searched = append(searched, all.files[fname].data)
		}
	}
	if res := er.deleteUnclear(in, searched, plain, here); res != nil {
		return res
	}
	names := all.names
	if other {
		names = nil
	} else if in.ConfigFile != "" {
		names = []string{in.ConfigFile}
		if slices.Contains(all.unseen, in.ConfigFile) {
			return er.nameUnchecked(in.ConfigFile, plain)
		}
	}
	if res := er.deleteInSeveral(in, all.holding(names, plain, in.types()), plain, here, all.place, "configFile"); res != nil {
		return res
	}
	sections := in.sections(snapshot)
	deleted, changed := false, false
	for _, fname := range all.names {
		if other || in.ConfigFile != "" && fname != in.ConfigFile {
			continue
		}
		f := all.files[fname]
		er.rest = all.others(fname)
		for _, sec := range sections {
			if er.removeRouter(hostEdit{er, f}, sec, plain, ledger, agentID, all.others(fname)) {
				changed, deleted = true, true
				res.AgentWrites = []AgentWrite{er.agentWrite(f)}
				break
			}
		}
		if deleted {
			break
		}
	}
	if !deleted {
		if key := in.disabledKey(env.Disabled, here); key != "" {
			res.DisabledAfter = delItem(copyMap(env.Disabled), key)
			res.SaveDisabled = true
			deleted = true
		}
	}
	if !deleted {
		res.Status = 404
		res.Body = map[string]any{"ok": false, "message": er.msg("Route \"%(plain_id)s\" not found", p("plain_id", plain))}
		return res
	}
	if changed {
		res.LedgerAfter = ledger.m
		res.SaveLedger = true
	}
	res.Deleted = plain
	res.Body = map[string]any{"ok": true, "message": er.msg("Route %(name)s deleted", p("name", plain))}
	return res
}
