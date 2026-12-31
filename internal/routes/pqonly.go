package routes

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/tlsnames"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	PQOnlyKind    = "post-quantum-only"
	OpenProfile   = "tm-compatible"
	strictVersion = "VersionTLS13"

	PQKeep      = "keep"
	PQStrict    = "on"
	PQPreferred = "off"
	PQUnkeep    = "unkeep"

	PQOff       = "off"
	PQOn        = "on"
	PQChanged   = "changed"
	PQForeign   = "by_hand"
	PQTwoFiles  = "two_files"
	PQNoFile    = "no_file"
	PQNotSafe   = "not_safe"
	PQOwnRoute  = "own_route"
	PQNeedsForm = "needs_confirm"
)

var rowStrict = []string{"strict", "file", "made", "names", "minVersion", "curvePreferences"}

type PQOnlyInput struct {
	Do           string
	Force        bool
	File         string
	Names        []string
	Keep, Hosts  []string
	Agent        *SaveAgent
	UnknownAgent bool
	Support      tlsnames.Support
}

type PQFileChange struct {
	File, Before, After string
}

type PQOnlyPlan struct {
	State   string
	File    string
	Files   []string
	Now     map[string]any
	Made    bool
	Undone  bool
	Kept    []string
	Left    []string
	Unsure  bool
	Changes []PQFileChange
}

func (p *PQOnlyPlan) Print() string {
	h := sha256.New()
	json.NewEncoder(h).Encode([]any{p.State, p.File, p.Kept, p.Changes})
	return hex.EncodeToString(h.Sum(nil)[:12])
}

func pqLedgerKey(agentID string) string {
	if agentID != "" {
		return "agent_" + agentID + "::pq::" + defaultProfile
	}
	return "pq::" + defaultProfile
}

func pqRow(ledger yamlrt.Map, agentID string) yamlrt.Map {
	v, _ := ledger.Get(pqLedgerKey(agentID))
	row, _ := v.(yamlrt.Map)
	if kind, _ := row.Get("kind"); kind != PQOnlyKind {
		return nil
	}
	return row
}

func rowText(row yamlrt.Map, key string) string {
	v, _ := row.Get(key)
	s, _ := v.(string)
	return s
}

func WayHosts(ledger yamlrt.Map, agentID string) []string {
	return profileTexts(asPlainList(pqRow(ledger, agentID), "hosts"))
}

func WayRoutes(ledger yamlrt.Map, agentID string) []string {
	return profileTexts(asPlainList(pqRow(ledger, agentID), "keep"))
}

func NoteRoutes(ledger yamlrt.Map, agentID string, names []string) yamlrt.Map {
	return setItem(copyMap(ledger), pqLedgerKey(agentID), rowWith(pqRow(ledger, agentID), map[string]any{"keep": anyList(names)}))
}

func rowWith(row yamlrt.Map, more map[string]any) yamlrt.Map {
	out := copyMap(row)
	out = setItem(out, "kind", PQOnlyKind)
	for _, k := range slices.Sorted(maps.Keys(more)) {
		out = setItem(out, k, more[k])
	}
	return out
}

func rowWithout(row yamlrt.Map, keys ...string) yamlrt.Map {
	out := yamlrt.Map{}
	for _, it := range row {
		if !slices.Contains(keys, it.Key) {
			out = append(out, it)
		}
	}
	return out
}

func strictRow(row yamlrt.Map) bool {
	if v, noted := row.Get("strict"); noted {
		return v == true
	}
	return len(profileTexts(asPlainList(row, "names"))) > 0
}

func PQOnly(env *EditEnv, in PQOnlyInput) (*EditResult, *PQOnlyPlan, error) {
	var plan *PQOnlyPlan
	res, err := env.attempt(func(er *editRun) *EditResult {
		plan = &PQOnlyPlan{State: PQOff}
		s := &pqEdit{er: er, in: in, plan: plan}
		if res := s.open(); res != nil {
			return res
		}
		switch in.Do {
		case PQKeep:
			return s.keep()
		case PQStrict:
			return s.on()
		case PQPreferred:
			return s.off()
		}
		return s.unkeep()
	})
	return res, plan, err
}

