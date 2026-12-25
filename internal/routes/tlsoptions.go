package routes

import (
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/tlsnames"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

const (
	tlsTaken   = "A TLS profile named %(name)s already exists"
	noClientCA = "NoClientCert"
)

var clientAuthTypes = []string{noClientCA, "RequestClientCert", "RequireAnyClientCert", "VerifyClientCertIfGiven", "RequireAndVerifyClientCert"}

type TLSOptionInput struct {
	Body         yamlrt.Map
	Name         string
	ConfigFile   string
	Force        bool
	Agent        *SaveAgent
	UnknownAgent bool
}

func TLSOptionsList(files []*Parsed, short func(path string) string) []any {
	out := []any{}
	for _, f := range files {
		profiles := asDict(asDict(f.Display.GetOr("tls", nil)).GetOr("options", nil))
		for _, name := range profiles.Keys {
			out = append(out, sendableRow(tlsRow(f, name, profiles.M[name], short(f.Path))))
		}
	}
	return out
}

func tlsRow(f *Parsed, name string, def any, short string) map[string]any {
	profile := asDict(def)
	auth := asDict(profile.GetOr("clientAuth", nil))
	row := map[string]any{"name": name, "configFile": short, "configFilePath": f.Path, "sniStrict": showTrue(profile.GetOr("sniStrict", false)), "yaml": shownTLSOption(f, name, def)}
	for key, def := range map[string]any{"minVersion": "", "maxVersion": "", "cipherSuites": []any{}, "curvePreferences": []any{}, "alpnProtocols": []any{}} {
		row[key] = Plain(profile.GetOr(key, def))
	}
	row["clientAuthType"], row["clientAuthCAs"] = Plain(auth.GetOr("clientAuthType", "")), Plain(auth.GetOr("caFiles", []any{}))
	return row
}

func shownTLSOption(f *Parsed, name string, def any) (text string) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(bail); !ok {
				panic(r)
			}
			options, tls, top := NewDict(), NewDict(), NewDict()
			options.Set(name, orDict(def))
			tls.Set("options", options)
			top.Set("tls", tls)
			text = dumpPlain(top)
		}
	}()
	return dumpTLSOption(f, name, asDict(def).Len() == 0)
}

func dumpTLSOption(f *Parsed, name string, empty bool) string {
	if f.doc == nil || f.templated || f.doc.Root == nil {
		stop("profile dump source")
	}
	root := f.doc.Root
	tls, _ := f.mapValue(root, "tls")
	options, _ := f.mapValue(tls, "options")
	v, vi := f.mapValue(options, name)
	plainTree(v)
	if empty {
		v = yamlrt.NewMapping()
	} else if f.doc.OddNotes() {
		stop("profile comments")
	}
	key := *options.Content[vi]
	key.HeadComment, key.LineComment, key.FootComment = "", "", ""
	wrap := func(k, v *yaml.Node) *yaml.Node {
		m := yamlrt.NewMapping()
		m.Content = []*yaml.Node{k, v}
		return m
	}
	profile := wrap(&key, v)
	if !empty {
		f.doc.TakeNotes(options, name, profile, name)
	}
	text := string(f.doc.Dump(wrap(yamlrt.NewKey("tls"), wrap(yamlrt.NewKey("options"), profile))))
	checkWidth(text)
	return text
}

func TLSOptionSave(env *EditEnv, in TLSOptionInput) (*EditResult, error) {
	res, err := planTLSOptionSave(env, in)
	if err == nil {
		return res, nil
	}
	if no := takenTLSOption(env, in); no != nil {
		return no, nil
	}
	return nil, err
}

func planTLSOptionSave(env *EditEnv, in TLSOptionInput) (*EditResult, error) {
	return env.attempt(func(er *editRun) *EditResult {
		return onlyRefusals(er.tlsOptionSave(in), !er.text && holdsMarker(in.Body))
	}, bodyText(in.Body, "originalName"))
}

func takenTLSOption(env *EditEnv, in TLSOptionInput) (res *EditResult) {
	err := error(nil)
	defer guard(&err, nil)
	name, original := bodyText(in.Body, "name"), bodyText(in.Body, "originalName")
	if _, sent := in.Body.Get("originalName"); !sent || original == name {
		return nil
	}
	return newEditRun(env).refusedBeforeV1(in.Agent, bodyText(in.Body, "configFile"), entryNames{names: []string{name}, path: []string{"tls", "options"},
		id: tlsTaken, taken: func(er *editRun, msg string) *EditResult { return er.refused(409, msg) }})
}

func bodyText(m yamlrt.Map, key string) string {
	v, _ := m.Get(key)
	if !settings.Truthy(v) {
		return ""
	}
	return settings.PyStrip(settings.PyStr(v))
}

