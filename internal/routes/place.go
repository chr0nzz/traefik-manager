package routes

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/settings"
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
			panic(severalFiles(name, r.labels(all), "route_id"))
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

func (er *editRun) offAlready(agentID, key, name string) *EditResult {
	kept := er.savedType(key)
	owner, _ := snapshotScope(key)
	if t := er.r.env.Protocol; owner == agentID && kept != "" && (t == "" || t == kept) {
		return er.result()
	}
	return er.noRoute(name)
}

func (er *editRun) storedKey(agentID, routeID string, there func(file, name string) *EditResult) (string, *EditResult) {
	in := DeleteInput{AgentID: agentID, RouterID: routeID, Protocol: er.r.env.Protocol}
	key := in.prefix() + routeID
	file, name := splitID(routeID)
	if in.foreign() != "" {
		return key, er.noRoute(name)
	}
	if _, ok := er.env.Disabled.Get(key); ok {
		return key, nil
	}
	if file != "" {
		return key, there(file, name)
	}
	rows, _ := in.stored(in.named(er.env.Disabled), func(string) bool { return true })
	if len(rows) < 2 {
		if len(rows) == 1 {
			key = rows[0].Key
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
	return key, er.turnedDown(severalFiles(name, files, "route_id"))
}

func (s *saveRun) bareOrigin(name, file, proto string) (string, *EditResult) {
	er := s.er
	in := DeleteInput{AgentID: s.agentID, RouterID: name, ConfigFile: file, Protocol: RouteType(s.f.get("originalProtocol", ""))}
	var live func(types []string) []string
	var here func(string) bool
	var place func(string) string
	if s.agentID != "" {
		all := s.agentAll()
		s.read = all
		names := all.names
		if file != "" {
			names, _ = all.filesNamed(all.realName(file))
		}
		live = func(types []string) []string { return all.holding(names, name, types) }
		place = func(f string) string { return all.onlyName(orText(f, defaultAgentFile)) }
		here = func(f string) bool { return file == "" || slices.Contains(names, place(f)) }
	} else {
		paths := er.r.env.Paths
		if file != "" {
			er.quietly(func() { paths = er.r.filesNamed(file) })
		}
		live = func(types []string) []string { return er.r.labels(er.holding(paths, name, types)) }
		here = er.deletesFrom(file, paths)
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
		default:
			return name, nil
		}
	}
	files := live([]string{in.Protocol})
	if res := er.deleteInSeveral(in, files, name, here, place); res != nil {
		return "", res
	}
	if len(files) == 0 {
		if rows, _ = in.stored(in.named(er.env.Disabled), here); len(rows) > 0 {
			_, id := snapshotScope(rows[0].Key)
			return id, nil
		}
	}
	return name, nil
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