type pqEdit struct {
	er   *editRun
	in   PQOnlyInput
	plan *PQOnlyPlan
	s    *entityFiles
	row  yamlrt.Map
	home *rawFile
	def  *Dict
}

func (e *pqEdit) no(code, msg string) *EditResult {
	return &EditResult{Status: 409, Body: map[string]any{"ok": false, "message": msg, "code": code}}
}

func (e *pqEdit) label(f *rawFile) string {
	if e.s.agent != nil {
		return f.path
	}
	return e.er.r.label(f.path)
}

func (e *pqEdit) open() *EditResult {
	er := e.er
	if e.in.UnknownAgent {
		return er.refused(404, er.msg(agentGone))
	}
	e.s = er.entityFiles(e.in.Agent)
	for _, f := range e.s.list {
		e.plan.Files = append(e.plan.Files, e.label(f))
	}
	if msg := e.s.anyUnreadable(); msg != "" {
		return e.no("unreadable", msg)
	}
	for _, f := range e.s.list {
		if f.unmapped {
			return e.no("unreadable", er.msg("%(file)s could not be parsed, so nothing was saved. Fix the file first: %(error)s", p("file", pyBasename(f.path)), p("error", notAMap)))
		}
	}
	e.row = pqRow(er.env.Ledger, e.s.agentID)
	holding := e.s.holding(defaultProfile, "tls", "options")
	if len(holding) > 1 {
		return e.no(PQTwoFiles, er.msg("The TLS profile default is in more than one file, and Traefik uses only one of them: %(files)s. Remove one of them first", p("files", strings.Join(fileNames(holding), ", "))))
	}
	if len(holding) == 1 {
		e.home = holding[0]
		e.plan.File = e.label(e.home)
	}
	def, isMap := e.profile()
	if !isMap || e.oddKeys(def) {
		return e.no(PQNotSafe, er.msg(pqByHand, p("file", e.plan.File)))
	}
	e.def = def
	e.plan.State = e.state(def)
	e.plan.Undone = e.plan.State == PQOff && strictRow(e.row)
	return nil
}

func anyCase(d *Dict, name string) (key string, times int) {
	key = name
	for _, k := range d.keys() {
		if strings.EqualFold(k, name) {
			key, times = k, times+1
		}
	}
	return key, times
}

func (e *pqEdit) oddKeys(def *Dict) bool {
	for _, f := range e.s.list {
		key, times := anyCase(f.data, "tls")
		if times > 1 || times == 1 && key != "tls" {
			return true
		}
		if key, times = anyCase(sectionOf(f.data, "tls"), "options"); times > 1 || times == 1 && key != "options" {
			return true
		}
	}
	for _, name := range []string{"minVersion", "curvePreferences"} {
		if _, times := anyCase(def, name); times > 1 {
			return true
		}
	}
	return false
}

func field(d *Dict, name string) any {
	key, _ := anyCase(d, name)
	return d.GetOr(key, nil)
}

func copyOf(v *Dict) *Dict {
	out := NewDict()
	for _, k := range v.keys() {
		out.Set(k, copyAny(v.M[k]))
	}
	return out
}

func copyAny(v any) any {
	switch x := v.(type) {
	case *Dict:
		return copyOf(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = copyAny(item)
		}
		return out
	}
	return v
}

func (e *pqEdit) profile() (*Dict, bool) {
	if e.home == nil {
		return NewDict(), true
	}
	v := sectionOf(e.home.data, "tls", "options").M[defaultProfile]
	if v == nil {
		return NewDict(), true
	}
	d, isMap := v.(*Dict)
	return d, isMap
}

