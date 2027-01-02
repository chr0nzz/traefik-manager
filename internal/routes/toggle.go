package routes

import (
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/pypath"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

type EditEnv struct {
	Raw      *RawEnv
	Disabled yamlrt.Map
	Ledger   yamlrt.Map

	EntryPoints func() (points []EntryPoint, known bool)

	seen     *seenAgent
	onlyText bool
}

type EditResult struct {
	Status        int
	Body          map[string]any
	DisabledAfter yamlrt.Map
	LedgerAfter   yamlrt.Map
	SaveDisabled  bool
	SaveLedger    bool
	LedgerFirst   bool
	Deleted       string
	Saved         string
	Edited        bool
	LogMark       int
	HasMark       bool
	AfterBackup   func()
	AgentWrites   []AgentWrite
	Pending       bool
	writes        []rawWrite
	backups       []string
	run           *rawRun
	careful       bool
}

func (e *EditResult) Writes() bool {
	return e.Pending || len(e.writes) > 0 || len(e.backups) > 0 || e.SaveDisabled || e.SaveLedger || len(e.AgentWrites) > 0
}

func (e *EditResult) checked() *rawPlan {
	plan := &rawPlan{writes: e.writes}
	for _, b := range e.backups {
		plan.writes = append(plan.writes, rawWrite{path: b})
	}
	return plan
}

func (e *EditResult) Apply() error { return e.ApplyAround(nil) }

func (e *EditResult) ApplyAround(between func() error) error {
	if len(e.writes) == 0 && len(e.backups) == 0 {
		if e.AfterBackup != nil {
			e.AfterBackup()
		}
		if between != nil {
			return between()
		}
		return nil
	}
	plan := e.checked()
	if e.careful {
		return e.applyCarefully(plan, between)
	}
	bases, err := e.run.checkedBases(plan)
	if err != nil {
		return err
	}
	if ref := e.run.changedMeanwhile(e.writes); ref != nil {
		return &WriteRefused{ref: *ref, t: e.run.env.T}
	}
	if err := e.run.backupFirst(e.backups, bases[len(e.writes):]); err != nil {
		return err
	}
	if e.AfterBackup != nil {
		e.AfterBackup()
	}
	if between != nil {
		if err := between(); err != nil {
			return err
		}
	}
	return e.run.apply(&rawPlan{writes: e.writes}, bases[:len(e.writes)])
}

func (e *EditResult) Preflight() *EditResult {
	if len(e.writes) == 0 && len(e.backups) == 0 {
		return nil
	}
	if ref, why := caught(func() { e.run.preflight(e.checked()) }); ref == nil && why == "" {
		return nil
	}
	e.careful = true
	if e.run.env.Realpath == nil {
		e.run.env.Realpath = pypath.Realpath
	}
	ref, why := caught(func() { e.run.ready(e.checked()) })
	if ref == nil && why == "" {
		return nil
	}
	if ref == nil {
		plan := e.checked()
		r := refusedWith("raw_read_only", map[string]any{"file": pyBasename(plan.writes[0].path)})
		ref = &r
	}
	return (&editRun{r: e.run}).turnedDown(*ref)
}

type editRun struct {
	r        *rawRun
	env      *EditEnv
	disabled *Dict
	ledger   *Dict
	edits    map[*rawFile]*editDoc
	pending  []rawWrite
	entity   bool
	text     bool
	name     string
	extra    map[*rawFile]*yamlrt.PatchOptions
	agents   []*agentSet
	within   string
	server   *string
	rest     func(found func(*Dict) bool) bool
}

func newEditRun(env *EditEnv) *editRun {
	r := newRawRun(env.Raw)
	er := &editRun{r: r, env: env, edits: map[*rawFile]*editDoc{}}
	er.disabled = plainDict(env.Disabled)
	er.ledger = plainDict(env.Ledger)
	return er
}

func plainDict(m yamlrt.Map) *Dict {
	v := FromPlain(m)
	d, ok := v.(*Dict)
	if !ok {
		stop("settings map")
	}
	return d
}

func (er *editRun) file(path string) *rawFile {
	if ref, bad := er.r.env.refusals[path]; bad {
		panic(ref)
	}
	f := er.r.load(path)
	if f.refused != nil {
		panic(*f.refused)
	}
	if f.raises {
		stop("config file raises on load")
	}
	return f
}

func (er *editRun) editor(f *rawFile) *editDoc {
	if e, ok := er.edits[f]; ok {
		return e
	}
	e := newEditDoc(f)
	e.entity = er.entity
	er.edits[f] = e
	return e
}

func (er *editRun) save(f *rawFile) []byte { return er.saveWith(f, true) }

func (er *editRun) saveWith(f *rawFile, strip bool) []byte {
	if er.text {
		return er.saveText(f)
	}
	if f.unmapped {
		stop("v1 refuses to write a file that is not a map")
	}
	e := er.editor(f)
	if strip {
		e.strip()
	}
	e.checkNotes()
	b, err := e.doc.BytesWith(nil)
	if err != nil {
		stop("dump failed")
	}
	checkWidth(string(b))
	out, err := e.doc.BytesWith(f.tmpl)
	if err != nil {
		stop("restored templates too large")
	}
	er.r.budget.spend(rawByteCost * len(out))
	for i := range er.pending {
		if er.pending[i].path == f.path {
			stop("one file written twice")
		}
	}
	er.pending = append(er.pending, rawWrite{path: f.path, data: out, log: "Configuration saved: " + f.path, print: f.print, known: true})
	return out
}

func getDict(d *Dict, key string) *Dict {
	if d == nil {
		return nil
	}
	v, ok := d.Get(key)
	if !ok {
		return nil
	}
	x, ok := v.(*Dict)
	if !ok {
		stop("get on a value that is not a map")
	}
	return x
}

func orDictGet(d *Dict, key string) *Dict {
	if d == nil {
		return nil
	}
	v, ok := d.Get(key)
	if !ok || !truthy(v) {
		return nil
	}
	x, ok := v.(*Dict)
	if !ok {
		stop("or-dict on a value that is not a map")
	}
	return x
}

func nodeOf(f *rawFile, keys ...string) *yaml.Node {
	n := f.doc.Root
	for _, k := range keys {
		if n == nil || n.Kind != yaml.MappingNode {
			stop("node out of step")
		}
		n = yamlrt.Lookup(n, k)
	}
	if n == nil {
		stop("node out of step")
	}
	return n
}

func snapshotValue(v any, tmpl map[string]string) any {
	switch x := v.(type) {
	case *Dict:
		if len(tmpl) == 0 {
			return toYAMLValue(x)
		}
		return toYAMLValue(plainValue(x, fileRestorer(tmpl)))
	case string:
		if x == "" {
			return yamlrt.Map{}
		}
	case []any:
		if len(x) == 0 {
			return yamlrt.Map{}
		}
	}
	stop("dict of a value that is not a map")
	return nil
}

func (er *editRun) usedIn(cfg *Dict, target, exclude string, middlewares bool) bool {
	if middlewares && middlewaresUsing(cfg, target) {
		return true
	}
	for _, sec := range rawProtos {
		if er.within != "" && sec != er.within {
			continue
		}
		block := orDictGet(cfg, sec)
		for _, rn := range orDictGet(block, "routers").keys() {
			rd, _ := orDictGet(block, "routers").Get(rn)
			if exclude != "" && rn == exclude {
				continue
			}
			rdd, ok := rd.(*Dict)
			if !ok {
				continue
			}
			if svcKey(rdd.GetOr("service", "")) == target {
				return true
			}
		}
		services := orDictGet(block, "services")
		for _, sn := range services.keys() {
			if svcKey(sn) == target {
				continue
			}
			for _, child := range compositeChildren(services.M[sn]) {
				if svcKey(child) == target {
					return true
				}
			}
		}
	}
	return false
}

func (d *Dict) keys() []string {
	if d == nil {
		return nil
	}
	return d.Keys
}

func middlewaresUsing(cfg *Dict, name string) bool {
	hv, _ := cfg.Get("http")
	http, ok := hv.(*Dict)
	if !ok {
		return false
	}
	mv, _ := http.Get("middlewares")
	mws, ok := mv.(*Dict)
	if !ok {
		return false
	}
	for _, mn := range mws.Keys {
		for _, s := range middlewareServiceRefs(mws.M[mn]) {
			bare, provider, _ := strings.Cut(settings.PyStrip(s), "@")
			if bare == name && (provider == "" || provider == "file") {
				return true
			}
		}
	}
	return false
}

func compositeChildren(svc any) []string {
	d, ok := svc.(*Dict)
	if !ok {
		return nil
	}
	var names []any
	for _, key := range []string{"weighted", "highestRandomWeight"} {
		if block, ok := d.GetOr(key, nil).(*Dict); ok {
			v := block.GetOr("services", nil)
			if truthy(v) {
				for _, child := range iterate(v) {
					if cd, ok := child.(*Dict); ok {
						names = append(names, cd.GetOr("name", ""))
					}
				}
			}
		}
	}
	if m, ok := d.GetOr("mirroring", nil).(*Dict); ok {
		names = append(names, m.GetOr("service", ""))
		v := m.GetOr("mirrors", nil)
		if truthy(v) {
			for _, mirror := range iterate(v) {
				if md, ok := mirror.(*Dict); ok {
					names = append(names, md.GetOr("name", ""))
				}
			}
		}
	}
	if f, ok := d.GetOr("failover", nil).(*Dict); ok {
		names = append(names, f.GetOr("service", ""), f.GetOr("fallback", ""))
	}
	var out []string
	for _, n := range names {
		if s, ok := n.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

func disabledRouterName(key string) string {
	if _, after, ok := strings.Cut(key, "::"); ok {
		return after
	}
	return key
}

func (er *editRun) inDisabledSnapshots(target, exclude string) bool {
	for _, key := range er.disabled.Keys {
		snap, ok := er.disabled.M[key].(*Dict)
		if !ok || er.within != "" && er.savedType(key) != er.within {
			continue
		}
		name := disabledRouterName(key)
		if er.server != nil {
			agent, id := snapshotScope(key)
			if name = disabledRouterName(id); agent != *er.server {
				continue
			}
		}
		if name == exclude {
			continue
		}
		if router, ok := snap.GetOr("router", nil).(*Dict); ok && svcKey(router.GetOr("service", "")) == target {
			return true
		}
		for _, child := range compositeChildren(snap.GetOr("service", nil)) {
			if svcKey(child) == target {
				return true
			}
		}
	}
	return false
}

func (er *editRun) shared(cfg *Dict, svcName any, exclude string, others func(func(*Dict) bool) bool) bool {
	target := svcKey(svcName)
	er.plainName(target)
	if er.usedIn(cfg, target, exclude, true) {
		return true
	}
	if er.inDisabledSnapshots(target, exclude) {
		return true
	}
	return others(func(o *Dict) bool { return er.usedIn(o, target, "", true) })
}

func (er *editRun) localOthers(current string) func(func(*Dict) bool) bool {
	return func(f func(*Dict) bool) bool {
		for _, p := range er.r.env.Paths {
			if p == current {
				continue
			}
			if f(er.file(p).data) {
				return true
			}
		}
		return false
	}
}

func splitID(routeID string) (string, string) {
	if before, after, ok := strings.Cut(routeID, "::"); ok {
		return before, after
	}
	return "", routeID
}

type removed struct {
	value any
	node  *yaml.Node
}

func (er *editRun) pop(f *rawFile, d *Dict, keys []string, name string) removed {
	v, ok := d.Get(name)
	if !ok {
		stop("pop of a missing key")
	}
	n := yamlrt.Lookup(nodeOf(f, keys...), name)
	if n == nil {
		stop("node out of step")
	}
	er.editor(f).remove(d, nodeOf(f, keys...), name, keys[0])
	return removed{value: v, node: n}
}
