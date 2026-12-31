package routes

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const FileNeeded = "route_file_needed"

func SeveralFiles(name string, files []string, field string) (code string, params map[string]any) {
	return FileNeeded, map[string]any{"name": name, "files": strings.Join(files, ", "), "field": field}
}

func severalFiles(name string, files []string, field string) refusal {
	return refusedWith(SeveralFiles(name, files, field))
}

func (r *rawRun) single() bool {
	return r.env.ActiveDir == "" && len(r.env.Paths)+len(r.env.refusals) == 1
}

func (r *rawRun) filesNamed(name string) []string {
	path, sent := r.resolve(name), settings.PyStrip(name)
	if path == "" {
		if owner, _ := snapshotScope(sent + "::"); r.single() && owner == "" {
			return r.env.Paths
		}
		return nil
	}
	if _, refused := r.env.refusals[path]; refused {
		return []string{path}
	}
	var out []string
	for _, p := range r.env.Paths {
		if p == path || sent != path && pyBasename(p) == sent {
			out = append(out, p)
		}
	}
	return r.distinct(out)
}

func (r *rawRun) askedFile(own string) (file string, clash bool) {
	sent := r.env.File
	if sent == "" || own == "" {
		return orText(sent, own), false
	}
	warn := r.env.Warn
	r.env.Warn = nil
	defer func() { r.env.Warn = warn }()
	mine := r.filesNamed(own)
	return sent, !slices.ContainsFunc(r.filesNamed(sent), func(a string) bool {
		return slices.ContainsFunc(mine, func(b string) bool { return r.realpath(a) == r.realpath(b) })
	})
}

func (r *rawRun) filesThere(name string) []string {
	return slices.DeleteFunc(slices.Clone(r.filesNamed(name)), func(path string) bool {
		_, err := os.Lstat(path)
		return errors.Is(err, fs.ErrNotExist)
	})
}

func (r *rawRun) distinct(paths []string) []string {
	var out, seen []string
	for _, p := range paths {
		if real := r.realpath(p); !slices.Contains(seen, real) {
			out, seen = append(out, p), append(seen, real)
		}
	}
	return out
}

func (r *rawRun) label(path string) string {
	name, n := pyBasename(path), 0
	for _, p := range r.distinct(r.env.Paths) {
		if pyBasename(p) == name {
			n++
		}
	}
	if n > 1 {
		return path
	}
	return name
}

func (r *rawRun) labels(paths []string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = r.label(p)
	}
	return out
}

func (r *rawRun) holding(paths []string, name string, types []string) []string {
	var out []string
	for _, path := range r.distinct(paths) {
		r.tried(func() {
			if f := r.load(path); !f.raises && f.refused == nil && slices.ContainsFunc(typesOf(name, f.data), func(t string) bool { return slices.Contains(types, t) }) {
				out = append(out, path)
			}
		})
	}
	return out
}

func (r *rawRun) oneFile(cf, name string) []string {
	files := r.listed(cf)
	for _, path := range files {
		var types []string
		r.tried(func() {
			if f := r.load(path); !f.raises && f.refused == nil {
				types = typesOf(name, f.data)
			}
		})
		shown := slices.DeleteFunc(slices.Clone(r.typesHere()), func(t string) bool { return !slices.Contains(types, t) })
		if len(shown) == 0 {
			continue
		}
		if all := r.holding(files, name, shown[:1]); len(all) > 1 {
			panic(severalFiles(name, r.labels(all), "configFile"))
		}
		break
	}
	return files
}

func (er *editRun) holding(paths []string, name string, types []string) []string {
	var out []string
	for _, path := range er.r.distinct(paths) {
		for _, cfg := range er.readable([]string{path}) {
			if slices.ContainsFunc(typesOf(name, cfg), func(t string) bool { return slices.Contains(types, t) }) {
				out = append(out, path)
			}
		}
	}
	return out
}

func (er *editRun) shownAs(chosen string) func(file string) bool {
	return func(file string) bool {
		there := true
		er.quietly(func() {
			only := er.r.env.Paths
			there = chosen == "" || len(only) != 1 || !slices.Contains(er.r.filesNamed(chosen), only[0]) || len(er.r.filesThere(file)) > 0
		})
		return !there
	}
}

func (er *editRun) keptIn(sent string) func(file string) bool {
	var here func(file string) bool
	er.quietly(func() { here = er.deletesFrom(sent, er.r.filesNamed(sent)) })
	shown := er.shownAs(sent)
	return func(file string) bool { return here(file) || shown(file) }
}

func (er *editRun) offAlready(agentID, key, name string, here func(file string) bool) *EditResult {
	kept := er.savedType(key)
	if row, ok := er.env.Disabled.Get(key); ok && er.r.env.File != "" && !slices.ContainsFunc(storedFiles(key, row), here) {
		return er.noRoute(name)
	}
	owner, _ := snapshotScope(key)
	if t := er.r.env.Protocol; owner == agentID && kept != "" && (t == "" || t == kept) {
		return er.result()
	}
	return er.noRoute(name)
}

type storedPlace struct {
	shown func(file string) bool
	clash func(own string) bool
	there func(file, name string) ([]*Dict, *EditResult)
}

func (er *editRun) onInFile(name, own string, at storedPlace) *EditResult {
	if own != "" && at.clash(own) {
		return er.noRoute(name)
	}
	configs, told := at.there(er.r.env.File, name)
	if told != nil {
		return told
	}
	types, t := typesOf(name, configs...), er.r.env.Protocol
	if len(types) == 0 || t != "" && !slices.Contains(types, t) {
		return er.noRoute(name)
	}
	return er.result()
}

