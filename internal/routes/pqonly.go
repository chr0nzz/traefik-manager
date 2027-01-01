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

	PQLook    = "look"
	PQPrepare = "prepare"
	PQStrict  = "on"
	PQConfirm = "confirm"
	PQMore    = "more"
	PQBack    = "back"
	PQOff     = "off"
	PQUnkeep  = "unkeep"

	PQOn        = "on"
	PQChanged   = "changed"
	PQForeign   = "by_hand"
	PQTwoFiles  = "two_files"
	PQNoFile    = "no_file"
	PQNotSafe   = "not_safe"
	PQOwnRoute  = "own_route"
	PQNeedsForm = "needs_confirm"
	PQWaiting   = "waiting"
	PQTooLate   = "too_late"

	PQNotPrepared = "changed_since"

	WentAuto    = "auto"
	WentChanged = "changed"
)

var (
	rowStrict = []string{"strict", "file", "made", "names", "minVersion", "curvePreferences"}
	rowStep   = []string{"until", "step", "more", "before", "tmNew"}
)

type PQOnlyInput struct {
	Do                string
	Force, Auto       bool
	Names             []string
	Tm, TmAll, Hosts  []string
	Open, Close, Read []string
	Shut              []string
	Strict            bool
	Ready             int64
	Agent             *SaveAgent
	UnknownAgent      bool
	Support           tlsnames.Support
	Now, Until        int64
}

type PQFileChange struct {
	File, Before, After string
}

type PQOnlyPlan struct {
	State   string
	Now     string
	File    string
	Made    bool
	Next    bool
	Unsure  bool
	Changed bool
	Moved   bool
	Changes []PQFileChange
	print   []any
}

func (p *PQOnlyPlan) Print() string {
	h := sha256.New()
	json.NewEncoder(h).Encode(p.print)
	return hex.EncodeToString(h.Sum(nil)[:12])
}

type PQNote struct {
	Until      int64
	More, Wait bool
	Tm, Prove  bool
	Reopened   bool
	Went       string
	Sites      []string
	Chosen     bool
	At         int64
}

func NoteOf(ledger yamlrt.Map, agentID string) (n PQNote) {
	row := pqRow(ledger, agentID)
	n.Until, n.At = rowNumber(row, "until"), rowNumber(row, "at")
	n.More, n.Wait = rowTrue(row, "more"), rowTrue(row, "wait")
	n.Went, n.Sites = rowText(row, "went"), profileTexts(asPlainList(row, "sites"))
	_, n.Chosen = row.Get("sites")
	n.Tm, n.Reopened = rowTrue(row, "tm"), rowMap(row, "before") != nil
	n.Prove = n.Tm && n.Until > 0 && !n.Wait && rowTrue(rowMap(row, "step"), "default")
	return n
}

func Waiting(ledger yamlrt.Map) map[string]int64 {
	out := map[string]int64{}
	for _, it := range ledger {
		id, agent := "", false
		if it.Key != pqLedgerKey("") {
			if id, agent = strings.CutPrefix(it.Key, "agent_"); !agent {
				continue
			}
			if id, agent = strings.CutSuffix(id, "::"+pqLedgerKey("")); !agent {
				continue
			}
		}
		if until := rowNumber(pqRow(ledger, id), "until"); until > 0 {
			out[id] = until
		}
	}
	return out
}

func rowNumber(row yamlrt.Map, key string) int64 {
	v, _ := row.Get(key)
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	}
	return 0
}

func rowTrue(row yamlrt.Map, key string) bool {
	v, _ := row.Get(key)
	return v == true
}

func rowMap(row yamlrt.Map, key string) yamlrt.Map {
	v, _ := row.Get(key)
	m, _ := v.(yamlrt.Map)
	return m
}