func (er *editRun) tlsOptionSave(in TLSOptionInput) *EditResult {
	name, original, chosen := bodyText(in.Body, "name"), bodyText(in.Body, "originalName"), bodyText(in.Body, "configFile")
	if name == "" {
		return er.refused(400, er.msg("Profile name is required"))
	}
	keys := map[string]string{}
	for _, f := range tlsnames.FieldNames {
		keys[f] = f
	}
	checked, bad := tlsnames.Parse(in.Body.Get, keys)
	if bad != nil {
		return er.tlsRefused(bad)
	}
	if kind := bodyText(in.Body, "clientAuthType"); kind != "" && !slices.Contains(clientAuthTypes, kind) {
		return er.refused(400, er.msg("Unknown client auth type: %(value)s", p("value", truncRunes(kind, 80))))
	}
	if in.UnknownAgent {
		return er.refused(404, er.msg(agentGone))
	}
	place, usable := er.placed(chosen, in.Agent != nil)
	if !usable {
		return er.refused(400, er.msg(fileNoUse, p("file", chosen)))
	}
	s := er.entityFiles(in.Agent)
	if in.Agent != nil && chosen == "" && len(s.agent.names) > 0 {
		place = s.agent.names[0]
	}
	path := []string{"tls", "options"}
	if _, sent := in.Body.Get("originalName"); !sent && len(s.holding(name, path...)) > 0 {
		original = name
	}
	var old []*rawFile
	if original != "" {
		old = s.holding(original, path...)
	}
	if original != name && len(s.holding(name, path...)) > 0 {
		return er.refused(409, er.msg(tlsTaken, p("name", name)))
	}
	target, home, msg := s.homeOf(place, chosen, original, old)
	if msg != "" {
		return er.refused(409, msg)
	}
	if msg := s.unreadable(target, true); msg != "" {
		res := er.refused(409, msg)
		res.Body["error"] = msg
		if s.agent == nil {
			res.backups = []string{target.path}
		}
		return res
	}
	renamed, moved := original != "" && original != name, home != nil && home != target
	if renamed || moved {
		if msg := s.anyUnreadable(); msg != "" {
			return er.refused(409, msg)
		}
	}
	if renamed && home != nil {
		if points := s.profilePoints(original); original != defaultProfile && len(points) > 0 {
			return er.profileAtEntry(original, points)
		}
		if force, _ := in.Body.Get("force"); original == defaultProfile && !truthy(force) {
			if res := s.losesDefaultProfile(sectionOf(home.data, path...).M[original]); res != nil {
				return res
			}
		}
	}
	s.changed(target)
	before := NewDict()
	if home != nil {
		s.tree(home)
		before, _ = sectionOf(home.data, path...).M[original].(*Dict)
		if before == nil {
			before = NewDict()
		}
		if moved {
			before = detached(before, home, s.agent == nil)
		}
	}
	profile, bad := editedProfile(before, in.Body, checked)
	if bad != nil {
		return er.tlsRefused(bad)
	}
	if renamed && home == target {
		del(sectionOf(target.data, path...), original)
	}
	var disabled yamlrt.Map
	if renamed {
		disabled = s.repointTLSOption(target, original, name)
	}
	put(treeSection(treeSection(target.data, "tls"), "options"), name, profile)
	if moved {
		er.carry(home, append(slices.Clone(path), original), target, append(slices.Clone(path), name))
		s.changed(home)
		del(sectionOf(home.data, path...), original)
	}
	res := s.finish()
	res.DisabledAfter, res.SaveDisabled = disabled, disabled != nil
	res.Saved = name
	return res
}

func (er *editRun) tlsRefused(bad *tlsnames.Invalid) *EditResult {
	return er.refused(400, er.shown(bad.Message()))
}

func detached(d *Dict, f *rawFile, host bool) *Dict {
	out := NewDict()
	out.src = map[string]*yaml.Node{}
	for _, k := range d.Keys {
		v, n := detachedValue(d.M[k], d.srcOf(k), f, host)
		out.Set(k, v)
		if n != nil {
			out.src[k] = n
		}
	}
	return out
}

func detachedValue(v any, src *yaml.Node, f *rawFile, host bool) (any, *yaml.Node) {
	switch x := v.(type) {
	case *Dict:
		return detached(x, f, host), nil
	case []any:
		out := make([]any, len(x))
		n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for i, e := range x {
			var es *yaml.Node
			if src != nil && i < len(src.Content) {
				es = src.Content[i]
			}
			item, node := detachedValue(e, es, f, host)
			if node == nil {
				if _, isMap := item.(*Dict); isMap {
					stop("maps inside a list of a moved profile")
				}
				node = scalarNode(item)
			}
			out[i] = item
			n.Content = append(n.Content, node)
		}
		return out, n
	case string:
		if host && strings.Contains(x, markerText) {
			return fileRestorer(f.tmpl)(x), nil
		}
	}
	return v, src
}

