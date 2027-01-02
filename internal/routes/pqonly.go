package routes

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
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
	SharedProfile = "compatible"
	tmOpened      = "tmOpened"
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
	rowStep   = []string{"until", "step", "more", "before", "tmNew", "undo"}
)

type PQOnlyInput struct {
	Do                string
	Force, Auto       bool
	Names             []string
	Tm, TmAll, Hosts  []string
	Open, Close, Read []string
	Shut, Others      []string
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
	TmOpen  bool
	Merged  []string
	Lost    []string
	LostWhy []*i18n.Spec
	Profile string
	Instead *i18n.Spec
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
	Undo       bool
	TmOpen     bool
	Tm, Prove  bool
	Reopened   bool
	Went       string
	Sites      []string
	Returned   []string
	Chosen     bool
	At         int64
}

func NoteOf(ledger yamlrt.Map, agentID string) (n PQNote) {
	row := pqRow(ledger, agentID)
	n.Until, n.At = rowNumber(row, "until"), rowNumber(row, "at")
	n.More, n.Wait = rowTrue(row, "more"), rowTrue(row, "wait")
	n.Went, n.Sites = rowText(row, "went"), profileTexts(asPlainList(row, "sites"))
	_, n.Chosen = row.Get("sites")
	n.Returned = profileTexts(asPlainList(row, "returned"))
	n.Undo, n.TmOpen = rowMap(row, "undo") != nil, rowTrue(row, tmOpened)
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

func OwnSites(ledger yamlrt.Map, agentID string) (names []string) {
	for _, it := range rowMap(pqRow(ledger, agentID), "old") {
		names = append(names, it.Key)
	}
	return names
}

func NoteRoutes(ledger yamlrt.Map, agentID string, now *Followed) yamlrt.Map {
	row := pqRow(ledger, agentID)
	if now.Keep != nil {
		row = rowWith(row, map[string]any{"keep": anyList(now.Keep)})
	}
	for _, name := range slices.Sorted(maps.Keys(now.Own)) {
		more := map[string]any{}
		for _, key := range []string{"old", "own"} {
			if v, noted := rowMap(row, key).Get(name); noted {
				m := delItem(copyMap(rowMap(row, key)), name)
				for _, next := range now.Own[name] {
					m = setItem(m, next, v)
				}
				more[key] = m
			}
		}
		row = rowWith(row, more)
	}
	return setItem(copyMap(ledger), pqLedgerKey(agentID), row)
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
	mine bool
	was  *Dict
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
	before, row := e.openBefore(), yamlrt.Map(e.noted())
	row, res := e.shut(row)
	if res != nil {
		return res
	}
	e.plan.Profile, e.plan.Instead = e.openName(before)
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
	e.plan.Made, e.plan.Next = e.home == nil, e.plan.State == PQOff || len(e.in.Close) > 0 || len(e.plan.Merged) > 0 || rowMap(row, "undo") != nil && rowTrue(row, "wait")
	if !e.plan.Next {
		row = rowWithout(row, "undo", tmOpened)
	}
	e.plan.print = []any{e.in.TmAll, e.in.Open, e.in.Close, e.in.Names, e.plan.File, dictPrint(before), e.plan.State, e.in.Strict, e.plan.Profile}
	row = rowWith(row, map[string]any{"sites": anyList(sortedSet(slices.Clone(e.in.Open)))})
	row = rowWithout(row, "wait", "went")
	if e.in.Do == PQPrepare {
		if e.plan.Next {
			row = rowWith(row, map[string]any{"wait": true})
			if rowMap(row, "before") != nil || rowMap(row, "undo") != nil {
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
	if !rowTrue(row, "wait") {
		row = rowWithout(row, tmOpened)
	}
	if !e.in.Strict {
		if rowTrue(row, "tm") && len(e.in.Tm) > 0 && e.plan.State == PQOn {
			row = rowWith(row, map[string]any{tmOpened: true})
		}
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
		if e.theirs(row, k.name, k.profile()) {
			row = e.remember(row, k.name, k.profile())
		}
		e.s.changed(k.file)
		popKey(k.tls, "options")
	}
	e.plan.Moved = true
	return row, nil
}

func (e *pqEdit) give(row yamlrt.Map, before *Dict) (beside *rawFile, _ yamlrt.Map, _ *EditResult) {
	er := e.er
	var routes []keptRoute
	for _, shown := range e.in.TmAll {
		name, own := strings.CutSuffix(shown, "@"+ownFiles)
		if k, res := e.route(name); own && res == nil && beside == nil && e.read(k.file) {
			beside = k.file
		}
	}
	for _, name := range append(slices.Clone(e.in.Tm), e.in.Open...) {
		k, res := e.route(name)
		if res != nil {
			return nil, nil, res
		}
		if beside == nil && e.read(k.file) {
			beside = k.file
		}
		if k.profile() == OpenProfile && e.plan.Profile != OpenProfile && e.ownOpen() {
			continue
		}
		if !e.isOpen(k.profile()) {
			routes = append(routes, k)
		}
	}
	if len(e.in.Tm) > 0 {
		row = rowWith(row, map[string]any{"keep": anyList(sortedSet(append(WayRoutes(er.env.Ledger, e.s.agentID), e.in.Tm...)))})
	}
	moving := e.moving()
	for _, k := range moving {
		if beside == nil && e.read(k.file) {
			beside = k.file
		}
	}
	if len(routes)+len(moving) == 0 {
		return beside, row, nil
	}
	open := e.plan.Profile
	old, at := rowMap(row, "old"), e.s.holding(open, "tls", "options")
	wants := func(k keptRoute) string {
		if was := rowText(old, k.name); was != "" && e.isOpen(was) {
			return was
		}
		return open
	}
	if len(moving) > 0 || slices.ContainsFunc(routes, func(k keptRoute) bool { return wants(k) == open }) {
		switch {
		case len(at) > 1 || len(at) == 1 && (!e.isOpen(open) || open == OpenProfile && !e.ownOpen()):
			return nil, nil, e.no(PQOwnRoute, er.msg("There is a TLS profile named %(name)s already. Rename or delete it first", p("name", open)))
		case len(at) == 1 && !e.read(at[0]), len(at) == 0 && beside == nil:
			return nil, nil, e.no(PQNoFile, er.msg("Traefik Manager found no config file that Traefik surely reads. A profile in a file that is not read would stop the routes that use it"))
		case len(at) == 0:
			e.s.changed(beside)
			put(treeSection(treeSection(beside.data, "tls"), "options"), open, before)
			row, e.mine = rowWith(row, map[string]any{madeKey(open): dictPrint(before)}), true
		}
	}
	gave, undo := profileTexts(asPlainList(row, "gave")), copyMap(rowMap(rowMap(row, "undo"), "routes"))
	for _, k := range append(routes, moving...) {
		was, next := k.profile(), wants(k)
		if was == OpenProfile {
			next = open
			e.plan.Merged = append(e.plan.Merged, k.name)
		}
		tm := slices.Contains(e.in.Tm, k.name) || slices.Contains(e.in.TmAll, k.name+"@"+ownFiles)
		e.s.changed(k.file)
		e.plan.Moved = e.plan.Moved || tm
		put(k.tls, "options", next)
		old = rowWithout(old, k.name)
		if next == SharedProfile {
			gave = append(gave, k.name)
		}
		if _, noted := undo.Get(k.name); !noted && (was != defaultProfile || e.plan.Now != PQOff && !tm) {
			undo = setItem(undo, k.name, was)
		}
	}
	slices.Sort(e.plan.Merged)
	row = rowWith(row, map[string]any{"old": old})
	if gave = sortedSet(gave); len(gave) > 0 {
		row = rowWith(row, map[string]any{"gave": anyList(gave)})
	}
	if len(undo) > 0 {
		sites := asPlainList(rowMap(row, "undo"), "sites")
		if sites == nil {
			sites = anyList(NoteOf(er.env.Ledger, e.s.agentID).Sites)
		}
		row = rowWith(row, map[string]any{"undo": yamlrt.Map{{Key: "routes", Value: undo}, {Key: "sites", Value: sites}}})
	}
	return beside, row, nil
}

func madeKey(profile string) string {
	if profile == OpenProfile {
		return "keepPrint"
	}
	return "openPrint"
}

func (e *pqEdit) ours(profile string) bool {
	at := e.s.holding(profile, "tls", "options")
	return len(at) == 1 && dictPrint(asDict(sectionOf(at[0].data, "tls", "options").M[profile])) == rowText(e.row, madeKey(profile))
}

func (e *pqEdit) ownOpen() bool {
	at := e.s.holding(OpenProfile, "tls", "options")
	return len(at) == 1 && (e.ours(OpenProfile) || fitsOpen(asDict(sectionOf(at[0].data, "tls", "options").M[OpenProfile]), e.openBefore()) == nil)
}

func (e *pqEdit) openBefore() *Dict {
	if e.was == nil {
		e.was = e.openCopy()
	}
	return e.was
}

func (e *pqEdit) openName(before *Dict) (string, *i18n.Spec) {
	at := e.s.holding(SharedProfile, "tls", "options")
	name := p("name", SharedProfile)
	switch {
	case (slices.Contains(e.in.Others, OpenProfile) || len(e.s.profilePoints(OpenProfile)) > 0) && e.isOpen(OpenProfile) && e.ownOpen():
		return OpenProfile, saying("A label or an entry point uses the TLS profile %(name)s, which Traefik Manager cannot change there", p("name", OpenProfile))
	case len(at) == 0 && (slices.Contains(e.in.Others, SharedProfile) || e.used(SharedProfile)):
		return OpenProfile, saying("Routes use the TLS profile %(name)s, but Traefik Manager does not see the file it is in", name)
	case len(at) == 0:
		return SharedProfile, nil
	case len(at) > 1:
		return OpenProfile, saying("The TLS profile %(name)s is in more than one file", name)
	case !e.read(at[0]):
		return OpenProfile, saying("It is not certain that Traefik reads the file with the TLS profile %(name)s", name)
	case e.ours(SharedProfile) && e.isOpen(SharedProfile):
		return SharedProfile, nil
	}
	if why := fitsOpen(asDict(sectionOf(at[0].data, "tls", "options").M[SharedProfile]), before); why != nil {
		return OpenProfile, why
	}
	return SharedProfile, nil
}

var tlsRank = map[string]int{"VersionTLS10": 10, "VersionTLS11": 11, "": 12, "VersionTLS12": 12, "VersionTLS13": 13}

func fitsOpen(d, before *Dict) *i18n.Spec {
	name := p("name", SharedProfile)
	lowest, known := tlsRank[shownText(field(d, "minVersion"))]
	rest := func(d *Dict) string {
		d = copyOf(d)
		key, _ := anyCase(d, "minVersion")
		popKey(d, key)
		return dictPrint(d)
	}
	switch {
	case holdsMark(d) || !known:
		return saying("Traefik Manager cannot see what the TLS profile %(profile)s allows", p("profile", SharedProfile))
	case field(d, "clientAuth") != nil:
		return saying("The TLS profile %(name)s asks for a client certificate", name)
	case strictCurves(profileTexts(field(d, "curvePreferences"))), lowest > max(tlsRank[""], tlsRank[shownText(field(before, "minVersion"))]):
		return saying("The TLS profile %(name)s refuses older devices", name)
	case lowest < tlsRank[shownText(field(before, "minVersion"))]:
		return saying("The TLS profile %(name)s accepts older TLS versions than your profile default did", name)
	case rest(d) != rest(before):
		return saying("The TLS profile %(name)s has other settings than your profile default had", name)
	}
	return nil
}

func (e *pqEdit) moving() (out []keptRoute) {
	if e.plan.Profile == OpenProfile || !e.isOpen(OpenProfile) || !e.ownOpen() {
		return nil
	}
	for _, f := range e.s.list {
		routers := sectionOf(f.data, "http", "routers")
		for _, name := range routers.keys() {
			tls, isMap := asDict(routers.M[name]).GetOr("tls", nil).(*Dict)
			if k := (keptRoute{f, name, tls}); isMap && k.profile() == OpenProfile && !slices.Contains(e.in.Close, name) && !slices.Contains(e.in.Shut, name) {
				out = append(out, k)
			}
		}
	}
	return out
}

func (e *pqEdit) drop(profile string) {
	if !e.ours(profile) || slices.Contains(e.in.Others, profile) || e.used(profile) {
		return
	}
	at := e.s.holding(profile, "tls", "options")[0]
	e.s.changed(at)
	e.dropEmpty(at, profile)
	e.mine = true
}

func (e *pqEdit) harden(row yamlrt.Map, target *rawFile) (yamlrt.Map, *EditResult) {
	er, closed := e.er, yamlrt.Map{}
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
		if e.theirs(row, name, was) {
			row = e.remember(row, name, was)
		}
	}
	step := yamlrt.Map{{Key: "default", Value: e.plan.State == PQOff}, {Key: "routes", Value: closed}, {Key: "sites", Value: anyList(NoteOf(er.env.Ledger, e.s.agentID).Sites)}}
	more := map[string]any{"until": e.in.Until, "at": e.in.Now, "step": step}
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
		e.drop(OpenProfile)
		return e.done(rowWithout(rowWithout(e.row, rowStep...), tmOpened, "returned"), true)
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
		for _, it := range rowMap(before, "tm") {
			old = rowWithout(old, it.Key)
		}
	}
	undo := rowMap(e.row, "undo")
	e.undo(rowMap(undo, "routes"))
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
	e.plan.TmOpen = rowTrue(e.row, tmOpened)
	more := map[string]any{"old": old}
	if step != nil {
		more["sites"] = asPlainList(step, "sites")
	}
	if undo != nil {
		more["sites"] = asPlainList(undo, "sites")
		var gave []string
		for _, name := range profileTexts(asPlainList(row, "gave")) {
			if _, took := rowMap(undo, "routes").Get(name); !took {
				gave = append(gave, name)
			}
		}
		more["gave"] = anyList(gave)
	}
	if row = rowWithout(row, "wait"); !strictRow(row) && len(old) > 0 {
		row = e.restore(rowWith(row, map[string]any{"old": old}))
		more["old"] = rowMap(row, "old")
	}
	switch {
	case e.plan.Changed:
		more["went"] = WentChanged
	case e.in.Auto:
		more["went"] = WentAuto
	}
	return e.done(rowWith(row, more), false)
}

func (e *pqEdit) undo(routes yamlrt.Map) {
	var list []keptRoute
	for _, it := range routes {
		was, _ := it.Value.(string)
		k, res := e.route(it.Key)
		switch {
		case res == nil && k.profile() == was:
		case res != nil || !slices.Contains([]string{SharedProfile, OpenProfile}, k.profile()) || was != defaultProfile && !e.isOpen(was):
			e.plan.Changed = e.plan.Changed || res != nil || k.profile() != defaultProfile || was == defaultProfile
		default:
			list = append(list, k)
		}
	}
	at := e.s.holding(SharedProfile, "tls", "options")
	last := len(at) == 1 && !slices.Contains(e.s.out, at[0])
	if last {
		slices.SortStableFunc(list, func(a, b keptRoute) int { return boolRank(a.file == at[0]) - boolRank(b.file == at[0]) })
	}
	for _, k := range list {
		was := rowText(routes, k.name)
		e.s.changed(k.file)
		e.plan.Moved = true
		if was == defaultProfile {
			popKey(k.tls, "options")
			continue
		}
		put(k.tls, "options", was)
	}
	if last {
		e.drop(SharedProfile)
	}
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
	row := e.restore(rowWithout(rowWithout(rowWithout(e.row, rowStrict...), rowStep...), "wait", "went", tmOpened))
	if e.plan.State != PQOff {
		e.reopen()
	}
	if rowTrue(e.row, "tmNew") {
		row = rowWithout(row, "tm")
	}
	if _, chosen := row.Get("sites"); !chosen && len(profileTexts(asPlainList(row, "keep"))) == 0 && len(rowMap(row, "old")) == 0 {
		row = nil
	}
	return e.done(row, false)
}

func (e *pqEdit) theirs(row yamlrt.Map, name, was string) bool {
	return (was != OpenProfile || !e.ownOpen()) && !slices.Contains(profileTexts(asPlainList(row, "gave")), name)
}

func (e *pqEdit) remember(row yamlrt.Map, name, was string) yamlrt.Map {
	old, own := copyMap(rowMap(row, "old")), copyMap(rowMap(row, "own"))
	if at := e.s.holding(was, "tls", "options"); len(at) == 1 {
		own = setItem(own, name, traitsOf(asDict(sectionOf(at[0].data, "tls", "options").M[was])))
	}
	return rowWith(row, map[string]any{"old": setItem(old, name, was), "own": own})
}

func (e *pqEdit) lose(name, profile, why string) {
	e.plan.Lost = append(e.plan.Lost, name+" ("+profile+")")
	e.plan.LostWhy = append(e.plan.LostWhy, &i18n.Spec{ID: why, Params: []i18n.Param{p("site", name), p("profile", profile)}})
}

func (e *pqEdit) disabled(name string) bool {
	return slices.ContainsFunc(e.er.disabled.keys(), func(key string) bool {
		agent, id := snapshotScope(key)
		_, plain := splitID(id)
		return agent == e.s.agentID && plain == name && refText(asDict(e.er.disabled.M[key]).GetOr("protocol", "http")) == "http"
	})
}

func (e *pqEdit) restore(row yamlrt.Map) yamlrt.Map {
	left, own, back := yamlrt.Map{}, rowMap(row, "own"), []string{}
	for _, it := range rowMap(row, "old") {
		was, _ := it.Value.(string)
		k, res := e.route(it.Key)
		if res != nil {
			off := e.disabled(it.Key)
			if off || e.in.Do != PQUnkeep {
				left = setItem(left, it.Key, was)
			}
			if off {
				e.lose(it.Key, was, "%(site)s: the route is disabled, it gets its TLS profile %(profile)s back when you enable it")
			} else {
				e.lose(it.Key, was, "%(site)s: the route with the TLS profile %(profile)s was not found")
			}
			continue
		}
		if k.profile() != defaultProfile {
			continue
		}
		at := e.s.holding(was, "tls", "options")
		if len(at) != 1 || len(e.in.Read) > 0 && !e.read(at[0]) || e.weaker(asDict(sectionOf(at[0].data, "tls", "options").M[was]), rowMap(own, it.Key)) {
			e.lose(it.Key, was, "%(site)s: its TLS profile %(profile)s is gone or accepts more than before, so it uses the profile default now")
			continue
		}
		e.s.changed(k.file)
		put(k.tls, "options", was)
		back = append(back, it.Key)
	}
	kept := yamlrt.Map{}
	for _, it := range own {
		if _, still := left.Get(it.Key); still {
			kept = append(kept, it)
		}
	}
	return rowWith(rowWithout(row, "old", "own", "returned"), map[string]any{"old": left, "own": kept, "returned": anyList(back)})
}

func traitsOf(d *Dict) yamlrt.Map {
	out := yamlrt.Map{{Key: "minversion", Value: shownText(field(d, "minVersion"))}}
	for _, key := range slices.Sorted(slices.Values(d.keys())) {
		if name := strings.ToLower(key); name != "minversion" {
			one := NewDict()
			put(one, name, d.M[key])
			out = setItem(out, name, dictPrint(one))
		}
	}
	return out
}

func (e *pqEdit) weaker(d *Dict, then yamlrt.Map) bool {
	if len(then) == 0 {
		then = traitsOf(e.openBefore())
	}
	return weakerThan(d, then)
}

func weakerThan(d *Dict, then yamlrt.Map) bool {
	if holdsMark(d) {
		return true
	}
	now := traitsOf(d)
	return tlsRank[rowText(now, "minversion")] < tlsRank[rowText(then, "minversion")] || slices.ContainsFunc(then, func(it yamlrt.Item) bool {
		return it.Key != "minversion" && rowText(now, it.Key) != it.Value
	})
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
	gave, own := profileTexts(asPlainList(e.row, "gave")), e.ownOpen()
	for _, f := range e.s.list {
		for _, ref := range tlsRefs(f.data) {
			if ref.names(SharedProfile) && slices.Contains(gave, ref.owner) && sectionOf(f.data, "http", "routers").Has(ref.owner) {
				routes = append(routes, keptRoute{f, ref.owner, ref.in})
			}
			if ref.names(OpenProfile) && own && sectionOf(f.data, "http", "routers").Has(ref.owner) {
				if !slices.Contains(noted, ref.owner) {
					e.plan.Unsure = true
				}
				routes = append(routes, keptRoute{f, ref.owner, ref.in})
			}
		}
	}
	at := e.s.holding(OpenProfile, "tls", "options")
	if !own {
		at = nil
	}
	if len(routes) == 0 && len(at) == 0 && len(noted) == 0 && len(rowMap(e.row, "old")) == 0 {
		return e.er.result()
	}
	ours := len(at) == 1 && dictPrint(asDict(sectionOf(at[0].data, "tls", "options").M[OpenProfile])) == rowText(e.row, "keepPrint")
	e.plan.Unsure = e.plan.Unsure || len(at) > 0 && !ours
	if e.plan.Unsure && !e.in.Force {
		return e.no(PQNeedsForm, e.er.msg("Traefik Manager has no note that it made all of this. Look at it before you remove it"))
	}
	homes := append(slices.Clone(at), e.s.holding(SharedProfile, "tls", "options")...)
	holds := func(k keptRoute) int { return boolRank(slices.Contains(homes, k.file)) }
	slices.SortStableFunc(routes, func(a, b keptRoute) int { return holds(a) - holds(b) })
	for _, r := range routes {
		e.s.changed(r.file)
		popKey(r.tls, "options")
	}
	row, done := e.row, []string{"keep", "keepPrint", "hosts", "sites", "wait", "went", "at", "tm", "tmNew", "gave", "openPrint", tmOpened}
	if e.plan.State == PQOff {
		if row, done = e.restore(row), append(done, "returned"); len(rowMap(row, "old")) == 0 {
			done = append(done, "old", "own")
		}
	}
	if len(at) == 1 && !e.used(OpenProfile) && !slices.Contains(e.in.Others, OpenProfile) {
		e.s.changed(at[0])
		e.dropEmpty(at[0], OpenProfile)
	}
	e.drop(SharedProfile)
	row = rowWithout(row, done...)
	if !strictRow(row) && len(rowMap(row, "old")) == 0 {
		row = nil
	}
	return e.done(row, false)
}

func (e *pqEdit) used(profile string) bool {
	if len(e.s.profilePoints(profile)) > 0 {
		return true
	}
	for _, f := range e.s.list {
		if slices.ContainsFunc(tlsRefs(f.data), func(r svcRef) bool { return r.names(profile) }) {
			return true
		}
	}
	return slices.ContainsFunc(e.s.disabledTLSRefs(), func(r svcRef) bool { return r.names(profile) })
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
		if err1 != nil || err2 != nil || old.Broken() || next.Broken() || !pqSame(old.Display, next.Display, nil) || !e.mine && !sameShared(old.Display, next.Display) {
			return false
		}
		e.plan.Changes = append(e.plan.Changes, PQFileChange{e.label(f), before, after})
	}
	return true
}

func sameShared(a, b *Dict) bool {
	x, y := sectionOf(a, "tls", "options"), sectionOf(b, "tls", "options")
	return x.Has(SharedProfile) == y.Has(SharedProfile) && dictPrint(asDict(x.M[SharedProfile])) == dictPrint(asDict(y.M[SharedProfile]))
}

func pqMayChange(path []string) bool {
	switch {
	case len(path) == 4 && path[0] == "tls" && path[1] == "options" && path[2] == defaultProfile:
		return strings.EqualFold(path[3], "minVersion") || strings.EqualFold(path[3], "curvePreferences")
	case len(path) == 3 && path[0] == "tls" && path[1] == "options":
		return path[2] == OpenProfile || path[2] == SharedProfile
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