func (e *pqEdit) state(def *Dict) string {
	minimum, curves := shownText(field(def, "minVersion")), profileTexts(field(def, "curvePreferences"))
	e.plan.Now = map[string]any{"minVersion": minimum, "curvePreferences": anyList(curves)}
	pq, ours := len(curves) > 0 && !slices.ContainsFunc(curves, tlsnames.Classic), strictRow(e.row)
	switch {
	case !ours && pq:
		return PQForeign
	case !ours:
		return PQOff
	case minimum == strictVersion && slices.Equal(curves, profileTexts(asPlainList(e.row, "names"))) && rowText(e.row, "file") == e.plan.File:
		return PQOn
	case pq, minimum == strictVersion && len(curves) > 0:
		return PQChanged
	}
	return PQOff
}

func asPlainList(row yamlrt.Map, key string) any {
	v, _ := row.Get(key)
	return v
}

func (e *pqEdit) body(minimum any, curves any) (*tlsnames.Fields, yamlrt.Map, *tlsnames.Invalid) {
	body := yamlrt.Map{{Key: "minVersion", Value: minimum}, {Key: "curvePreferences", Value: curves}}
	keys := map[string]string{}
	for _, f := range tlsnames.FieldNames {
		keys[f] = f
	}
	checked, bad := tlsnames.Parse(body.Get, keys)
	return checked, body, bad
}

type keptRoute struct {
	file *rawFile
	name string
	tls  *Dict
}

func (e *pqEdit) routesToKeep() (kept []keptRoute, res *EditResult) {
	er := e.er
	for _, name := range e.in.Keep {
		var found []keptRoute
		for _, f := range e.s.list {
			if router, isMap := sectionOf(f.data, "http", "routers").M[name].(*Dict); isMap {
				tls, _ := router.GetOr("tls", nil).(*Dict)
				found = append(found, keptRoute{f, name, tls})
			}
		}
		switch {
		case len(found) != 1:
			return nil, e.no(PQOwnRoute, er.msg("The route %(name)s is not in the config files Traefik Manager edits, or is there twice", p("name", name)))
		case found[0].tls == nil:
			return nil, e.no(PQOwnRoute, er.msg("The route %(name)s gets its TLS settings from its entry point. Add tls with the certificate resolver to the route first", p("name", name)))
		case slices.Contains(e.keptBefore(), name):
			continue
		case !isDefaultProfile(found[0].tls.GetOr("options", nil)):
			return nil, e.no(PQOwnRoute, er.msg("The route %(name)s has a TLS profile of its own", p("name", name)))
		}
		kept = append(kept, found[0])
	}
	return kept, nil
}

func (e *pqEdit) target() (*rawFile, *EditResult) {
	er := e.er
	if len(e.s.list) == 0 {
		return nil, e.no(PQNoFile, er.msg("There is no config file to write to"))
	}
	if e.home != nil {
		return e.home, nil
	}
	target := e.s.list[0]
	if e.in.File != "" {
		i := slices.Index(e.plan.Files, e.in.File)
		if i < 0 {
			return nil, e.no(PQNoFile, er.msg(fileNoUse, p("file", e.in.File)))
		}
		target = e.s.list[i]
	}
	e.plan.File = e.label(target)
	return target, nil
}

func (e *pqEdit) on() *EditResult {
	er := e.er
	if e.plan.State != PQOff {
		return er.result()
	}
	target, res := e.target()
	if res != nil {
		return res
	}
	e.plan.Made = e.home == nil
	if holdsMark(e.def) {
		return e.no(PQNotSafe, er.msg(pqByHand, p("file", e.plan.File)))
	}
	checked, body, bad := e.body(strictVersion, anyList(e.in.Names))
	if bad != nil {
		return er.tlsRefused(bad)
	}
	before := copyOf(e.def)
	if _, bad := editedProfile(e.def, body, checked); bad != nil {
		return er.tlsRefused(bad)
	}
	e.s.changed(target)
	options := treeSection(treeSection(target.data, "tls"), "options")
	if _, isMap := options.M[defaultProfile].(*Dict); !isMap {
		put(options, defaultProfile, NewDict())
	}
	setFields(options.M[defaultProfile].(*Dict), strictVersion, e.in.Names)
	return e.done(rowWith(e.noted(), map[string]any{"strict": true, "file": e.plan.File, "made": e.plan.Made, "names": anyList(e.in.Names),
		"minVersion": shownText(field(before, "minVersion")), "curvePreferences": anyList(profileTexts(field(before, "curvePreferences")))}), true)
}