func (er *editRun) storedKey(agentID, routeID string, at storedPlace) (string, *EditResult) {
	in := DeleteInput{AgentID: agentID, RouterID: routeID, Protocol: er.r.env.Protocol}
	key := in.prefix() + routeID
	file, name := splitID(routeID)
	if in.foreign() != "" {
		return key, er.noRoute(name)
	}
	sent := er.r.env.File
	here := func(file string) bool { return true }
	switch {
	case sent == "":
	case agentID == "":
		er.quietly(func() { here = er.deletesFrom(sent, er.r.filesNamed(sent)) })
	default:
		here = func(file string) bool { return file == sent }
	}
	if row, ok := er.env.Disabled.Get(key); ok {
		if files := storedFiles(key, row); slices.ContainsFunc(files, here) || sent != "" && slices.ContainsFunc(files, at.shown) {
			return key, nil
		}
		if file != "" {
			return key, er.noRoute(name)
		}
	} else if file != "" {
		if sent != "" {
			return key, er.onInFile(name, file, at)
		}
		_, told := at.there(file, name)
		return key, told
	}
	rows, _ := in.stored(in.named(slices.DeleteFunc(copyMap(er.env.Disabled), func(it yamlrt.Item) bool { return it.Key == key })), here)
	if len(rows) < 2 {
		if len(rows) == 1 {
			return rows[0].Key, nil
		}
		if sent != "" {
			return key, er.onInFile(name, "", at)
		}
		return key, nil
	}
	types, files := []string{}, []string{}
	for i, t := range savedTypes(rows) {
		if !slices.Contains(types, t) {
			types = append(types, t)
		}
		files = append(files, storedFiles(rows[i].Key, rows[i].Value)[0])
	}
	if len(types) > 1 {
		return key, er.turnedDown(severalTypes(name, types, "protocol"))
	}
	return key, er.turnedDown(severalFiles(name, files, "configFile"))
}

func (s *saveRun) bareOrigin(name, file, proto string) (string, *EditResult) {
	er := s.er
	in := DeleteInput{AgentID: s.agentID, RouterID: name, ConfigFile: file, Protocol: RouteType(s.f.get("originalProtocol", ""))}
	var live func(types []string) []string
	var here func(string) bool
	var place func(string) string
	var search []string
	if s.agentID != "" {
		all := s.agentAll()
		s.read = all
		names, unread := all.filesNamed(file)
		if unread {
			return "", er.nameUnchecked(file, name)
		}
		live = func(types []string) []string { return all.holding(names, name, types) }
		place, in.shown = all.place, all.shownAs(file)
		here = func(f string) bool { return file == "" || f == file || place(f) == all.onlyName(file) }
	} else {
		paths := er.r.env.Paths
		if file != "" {
			er.quietly(func() { paths = er.r.filesThere(file) })
		}
		search = paths
		live = func(types []string) []string { return er.holding(paths, name, types) }
		here, in.shown = er.deletesFrom(file, paths), er.shownAs(file)
		place = func(f string) string {
			if at := er.storedIn(f); len(at) > 0 {
				return er.r.realpath(at[0])
			}
			return f
		}
	}
	rows, _ := in.stored(er.env.Disabled, here)
	saved := savedTypes(rows)
	if in.Protocol == "" {
		types := slices.DeleteFunc(slices.Clone(protos), func(t string) bool { return !slices.Contains(saved, t) && len(live([]string{t})) == 0 })
		switch {
		case slices.Contains(types, proto):
			in.Protocol = proto
		case len(types) == 1:
			in.Protocol = types[0]
		case len(types) > 1:
			return "", er.turnedDown(severalTypes(name, types, "originalProtocol"))
		case len(rows) > 0:
			_, id := snapshotScope(rows[0].Key)
			return id, nil
		default:
			return "", s.notThere(name, search)
		}
	}
	files := live([]string{in.Protocol})
	shown := files
	if s.agentID == "" {
		shown = er.r.labels(files)
	}
	if len(files) > 1 {
		return "", er.turnedDown(severalFiles(name, shown, "originalConfigFile"))
	}
	if res := er.deleteInSeveral(in, shown, name, here, place, "originalConfigFile"); res != nil {
		return "", res
	}
	if len(files) == 1 {
		s.from = files[0]
		if row, ok := er.env.Disabled.Get(in.prefix() + name); ok && !slices.ContainsFunc(storedFiles(in.prefix()+name, row), here) {
			s.notMine = true
		}
		return name, nil
	}
	if rows, _ = in.stored(in.named(er.env.Disabled), here); len(rows) > 0 {
		_, id := snapshotScope(rows[0].Key)
		return id, nil
	}
	return "", s.notThere(name, search)
}

func (s *saveRun) notThere(name string, paths []string) *EditResult {
	for _, path := range paths {
		s.er.file(path)
	}
	if s.agentID != "" && len(s.last.unseen) > 0 {
		return s.er.nameUnchecked(s.last.unseen[0], name)
	}
	if s.agentID == "" {
		s.er.hiddenIn()
		for _, path := range s.er.r.env.Paths {
			s.er.file(path)
		}
	}
	return s.er.noRoute(name)
}

func (as *agentSet) filesNamed(name string) (files []string, unread bool) {
	switch {
	case name == "":
		return as.names, false
	case as.files[name] != nil:
		return []string{name}, false
	case slices.Contains(as.unseen, name):
		return nil, true
	}
	if one := as.onlyName(name); one != name {
		return []string{one}, false
	}
	return nil, false
}

func (as *agentSet) holding(names []string, name string, types []string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(file string) bool {
		return !slices.ContainsFunc(typesOf(name, as.data(file)), func(t string) bool { return slices.Contains(types, t) })
	})
}