func (s *entityFiles) repointTLSOption(target *rawFile, old, next string) yamlrt.Map {
	files := append([]*rawFile{target}, s.list...)
	for i, f := range files {
		if i > 0 && f == target {
			continue
		}
		for _, ref := range tlsRefs(f.data) {
			if ref.names(old) {
				s.changed(f)
				put(ref.in, ref.key, next)
			}
		}
	}
	var after yamlrt.Map
	for _, ref := range s.disabledTLSRefs() {
		if !ref.names(old) {
			continue
		}
		if after == nil {
			after = copyMap(s.er.env.Disabled)
		}
		ref.in.Set(ref.key, next)
		after = setItem(after, ref.owner, toYAMLValue(s.er.disabled.M[ref.owner]))
	}
	return after
}

func tlsRefs(cfg *Dict) []svcRef {
	var out []svcRef
	for _, proto := range []string{"http", "tcp"} {
		routers := sectionOf(cfg, proto, "routers")
		for _, name := range routers.keys() {
			if tls := asDict(asDict(routers.M[name]).GetOr("tls", nil)); truthy(tls.GetOr("options", nil)) {
				out = append(out, svcRef{"route", name, tls, "options"})
			}
		}
	}
	return out
}

func (s *entityFiles) disabledTLSRefs() []svcRef {
	var out []svcRef
	for _, key := range s.er.disabled.keys() {
		if agent, _ := snapshotScope(key); agent != s.agentID {
			continue
		}
		router := asDict(asDict(s.er.disabled.M[key]).GetOr("router", nil))
		if tls := asDict(router.GetOr("tls", nil)); truthy(tls.GetOr("options", nil)) {
			out = append(out, svcRef{"route", key, tls, "options"})
		}
	}
	return out
}

func TLSOptionDelete(env *EditEnv, in TLSOptionInput) (*EditResult, error) {
	return env.attempt(func(er *editRun) *EditResult { return er.tlsOptionDelete(in) }, in.Name)
}

func (er *editRun) tlsOptionDelete(in TLSOptionInput) *EditResult {
	if in.UnknownAgent {
		return er.refused(404, er.msg(agentGone))
	}
	place, usable := er.placed(in.ConfigFile, in.Agent != nil)
	if !usable {
		return er.refused(400, er.msg(fileNoUse, p("file", in.ConfigFile)))
	}
	s := er.entityFiles(in.Agent)
	if in.Agent != nil && in.ConfigFile == "" && len(s.agent.names) > 0 {
		place = s.agent.names[0]
	}
	target := s.at(place)
	if msg := s.unreadable(target, false); msg != "" {
		return er.refused(409, msg)
	}
	if !sectionOf(target.data, "tls", "options").Has(in.Name) {
		return er.refused(404, er.msg("Profile not found"))
	}
	if msg := s.anyUnreadable(); msg != "" {
		return er.refused(409, msg)
	}
	if in.Name == defaultProfile {
		if !in.Force {
			if res := s.losesDefaultProfile(sectionOf(target.data, "tls", "options").M[in.Name]); res != nil {
				return res
			}
		}
		return s.dropProfile(target, in.Name)
	}
	if points := s.profilePoints(in.Name); len(points) > 0 {
		return er.profileAtEntry(in.Name, points)
	}
	var users []string
	for _, f := range s.list {
		for _, ref := range tlsRefs(f.data) {
			if ref.names(in.Name) {
				users = append(users, s.label(f, ref.owner))
			}
		}
	}
	for _, ref := range s.disabledTLSRefs() {
		if ref.names(in.Name) {
			_, id := snapshotScope(ref.owner)
			users = append(users, disabledRouterName(id))
		}
	}
	if users = sortedSet(users); len(users) > 0 {
		res := er.refused(409, er.msg(mwInUse, p("child", in.Name), p("users", nameList(users))))
		res.Body["inUseBy"] = anyList(users)
		return res
	}
	return s.dropProfile(target, in.Name)
}

func (s *entityFiles) dropProfile(target *rawFile, name string) *EditResult {
	s.drop(target, name, "tls", "options")
	res := s.finish()
	res.Deleted = name
	return res
}

func (er *editRun) profileAtEntry(name string, points []string) *EditResult {
	msg := er.msg(mwInUse, p("child", name), p("users", nameList(points))) + ". " + er.msg(mwAtEntry, p("points", nameList(points)))
	res := er.refused(409, msg)
	res.Body["inUseBy"], res.Body["entryPoints"] = anyList(points), anyList(points)
	return res
}