func (e *pqEdit) done(row yamlrt.Map, first bool) *EditResult {
	out := e.s.finishWith(false)
	if !e.onlyAllowed(out) {
		return e.no(PQNotSafe, e.er.msg(pqByHand, p("file", e.plan.File)))
	}
	key, after := pqLedgerKey(e.s.agentID), copyMap(e.er.env.Ledger)
	switch {
	case len(row) > 0:
		after = setItem(after, key, row)
	case e.row != nil:
		after = delItem(after, key)
	default:
		return out
	}
	out.LedgerAfter, out.SaveLedger, out.LedgerFirst = after, true, first
	return out
}

func (e *pqEdit) keep() *EditResult {
	er := e.er
	kept, res := e.routesToKeep()
	if res != nil {
		return res
	}
	e.plan.Kept = e.keptBefore()
	if len(kept) == 0 {
		return er.result()
	}
	if holdsMark(e.def) {
		return e.no(PQNotSafe, er.msg(pqByHand, p("file", e.plan.File)))
	}
	at, print := e.s.holding(OpenProfile, "tls", "options"), rowText(e.row, "keepPrint")
	if len(at) > 1 || len(at) == 1 && !e.stillOpen(at[0]) {
		return e.no(PQOwnRoute, er.msg("There is a TLS profile named %(name)s already. Rename or delete it first", p("name", OpenProfile)))
	}
	open := e.openCopy()
	if len(at) == 0 {
		print = dictPrint(open)
	}
	for i, k := range kept {
		e.s.changed(k.file)
		if i == 0 && len(at) == 0 {
			put(treeSection(treeSection(k.file.data, "tls"), "options"), OpenProfile, open)
		}
		put(k.tls, "options", OpenProfile)
		if !slices.Contains(e.plan.Kept, k.name) {
			e.plan.Kept = append(e.plan.Kept, k.name)
		}
	}
	return e.done(rowWith(e.noted(), map[string]any{"keep": anyList(e.plan.Kept), "keepPrint": print}), true)
}

func (e *pqEdit) noted() yamlrt.Map {
	if len(e.in.Hosts) == 0 {
		return e.row
	}
	return rowWith(e.row, map[string]any{"hosts": anyList(sortedSet(append(WayHosts(e.er.env.Ledger, e.s.agentID), e.in.Hosts...)))})
}

func (e *pqEdit) before() (minimum string, curves []string) {
	curves = profileTexts(asPlainList(e.row, "curvePreferences"))
	if s := e.in.Support; s.Known && !s.Newer {
		refused := s.Refused(curves)
		curves = slices.DeleteFunc(curves, func(c string) bool { return slices.Contains(refused, c) })
	}
	return rowText(e.row, "minVersion"), curves
}

func (e *pqEdit) stillOpen(f *rawFile) bool {
	open := asDict(sectionOf(f.data, "tls", "options").M[OpenProfile])
	curves := profileTexts(field(open, "curvePreferences"))
	return len(curves) == 0 || slices.ContainsFunc(curves, tlsnames.Classic)
}

func (e *pqEdit) openCopy() *Dict {
	open := copyOf(e.def)
	minimum, curves := shownText(field(open, "minVersion")), profileTexts(field(open, "curvePreferences"))
	switch e.plan.State {
	case PQOn, PQChanged:
		minimum, curves = e.before()
	case PQForeign:
		minimum, curves = "", nil
	}
	setFields(open, minimum, curves)
	if open.Len() == 0 {
		open.Set("minVersion", "VersionTLS12")
	}
	return open
}

