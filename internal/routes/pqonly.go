package routes

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

type PQOnlyInput struct {
	Undo, Force  bool
	File         string
	Names        []string
	Keep         []string
	Agent        *SaveAgent
	UnknownAgent bool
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
	Remains bool
	Kept    []string
	Left    []string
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

func PQOnlyKept(ledger yamlrt.Map, agentID string) []string {
	return profileTexts(asPlainList(pqRow(ledger, agentID), "keep"))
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

func PQOnly(env *EditEnv, in PQOnlyInput) (*EditResult, *PQOnlyPlan, error) {
	var plan *PQOnlyPlan
	res, err := env.attempt(func(er *editRun) *EditResult {
		plan = &PQOnlyPlan{State: PQOff}
		s := &pqEdit{er: er, in: in, plan: plan}
		if in.Undo {
			return s.off()
		}
		return s.on()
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
	return nil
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
	minimum, curves := shownText(def.GetOr("minVersion", nil)), profileTexts(def.GetOr("curvePreferences", nil))
	e.plan.Now = map[string]any{"minVersion": minimum, "curvePreferences": anyList(curves)}
	pq := len(curves) > 0 && !slices.ContainsFunc(curves, tlsnames.Classic)
	switch {
	case e.row == nil && pq:
		return PQForeign
	case e.row == nil:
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
		case refText(orBlank(found[0].tls.GetOr("options", nil))) == OpenProfile && slices.Contains(e.keptBefore(), name):
			continue
		case !isDefaultProfile(found[0].tls.GetOr("options", nil)):
			return nil, e.no(PQOwnRoute, er.msg("The route %(name)s has a TLS profile of its own", p("name", name)))
		}
		kept = append(kept, found[0])
	}
	return kept, nil
}

func (e *pqEdit) on() *EditResult {
	er := e.er
	if res := e.open(); res != nil {
		return res
	}
	def, isMap := e.profile()
	if !isMap {
		return e.no(PQNotSafe, er.msg(pqByHand, p("file", e.plan.File)))
	}
	if e.plan.State = e.state(def); e.plan.State != PQOff {
		return er.result()
	}
	e.plan.Remains = e.row != nil
	if len(e.s.list) == 0 {
		return e.no(PQNoFile, er.msg("There is no config file to write to"))
	}
	target := e.home
	if target == nil {
		target = e.s.list[0]
		if e.in.File != "" {
			i := slices.Index(e.plan.Files, e.in.File)
			if i < 0 {
				return e.no(PQNoFile, er.msg(fileNoUse, p("file", e.in.File)))
			}
			target = e.s.list[i]
		}
		e.plan.File, e.plan.Made = e.label(target), true
	}
	if holdsMark(def) {
		return e.no(PQNotSafe, er.msg(pqByHand, p("file", e.plan.File)))
	}
	kept, res := e.routesToKeep()
	if res != nil {
		return res
	}
	checked, body, bad := e.body(strictVersion, anyList(e.in.Names))
	if bad != nil {
		return er.tlsRefused(bad)
	}
	before := copyOf(def)
	if _, bad := editedProfile(def, body, checked); bad != nil {
		return er.tlsRefused(bad)
	}
	at, print := e.s.holding(OpenProfile, "tls", "options"), ""
	ours := e.oursStill(at)
	if ours {
		e.plan.Kept, print = e.keptBefore(), rowText(e.row, "keepPrint")
	}
	if len(kept) > 0 {
		if len(at) > 0 && !ours {
			return e.no(PQOwnRoute, er.msg("There is a TLS profile named %(name)s already. Rename or delete it first", p("name", OpenProfile)))
		}
		slices.SortStableFunc(kept, func(a, b keptRoute) int { return boolRank(a.file == target) - boolRank(b.file == target) })
		open := copyOf(before)
		if open.Len() == 0 {
			open.Set("minVersion", "VersionTLS12")
		}
		if !ours {
			print = dictPrint(open)
		}
		for i, k := range kept {
			e.s.changed(k.file)
			if i == 0 && !ours {
				put(treeSection(treeSection(k.file.data, "tls"), "options"), OpenProfile, open)
			}
			put(k.tls, "options", OpenProfile)
			e.plan.Kept = append(e.plan.Kept, k.name)
		}
		e.s.out = slices.DeleteFunc(e.s.out, func(f *rawFile) bool { return f == target })
	}
	e.s.changed(target)
	options := treeSection(treeSection(target.data, "tls"), "options")
	if _, isMap := options.M[defaultProfile].(*Dict); !isMap {
		put(options, defaultProfile, NewDict())
	}
	setFields(options.M[defaultProfile].(*Dict), strictVersion, e.in.Names)
	out := e.s.finishWith(false)
	if !e.onlyAllowed(out) {
		return e.no(PQNotSafe, er.msg(pqByHand, p("file", e.plan.File)))
	}
	row := yamlrt.Map{{Key: "kind", Value: PQOnlyKind}, {Key: "file", Value: e.plan.File}, {Key: "made", Value: e.plan.Made},
		{Key: "names", Value: anyList(e.in.Names)}, {Key: "minVersion", Value: shownText(before.GetOr("minVersion", nil))},
		{Key: "curvePreferences", Value: anyList(profileTexts(before.GetOr("curvePreferences", nil)))}, {Key: "keep", Value: anyList(e.plan.Kept)}, {Key: "keepPrint", Value: print}}
	out.LedgerAfter, out.SaveLedger, out.LedgerFirst = setItem(copyMap(er.env.Ledger), pqLedgerKey(e.s.agentID), row), true, true
	out.Saved = defaultProfile
	return out
}

func setFields(profile *Dict, minimum string, curves []string) {
	if minimum == "" {
		popKey(profile, "minVersion")
	} else if shownText(profile.GetOr("minVersion", nil)) != minimum {
		put(profile, "minVersion", minimum)
	}
	if len(curves) == 0 {
		popKey(profile, "curvePreferences")
	} else if !slices.Equal(profileTexts(profile.GetOr("curvePreferences", nil)), curves) {
		put(profile, "curvePreferences", anyList(curves))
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
	if res := e.open(); res != nil {
		return res
	}
	def, isMap := e.profile()
	if !isMap {
		return e.no(PQNotSafe, er.msg(pqByHand, p("file", e.plan.File)))
	}
	e.plan.State = e.state(def)
	if e.plan.State == PQOff && e.row == nil {
		return er.result()
	}
	if (e.plan.State == PQChanged || e.plan.State == PQForeign) && !e.in.Force {
		return e.no(PQNeedsForm, er.msg("The TLS profile default is not what Traefik Manager wrote. Look at it before you go back"))
	}
	if holdsMark(def) {
		return e.no(PQNotSafe, er.msg(pqByHand, p("file", e.plan.File)))
	}
	if e.plan.State != PQOff {
		e.reopen(def)
	}
	e.closeKept()
	out := e.s.finishWith(false)
	if !e.onlyAllowed(out) {
		return e.no(PQNotSafe, er.msg(pqByHand, p("file", e.plan.File)))
	}
	if e.row != nil {
		out.LedgerAfter, out.SaveLedger = delItem(copyMap(er.env.Ledger), pqLedgerKey(e.s.agentID)), true
	}
	out.Deleted = defaultProfile
	return out
}

func (e *pqEdit) reopen(def *Dict) {
	made, _ := e.row.Get("made")
	e.s.changed(e.home)
	if e.row != nil {
		setFields(def, rowText(e.row, "minVersion"), profileTexts(asPlainList(e.row, "curvePreferences")))
	} else {
		popKey(def, "curvePreferences")
	}
	if made == true && def.Len() == 0 {
		e.dropEmpty(e.home, defaultProfile)
	}
}

func (e *pqEdit) oursStill(at []*rawFile) bool {
	return len(profileTexts(asPlainList(e.row, "keep"))) > 0 && len(at) == 1 &&
		dictPrint(asDict(sectionOf(at[0].data, "tls", "options").M[OpenProfile])) == rowText(e.row, "keepPrint")
}

func (e *pqEdit) keptBefore() (names []string) {
	for _, f := range e.s.list {
		for _, ref := range tlsRefs(f.data) {
			if ref.names(OpenProfile) && slices.Contains(profileTexts(asPlainList(e.row, "keep")), ref.owner) && !slices.Contains(names, ref.owner) {
				names = append(names, ref.owner)
			}
		}
	}
	return names
}

func (e *pqEdit) closeKept() {
	var routes []keptRoute
	names := profileTexts(asPlainList(e.row, "keep"))
	for _, f := range e.s.list {
		for _, ref := range tlsRefs(f.data) {
			if ref.names(OpenProfile) && slices.Contains(names, ref.owner) && sectionOf(f.data, "http", "routers").Has(ref.owner) {
				routes = append(routes, keptRoute{f, ref.owner, ref.in})
			}
		}
	}
	at := e.s.holding(OpenProfile, "tls", "options")
	ours := e.oursStill(at)
	if ours {
		slices.SortStableFunc(routes, func(a, b keptRoute) int { return boolRank(a.file == at[0]) - boolRank(b.file == at[0]) })
	}
	for _, r := range routes {
		e.s.changed(r.file)
		popKey(r.tls, "options")
	}
	if !ours || e.openUsed() || at[0] == e.home && slices.ContainsFunc(routes, func(r keptRoute) bool { return r.file != e.home }) {
		if len(at) > 0 && len(names) > 0 {
			e.plan.Left = append(e.plan.Left, OpenProfile)
		}
		return
	}
	e.s.changed(at[0])
	e.dropEmpty(at[0], OpenProfile)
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
		return path[3] == "minVersion" || path[3] == "curvePreferences"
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
