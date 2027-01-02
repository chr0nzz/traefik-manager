package routes

import (
	"net/url"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

const (
	agentGone  = "Agent not found"
	fileNoUse  = "The file %(file)s cannot be used, so nothing was saved"
	mwTaken    = "A middleware named %(name)s already exists"
	mwBoth     = "%(name)s exists as an HTTP and as a TCP middleware. Send mwProtocol to pick one"
	mwSpread   = "%(name)s is defined in several files: %(files)s. Pick one of them"
	mwInUse    = "%(child)s is still used by %(users)s"
	mwGone     = "Middleware %(name)s not found"
	mwHidden   = "The static config cannot be read, so it is not known whether an entry point uses %(name)s. Routes of such an entry point stop working without it"
	mwOpens    = "Without it, these routes lose their sign-in or allow list: %(routes)s"
	mwUnsure   = "This is a plugin, or a chain that uses one. If that plugin does the sign-in, these routes lose it: %(routes)s"
	mwForeign  = "This chain uses a middleware that is not in the config files. If that one does the sign-in, these routes lose it: %(routes)s"
	mwTwin     = "%(name)s is also defined in %(files)s. These keep the name and then use the settings from there: %(users)s. If this one is a sign-in and the other is not, their routes are open to everyone"
	mwSection  = "middlewares"
	markerText = "__TM_"
)

type MiddlewareSaveInput struct {
	Form         url.Values
	Agent        *SaveAgent
	UnknownAgent bool
}

func middlewareProto(raw string) string {
	switch s := strings.ToLower(settings.PyStrip(raw)); s {
	case "http", "tcp":
		return s
	}
	return ""
}

func orText(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func holdsMarker(v any) bool {
	switch x := v.(type) {
	case string:
		return strings.Contains(x, markerText)
	case []any:
		return slices.ContainsFunc(x, holdsMarker)
	case yamlrt.Map:
		return slices.ContainsFunc(x, func(it yamlrt.Item) bool { return holdsMarker(it.Key) || holdsMarker(it.Value) })
	}
	return false
}

func onlyRefusals(res *EditResult, odd bool) *EditResult {
	if odd && res.Status == 200 {
		stop("values v1 reads or writes in its own way")
	}
	return res
}

func MiddlewareSave(env *EditEnv, in MiddlewareSaveInput) (*EditResult, error) {
	res, err := planMiddlewareSave(env, in)
	if err == nil {
		return res, nil
	}
	if no := takenMiddleware(env, in); no != nil {
		return no, nil
	}
	return nil, err
}

func planMiddlewareSave(env *EditEnv, in MiddlewareSaveInput) (*EditResult, error) {
	odd := false
	for k, vs := range in.Form {
		odd = odd || holdsMarker(k) || slices.ContainsFunc(vs, func(v string) bool { return holdsMarker(v) })
	}
	return env.attempt(func(er *editRun) *EditResult { return er.middlewareSave(in, odd && !er.text) }, form{in.Form}.get("originalMwId", ""))
}

func takenMiddleware(env *EditEnv, in MiddlewareSaveInput) (res *EditResult) {
	err := error(nil)
	defer guard(&err, nil)
	er, f := newEditRun(env), form{in.Form}
	name, original := settings.PyStrip(f.get("middlewareName", "")), f.get("originalMwId", "")
	sent, from := middlewareProto(f.get("mwProtocol", "")), middlewareProto(f.get("originalMwProtocol", ""))
	same := f.get("isMwEdit", "") == "true" && (original == "" || original == name)
	var checks []entryNames
	for _, proto := range looseProto(er, settings.PyStrip(f.get("middlewareContent", "")), sent) {
		if same && (from == "" || from == proto) {
			continue
		}
		checks = append(checks, entryNames{names: []string{name}, path: []string{proto, mwSection}, id: mwTaken,
			taken: func(er *editRun, msg string) *EditResult { return er.refused(409, msg) }})
	}
	return er.refusedBeforeV1(in.Agent, settings.PyStrip(f.get("configFile", "")), checks...)
}

func (er *editRun) middlewareSave(in MiddlewareSaveInput, odd bool) *EditResult {
	f := form{in.Form}
	name, content := settings.PyStrip(f.get("middlewareName", "")), settings.PyStrip(f.get("middlewareContent", ""))
	edit, original := f.get("isMwEdit", "") == "true", f.get("originalMwId", "")
	sent, from := middlewareProto(f.get("mwProtocol", "")), middlewareProto(f.get("originalMwProtocol", ""))
	chosen := settings.PyStrip(f.get("configFile", ""))
	if in.UnknownAgent {
		return er.refused(404, er.msg(agentGone))
	}
	place, usable := er.placed(chosen, in.Agent != nil)
	if name == "" {
		return er.refused(400, er.msg("Middleware name is required"))
	}
	if msg := er.nameError(name); msg != "" {
		return er.refused(400, msg)
	}
	if content == "" {
		return er.refused(400, er.msg("Middleware content cannot be empty"))
	}
	body, proto, problem, err := er.middlewareBody(content, orText(sent, "http"))
	if err != nil {
		protos := looseProto(er, content, sent)
		if len(protos) > 1 {
			stop("middleware body")
		}
		odd, proto, body = true, protos[0], NewDict()
		body.Set("unread", true)
	}
	if problem != nil {
		return er.refused(400, er.shown(problem))
	}
	if !usable {
		return er.refused(400, er.msg(fileNoUse, p("file", chosen)))
	}
	if edit && original == "" {
		original = name
	}
	s := er.entityFiles(in.Agent)
	if edit && from == "" {
		defined := definedIn(s.configs(), original)
		switch {
		case len(defined) == 1:
			from = defined[0]
		case len(defined) == 2 && sent == "":
			return er.refused(409, er.msg(mwBoth, p("name", original)))
		default:
			from = orText(sent, "http")
		}
	}
	same := edit && original == name && from == proto
	var old []*rawFile
	if edit {
		old = s.holding(original, from, mwSection)
	}
	if !same && len(s.holding(name, proto, mwSection)) > 0 {
		return er.refused(409, er.msg(mwTaken, p("name", name)))
	}
	target, home, msg := s.homeOf(place, chosen, original, old)
	if msg != "" {
		return er.refused(409, msg)
	}
	moved := home != nil && home != target
	if msg := s.unreadable(target, true); msg != "" {
		res := er.refused(409, msg)
		if s.agent == nil {
			res.backups = []string{target.path}
		}
		return res
	}
	if edit && (!same || moved) {
		if msg := s.anyUnreadable(); msg != "" {
			return er.refused(409, msg)
		}
	}
	if edit && !same {
		if points := s.middlewarePoints(from, original); len(points) > 0 {
			return er.inUse(original, &MiddlewareUsers{Points: points}, nil)
		}
	}
	if edit && from != proto {
		if u := s.middlewareUsers(from, original); u.Any() {
			return er.inUse(original, u, nil)
		}
	}
	e := s.touch(target)
	block, bn := e.setdefault(target.data, e.root(), proto, proto)
	defs, dn := e.setdefault(block, bn, mwSection, proto)
	if home != nil && !same && !moved {
		s.drop(home, original, from, mwSection)
	}
	var disabled yamlrt.Map
	if edit && original != name && from == proto {
		s.repoint(target, proto, original, name)
		for _, other := range s.list {
			if other != target {
				s.repoint(other, proto, original, name)
			}
		}
		disabled = s.repointDisabled(proto, original, name)
	}
	onlyRefusals(er.result(), odd)
	er.setValue(e, defs, dn, name, toYAMLValue(body), proto)
	if moved {
		er.carry(home, []string{from, mwSection, original}, target, []string{proto, mwSection, name})
		s.drop(home, original, from, mwSection)
	}
	res := s.finish()
	res.DisabledAfter, res.SaveDisabled = disabled, disabled != nil
	res.Saved, res.Edited = name, edit
	done := "Middleware %(name)s created"
	if edit {
		done = "Middleware %(name)s updated"
	}
	res.Body = map[string]any{"ok": true, "message": er.msg(done, p("name", name))}
	return res
}

func (s *entityFiles) homeOf(place, chosen, name string, old []*rawFile) (target, home *rawFile, msg string) {
	if chosen == "" && len(old) == 1 {
		return old[0], old[0], ""
	}
	target = s.at(place)
	switch {
	case slices.Contains(old, target):
		home = target
	case len(old) == 1:
		home = old[0]
	case len(old) > 1:
		return target, nil, s.er.msg(mwSpread, p("name", name), p("files", nameList(fileNames(old))))
	}
	return target, home, ""
}

func (er *editRun) inUse(name string, u *MiddlewareUsers, external []string) *EditResult {
	users := append(append(append(append([]string{}, u.Routes...), u.Chains...), u.Points...), external...)
	msg := er.msg(mwInUse, p("child", name), p("users", nameList(users)))
	body := map[string]any{"inUseBy": anyList(users), "externalUsers": anyList(external)}
	var warnings []string
	if len(u.Points) > 0 {
		warnings = append(warnings, er.msg(mwAtEntry, p("points", nameList(u.Points))))
		body["entryPoints"] = anyList(u.Points)
	}
	if len(u.Opens) > 0 {
		warnings = append(warnings, er.msg(mwOpens, p("routes", strings.Join(u.Opens, ", "))))
		body["opens"] = anyList(u.Opens)
	}
	if len(u.Unsure) > 0 {
		why := mwUnsure
		if u.Elsewhere {
			why = mwForeign
		}
		warnings = append(warnings, er.msg(why, p("routes", strings.Join(u.Unsure, ", "))))
		body["mayOpen"] = anyList(u.Unsure)
	}
	if len(warnings) > 0 {
		warning := strings.Join(warnings, ". ")
		body["warning"] = warning
		msg += ". " + warning
	}
	res := er.refused(409, msg)
	for k, v := range body {
		res.Body[k] = v
	}
	return res
}

func (er *editRun) definedTwice(name string, files []string, u *MiddlewareUsers, external []string) *EditResult {
	keeping := sortedSet(slices.Concat(u.Routes, u.Through, u.Chains, u.Points, external))
	res := er.refused(409, er.msg(mwTwin, p("name", name), p("files", nameList(files)), p("users", nameList(keeping))))
	res.Body["needsConfirm"], res.Body["definedIn"], res.Body["keptBy"] = true, anyList(files), anyList(keeping)
	res.Body["inUseBy"], res.Body["externalUsers"] = []any{}, []any{}
	return res
}

func scalarNode(v any) *yaml.Node {
	n, err := yamlrt.FromValue(v)
	if err != nil {
		stop("value node")
	}
	return n
}

func (s *entityFiles) repoint(f *rawFile, proto, name, next string) {
	for _, ref := range append(routerRefs(f.data, proto), chainRefs(f.data, proto)...) {
		list, hit := retarget(ref.list, name, next)
		if !hit {
			continue
		}
		e, d, n := s.touch(f), sectionOf(f.data, ref.path...), nodeOf(f, ref.path...)
		if len(list) == 0 && !ref.chain {
			e.remove(d, n, ref.key, proto)
			continue
		}
		was := yamlrt.Lookup(n, ref.key)
		if was == nil || was.Kind != yaml.SequenceNode || len(was.Content) != len(ref.list) {
			stop("list out of step")
		}
		seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for i, item := range ref.list {
			switch {
			case !refersTo(item, name):
				seq.Content = append(seq.Content, was.Content[i])
			case next != "":
				seq.Content = append(seq.Content, scalarNode(next))
			}
		}
		d.Set(ref.key, list)
		if !e.doc.Replace(n, ref.key, seq) {
			stop("node out of step")
		}
		e.dirty[proto] = true
	}
}

func (s *entityFiles) repointDisabled(proto, name, next string) yamlrt.Map {
	var after yamlrt.Map
	for _, ref := range disabledRefs(s.er.disabled, s.agentID, proto) {
		list, hit := retarget(ref.list, name, next)
		if !hit {
			continue
		}
		if after == nil {
			after = copyMap(s.er.env.Disabled)
		}
		after = s.er.withSnapshotRouter(after, ref.owner, func(router yamlrt.Map) yamlrt.Map {
			if len(list) == 0 {
				return delItem(router, ref.key)
			}
			return setItem(router, ref.key, toYAMLValue(list))
		})
	}
	return after
}

func (er *editRun) withSnapshotRouter(all yamlrt.Map, key string, change func(yamlrt.Map) yamlrt.Map) yamlrt.Map {
	snap, ok1 := mapGet(all, key, nil).(yamlrt.Map)
	router, ok2 := mapGet(snap, "router", nil).(yamlrt.Map)
	if !ok1 || !ok2 {
		stop("snapshot out of step")
	}
	return setItem(all, key, setItem(copyMap(snap), "router", change(copyMap(router))))
}