func setFields(profile *Dict, minimum string, curves []string) {
	lowest, _ := anyCase(profile, "minVersion")
	list, _ := anyCase(profile, "curvePreferences")
	if minimum == "" {
		popKey(profile, lowest)
	} else if shownText(profile.GetOr(lowest, nil)) != minimum {
		put(profile, lowest, minimum)
	}
	if len(curves) == 0 {
		popKey(profile, list)
	} else if !slices.Equal(profileTexts(profile.GetOr(list, nil)), curves) {
		put(profile, list, anyList(curves))
	}
}

func (e *pqEdit) dropEmpty(f *rawFile, name string) {
	tls := asDict(f.data.GetOr("tls", nil))
	options := asDict(tls.GetOr("options", nil))
	del(options, name)
	if options.Len() == 0 {
		popKey(tls, "options")
	}
	if tls.Len() == 0 {
		popKey(f.data, "tls")
	}
}

const pqByHand = "%(file)s cannot be changed safely here, for example because of a YAML anchor or a template. Copy the lines below into it yourself"

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

func dictPrint(d *Dict) string {
	raw, _ := json.Marshal(Plain(d))
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:12])
}

func holdsMark(v any) bool {
	switch x := v.(type) {
	case *Dict:
		return slices.ContainsFunc(x.keys(), func(k string) bool { return strings.Contains(k, markerText) || holdsMark(x.M[k]) })
	case []any:
		return slices.ContainsFunc(x, holdsMark)
	case string:
		return strings.Contains(x, markerText)
	}
	return false
}

func (e *pqEdit) off() *EditResult {
	er := e.er
	if e.plan.State == PQOff && !strictRow(e.row) {
		return er.result()
	}
	if (e.plan.State == PQChanged || e.plan.State == PQForeign) && !e.in.Force {
		return e.no(PQNeedsForm, er.msg("The TLS profile default is not what Traefik Manager wrote. Look at it before you go back"))
	}
	if holdsMark(e.def) {
		return e.no(PQNotSafe, er.msg(pqByHand, p("file", e.plan.File)))
	}
	if e.plan.State != PQOff {
		e.reopen()
	}
	row := rowWithout(e.row, rowStrict...)
	if len(profileTexts(asPlainList(row, "keep"))) == 0 {
		row = nil
	}
	return e.done(row, false)
}

func (e *pqEdit) reopen() {
	made, _ := e.row.Get("made")
	e.s.changed(e.home)
	if strictRow(e.row) {
		minimum, curves := e.before()
		setFields(e.def, minimum, curves)
	} else {
		minimum := shownText(field(e.def, "minVersion"))
		if minimum == strictVersion {
			minimum = ""
		}
		setFields(e.def, minimum, nil)
		made = true
	}
	if made == true && e.def.Len() == 0 {
		e.dropEmpty(e.home, defaultProfile)
	}
}

func (e *pqEdit) keptBefore() (names []string) {
	for _, f := range e.s.list {
		for _, ref := range tlsRefs(f.data) {
			if ref.names(OpenProfile) && sectionOf(f.data, "http", "routers").Has(ref.owner) && !slices.Contains(names, ref.owner) {
				names = append(names, ref.owner)
			}
		}
	}
	return names
}