func strictCurves(curves []string) bool {
	return len(curves) > 0 && !slices.ContainsFunc(curves, tlsnames.Classic)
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
		case PQLook, PQPrepare, PQStrict:
			return s.change()
		case PQConfirm, PQMore:
			return s.answer()
		case PQBack:
			return s.back()
		case PQOff:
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
	base yamlrt.Map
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
	if msg := e.s.anyUnreadable(); msg != "" {
		return e.no("unreadable", msg)
	}
	for _, f := range e.s.list {
		if f.unmapped {
			return e.no("unreadable", er.msg("%(file)s could not be parsed, so nothing was saved. Fix the file first: %(error)s", p("file", pyBasename(f.path)), p("error", notAMap)))
		}
	}
	e.row = pqRow(er.env.Ledger, e.s.agentID)
	if e.base = e.row; !strictRow(e.row) && rowMap(e.row, "before") != nil {
		e.base = rowMap(e.row, "before")
	}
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
	e.plan.Now = e.plan.State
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
	pq, ours := strictCurves(curves), strictRow(e.base)
	switch {
	case !ours && pq:
		return PQForeign
	case !ours:
		return PQOff
	case minimum == strictVersion && slices.Equal(curves, profileTexts(asPlainList(e.base, "names"))) && rowText(e.base, "file") == e.plan.File:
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

func (e *pqEdit) route(name string) (keptRoute, *EditResult) {
	er := e.er
	var found []keptRoute
	for _, f := range e.s.list {
		if router, isMap := sectionOf(f.data, "http", "routers").M[name].(*Dict); isMap {
			tls, _ := router.GetOr("tls", nil).(*Dict)
			found = append(found, keptRoute{f, name, tls})
		}
	}
	switch {
	case len(found) != 1:
		return keptRoute{}, e.no(PQOwnRoute, er.msg("The route %(name)s is not in the config files Traefik Manager edits, or is there twice", p("name", name)))
	case found[0].tls == nil:
		return keptRoute{}, e.no(PQOwnRoute, er.msg("The route %(name)s gets its TLS settings from its entry point. Add tls with the certificate resolver to the route first", p("name", name)))
	}
	return found[0], nil
}

func (k keptRoute) profile() string { return ownName(shownText(k.tls.GetOr("options", nil)), ownFiles) }

func (e *pqEdit) isOpen(profile string) bool {
	at := e.s.holding(profile, "tls", "options")
	return profile != defaultProfile && len(at) == 1 && !strictCurves(profileTexts(field(asDict(sectionOf(at[0].data, "tls", "options").M[profile]), "curvePreferences")))
}

func (e *pqEdit) read(f *rawFile) bool { return slices.Contains(e.in.Read, f.path) }

func (e *pqEdit) target(beside *rawFile) (*rawFile, *EditResult) {
	target := e.home
	if target == nil {
		target = beside
	}
	for _, f := range e.s.list {
		if target == nil && e.read(f) {
			target = f
		}
	}
	if target == nil {
		return nil, e.no(PQNoFile, e.er.msg("Traefik Manager found no config file that Traefik surely reads. A profile in a file that is not read would stop the routes that use it"))
	}
	e.plan.File = e.label(target)
	if !e.read(target) {
		return nil, e.no(PQNoFile, e.er.msg("It is not certain that Traefik reads %(file)s, which holds the TLS profile default. Move the profile to a file with one of your routes", p("file", e.plan.File)))
	}
	return target, nil
}

func (e *pqEdit) change() *EditResult {
	er, look := e.er, e.in.Do == PQLook
	if rowNumber(e.row, "until") > 0 && !rowTrue(e.row, "wait") {
		return e.no(PQWaiting, er.msg("The last change still waits for an answer"))
	}
	if holdsMark(e.def) {
		return e.no(PQNotSafe, er.msg(pqByHand, p("file", e.plan.File)))
	}
	before, row := e.openCopy(), yamlrt.Map(e.noted())
	row, res := e.shut(row)
	if res != nil {
		return res
	}
	beside, row, res := e.give(row, before)
	if res != nil {
		return res
	}
	if e.in.Do == PQStrict && len(e.s.out) > 0 {
		return e.no(PQNotPrepared, er.msg("The config changed since you looked. Look at the change again"))
	}
	target, res := e.target(beside)
	if res != nil {
		return res
	}
	e.plan.Made, e.plan.Next = e.home == nil, e.plan.State == PQOff || len(e.in.Close) > 0
	e.plan.print = []any{e.in.TmAll, e.in.Open, e.in.Close, e.in.Names, e.plan.File, dictPrint(before), e.plan.State, e.in.Strict}
	row = rowWith(row, map[string]any{"sites": anyList(sortedSet(slices.Clone(e.in.Open)))})
	row = rowWithout(row, "wait", "went")
	if e.in.Do == PQPrepare {
		if e.plan.Next {
			row = rowWith(row, map[string]any{"wait": true})
			if rowMap(row, "before") != nil {
				row = rowWith(row, map[string]any{"until": e.in.Ready})
			}
		} else if len(e.s.out) == 0 {
			return er.result()
		}
		return e.done(row, true)
	}
	if !e.plan.Next {
		return e.done(row, true)
	}
	if row, res = e.harden(row, target); res != nil {
		return res
	}
	if look {
		return e.done(nil, false)
	}
	return e.done(row, true)
}

func (e *pqEdit) shut(row yamlrt.Map) (yamlrt.Map, *EditResult) {
	if !e.in.Strict {
		return rowWithout(row, "tm", "tmNew"), nil
	}
	if !rowTrue(row, "tm") {
		row = rowWith(row, map[string]any{"tm": true, "tmNew": true})
	}
	was, routes := yamlrt.Map{}, []keptRoute{}
	for _, name := range e.in.Shut {
		k, res := e.route(name)
		if res != nil {
			return nil, res
		}
		if k.profile() != defaultProfile {
			was, routes = setItem(was, name, k.profile()), append(routes, k)
		}
	}
	if len(routes) == 0 {
		return row, nil
	}
	switch e.plan.State {
	case PQOn:
		before := yamlrt.Map{{Key: "tm", Value: was}}
		for _, key := range rowStrict {
			if v, noted := e.base.Get(key); noted {
				before = setItem(before, key, v)
			}
		}
		e.soften()
		row = rowWith(rowWithout(row, rowStrict...), map[string]any{"before": before})
		e.plan.State = PQOff
	case PQOff:
	default:
		return nil, e.no(PQNeedsForm, e.er.msg("Turn post-quantum only off first"))
	}
	for _, k := range routes {
		e.s.changed(k.file)
		popKey(k.tls, "options")
	}
	e.plan.Moved = true
	return row, nil
}

func (e *pqEdit) give(row yamlrt.Map, before *Dict) (beside *rawFile, _ yamlrt.Map, _ *EditResult) {
	er := e.er
	var routes []keptRoute
	for _, name := range append(slices.Clone(e.in.Tm), e.in.Open...) {
		k, res := e.route(name)
		if res != nil {
			return nil, nil, res
		}
		if beside == nil && e.read(k.file) {
			beside = k.file
		}
		if !e.isOpen(k.profile()) {
			routes = append(routes, k)
		}
	}
	if len(e.in.Tm) > 0 {
		row = rowWith(row, map[string]any{"keep": anyList(sortedSet(append(WayRoutes(er.env.Ledger, e.s.agentID), e.in.Tm...)))})
	}
	if len(routes) == 0 {
		return beside, row, nil
	}
	old, at := rowMap(row, "old"), e.s.holding(OpenProfile, "tls", "options")
	wants := func(k keptRoute) string {
		if was := rowText(old, k.name); was != "" && e.isOpen(was) {
			return was
		}
		return OpenProfile
	}
	if slices.ContainsFunc(routes, func(k keptRoute) bool { return wants(k) == OpenProfile }) {
		switch {
		case len(at) > 1 || len(at) == 1 && !e.stillOpen(at[0]):
			return nil, nil, e.no(PQOwnRoute, er.msg("There is a TLS profile named %(name)s already. Rename or delete it first", p("name", OpenProfile)))
		case len(at) == 1 && !e.read(at[0]), len(at) == 0 && beside == nil:
			return nil, nil, e.no(PQNoFile, er.msg("Traefik Manager found no config file that Traefik surely reads. A profile in a file that is not read would stop the routes that use it"))
		case len(at) == 0:
			e.s.changed(beside)
			put(treeSection(treeSection(beside.data, "tls"), "options"), OpenProfile, before)
			row = rowWith(row, map[string]any{"keepPrint": dictPrint(before)})
		}
	}
	for _, k := range routes {
		e.s.changed(k.file)
		e.plan.Moved = e.plan.Moved || slices.Contains(e.in.Tm, k.name)
		put(k.tls, "options", wants(k))
		old = rowWithout(old, k.name)
	}
	return beside, rowWith(row, map[string]any{"old": old}), nil
}

func (e *pqEdit) harden(row yamlrt.Map, target *rawFile) (yamlrt.Map, *EditResult) {
	er, closed, old := e.er, yamlrt.Map{}, copyMap(rowMap(row, "old"))
	for _, name := range e.in.Close {
		k, res := e.route(name)
		if res != nil {
			return nil, res
		}
		was := k.profile()
		if was == defaultProfile {
			continue
		}
		e.s.changed(k.file)
		popKey(k.tls, "options")
		closed = setItem(closed, name, was)
		if was != OpenProfile {
			old = setItem(old, name, was)
		}
	}
	step := yamlrt.Map{{Key: "default", Value: e.plan.State == PQOff}, {Key: "routes", Value: closed}, {Key: "sites", Value: anyList(NoteOf(er.env.Ledger, e.s.agentID).Sites)}}
	more := map[string]any{"until": e.in.Until, "at": e.in.Now, "step": step, "old": old}
	if e.plan.State == PQOff {
		checked, body, bad := e.body(strictVersion, anyList(e.in.Names))
		if bad != nil {
			return nil, er.tlsRefused(bad)
		}
		was := copyOf(e.def)
		if _, bad := editedProfile(e.def, body, checked); bad != nil {
			return nil, er.tlsRefused(bad)
		}
		e.s.changed(target)
		options := treeSection(treeSection(target.data, "tls"), "options")
		if _, isMap := options.M[defaultProfile].(*Dict); !isMap {
			put(options, defaultProfile, NewDict())
		}
		setFields(options.M[defaultProfile].(*Dict), strictVersion, e.in.Names)
		more["strict"], more["file"], more["made"], more["names"] = true, e.plan.File, e.plan.Made || rowTrue(rowMap(row, "before"), "made"), anyList(e.in.Names)
		more["minVersion"], more["curvePreferences"] = shownText(field(was, "minVersion")), anyList(profileTexts(field(was, "curvePreferences")))
	}
	return rowWith(row, more), nil
}

func (e *pqEdit) answer() *EditResult {
	until := rowNumber(e.row, "until")
	if until == 0 || rowTrue(e.row, "wait") {
		return e.answered()
	}
	if until <= e.in.Now {
		return e.no(PQTooLate, e.er.msg("The time is over. Traefik Manager goes back"))
	}
	if e.in.Do == PQConfirm {
		return e.done(rowWithout(e.row, rowStep...), false)
	}
	if rowTrue(e.row, "more") {
		return e.er.result()
	}
	return e.done(rowWith(e.row, map[string]any{"until": e.in.Until, "more": true}), false)
}

func (e *pqEdit) answered() *EditResult {
	return e.no(PQTooLate, e.er.msg("This was answered already. The card shows how it is now"))
}

func (e *pqEdit) back() *EditResult {
	step := rowMap(e.row, "step")
	if rowNumber(e.row, "until") == 0 {
		if e.plan.State != PQOff && !e.in.Auto {
			return e.answered()
		}
		return e.er.result()
	}
	row, old, before := rowWithout(e.row, rowStep...), copyMap(rowMap(e.row, "old")), rowMap(e.row, "before")
	if rowTrue(e.row, "tmNew") {
		row = rowWithout(row, "tm")
	}
	safe := before != nil && e.regive(rowMap(before, "tm"))
	if before != nil && !safe {
		e.plan.Changed = true
	}
	if (rowTrue(step, "default") || before != nil) && !safe {
		switch e.plan.State {
		case PQOn:
			if holdsMark(e.def) {
				return e.no(PQNotSafe, e.er.msg(pqByHand, p("file", e.plan.File)))
			}
			e.reopen()
			row = rowWithout(row, rowStrict...)
		case PQOff:
			row = rowWithout(row, rowStrict...)
		default:
			e.plan.Changed = true
		}
	}
	for _, it := range rowMap(step, "routes") {
		was, _ := it.Value.(string)
		k, res := e.route(it.Key)
		switch {
		case res == nil && k.profile() == was:
		case res == nil && k.profile() == defaultProfile && e.isOpen(was):
			e.s.changed(k.file)
			put(k.tls, "options", was)
		default:
			e.plan.Changed = true
			continue
		}
		old = rowWithout(old, it.Key)
	}
	if safe {
		switch {
		case e.plan.State == PQOff && e.home != nil && !holdsMark(e.def):
			e.s.changed(e.home)
			setFields(e.def, strictVersion, profileTexts(asPlainList(before, "names")))
			row = e.again(row, before)
		case e.plan.State == PQOn:
			row = e.again(row, before)
		default:
			e.plan.Changed = true
		}
	}
	more := map[string]any{"old": old}
	if step != nil {
		more["sites"] = asPlainList(step, "sites")
	} else {
		row = rowWithout(row, "wait")
	}
	switch {
	case e.plan.Changed:
		more["went"] = WentChanged
	case e.in.Auto:
		more["went"] = WentAuto
	}
	return e.done(rowWith(row, more), false)
}

func (e *pqEdit) again(row, before yamlrt.Map) yamlrt.Map {
	for _, key := range rowStrict {
		if v, noted := before.Get(key); noted {
			row = rowWith(row, map[string]any{key: v})
		}
	}
	return row
}

func (e *pqEdit) regive(was yamlrt.Map) bool {
	safe, wanted := true, []keptRoute{}
	for _, it := range was {
		profile, _ := it.Value.(string)
		k, res := e.route(it.Key)
		switch {
		case res == nil && k.profile() == defaultProfile && e.isOpen(profile):
			wanted = append(wanted, k)
		case res != nil || !e.isOpen(k.profile()):
			safe = false
		}
	}
	if !safe {
		return false
	}
	for _, k := range wanted {
		profile := rowText(was, k.name)
		e.s.changed(k.file)
		put(k.tls, "options", profile)
		e.plan.Moved = true
	}
	return true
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

func (e *pqEdit) noted() yamlrt.Map {
	if len(e.in.Hosts) == 0 {
		return e.row
	}
	return rowWith(e.row, map[string]any{"hosts": anyList(sortedSet(append(WayHosts(e.er.env.Ledger, e.s.agentID), e.in.Hosts...)))})
}

func (e *pqEdit) before() (minimum string, curves []string) {
	curves = profileTexts(asPlainList(e.base, "curvePreferences"))
	if s := e.in.Support; s.Known && !s.Newer {
		refused := s.Refused(curves)
		curves = slices.DeleteFunc(curves, func(c string) bool { return slices.Contains(refused, c) })
	}
	return rowText(e.base, "minVersion"), curves
}

func (e *pqEdit) stillOpen(f *rawFile) bool {
	return !strictCurves(profileTexts(field(asDict(sectionOf(f.data, "tls", "options").M[OpenProfile]), "curvePreferences")))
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
	if e.plan.State == PQOff && !strictRow(e.row) && !rowTrue(e.row, "wait") {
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
	row := rowWithout(rowWithout(rowWithout(e.row, rowStrict...), rowStep...), "wait", "went")
	if rowTrue(e.row, "tmNew") {
		row = rowWithout(row, "tm")
	}
	if _, chosen := row.Get("sites"); !chosen && len(profileTexts(asPlainList(row, "keep"))) == 0 {
		row = nil
	}
	return e.done(row, false)
}

func (e *pqEdit) reopen() {
	if e.soften() && e.def.Len() == 0 {
		e.dropEmpty(e.home, defaultProfile)
	}
}

func (e *pqEdit) soften() (made bool) {
	made = rowTrue(e.base, "made")
	e.s.changed(e.home)
	if strictRow(e.base) {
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
	return made
}

func (e *pqEdit) unkeep() *EditResult {
	var routes []keptRoute
	noted := append(profileTexts(asPlainList(e.row, "keep")), profileTexts(asPlainList(e.row, "sites"))...)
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
	}
	row := rowWithout(e.row, "keep", "keepPrint", "hosts", "sites", "old", "wait", "went", "at", "tm", "tmNew")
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