func (e *pqEdit) unkeep() *EditResult {
	var routes []keptRoute
	noted := profileTexts(asPlainList(e.row, "keep"))
	for _, f := range e.s.list {
		for _, ref := range tlsRefs(f.data) {
			if ref.names(OpenProfile) && sectionOf(f.data, "http", "routers").Has(ref.owner) {
				if !slices.Contains(noted, ref.owner) {
					e.plan.Unsure = true
				}
				routes = append(routes, keptRoute{f, ref.owner, ref.in})
			}
		}
	}
	at := e.s.holding(OpenProfile, "tls", "options")
	if len(routes) == 0 && len(at) == 0 && len(noted) == 0 {
		return e.er.result()
	}
	for _, r := range routes {
		e.plan.Kept = append(e.plan.Kept, r.name)
	}
	ours := len(at) == 1 && dictPrint(asDict(sectionOf(at[0].data, "tls", "options").M[OpenProfile])) == rowText(e.row, "keepPrint")
	e.plan.Unsure = e.plan.Unsure || len(at) > 0 && !ours
	if e.plan.Unsure && !e.in.Force {
		return e.no(PQNeedsForm, e.er.msg("Traefik Manager has no note that it made all of this. Look at it before you remove it"))
	}
	if len(at) == 1 {
		slices.SortStableFunc(routes, func(a, b keptRoute) int { return boolRank(a.file == at[0]) - boolRank(b.file == at[0]) })
	}
	for _, r := range routes {
		e.s.changed(r.file)
		popKey(r.tls, "options")
	}
	if len(at) == 1 && !e.openUsed() {
		e.s.changed(at[0])
		e.dropEmpty(at[0], OpenProfile)
	} else if len(at) > 0 {
		e.plan.Left = append(e.plan.Left, OpenProfile)
	}
	row := rowWithout(e.row, "keep", "keepPrint", "hosts")
	if !strictRow(row) {
		row = nil
	}
	return e.done(row, false)
}

func (e *pqEdit) openUsed() bool {
	if len(e.s.profilePoints(OpenProfile)) > 0 {
		return true
	}
	for _, f := range e.s.list {
		if slices.ContainsFunc(tlsRefs(f.data), func(r svcRef) bool { return r.names(OpenProfile) }) {
			return true
		}
	}
	return slices.ContainsFunc(e.s.disabledTLSRefs(), func(r svcRef) bool { return r.names(OpenProfile) })
}

func (e *pqEdit) onlyAllowed(res *EditResult) bool {
	texts := map[string]string{}
	for _, w := range res.writes {
		texts[w.path] = string(w.data)
	}
	for _, w := range res.AgentWrites {
		texts[w.Name] = w.Content
	}
	for _, f := range e.s.out {
		after, wrote := texts[f.path]
		if !wrote {
			return false
		}
		before := f.text
		if e.s.agent == nil && before == "" {
			before = f.disk
		}
		old, err1 := ParseTextContext(e.er.r.env.Ctx, e.er.r.budget, f.path, before)
		next, err2 := ParseTextContext(e.er.r.env.Ctx, e.er.r.budget, f.path, after)
		if err1 != nil || err2 != nil || old.Broken() || next.Broken() || !pqSame(old.Display, next.Display, nil) {
			return false
		}
		e.plan.Changes = append(e.plan.Changes, PQFileChange{e.label(f), before, after})
	}
	return true
}

func pqMayChange(path []string) bool {
	switch {
	case len(path) == 4 && path[0] == "tls" && path[1] == "options" && path[2] == defaultProfile:
		return strings.EqualFold(path[3], "minVersion") || strings.EqualFold(path[3], "curvePreferences")
	case len(path) == 3 && path[0] == "tls" && path[1] == "options":
		return path[2] == OpenProfile
	case len(path) == 5 && path[0] == "http" && path[1] == "routers" && path[3] == "tls":
		return path[4] == "options"
	}
	return false
}

func pqSame(a, b any, path []string) bool {
	if pqMayChange(path) {
		return true
	}
	x, xMap := a.(*Dict)
	y, yMap := b.(*Dict)
	if a == nil {
		x, xMap = NewDict(), yMap
	}
	if b == nil {
		y, yMap = NewDict(), xMap
	}
	if xMap && yMap {
		for _, k := range append(slices.Clone(x.keys()), y.keys()...) {
			if !pqSame(x.GetOr(k, nil), y.GetOr(k, nil), append(slices.Clone(path), k)) {
				return false
			}
		}
		return true
	}
	return xMap == yMap && settings.PyRepr(Plain(a)) == settings.PyRepr(Plain(b))
}
