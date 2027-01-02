package routes

import (
	"slices"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type MiddlewareDeleteInput struct {
	Name, ConfigFile, Proto string
	Force                   bool
	Agent                   *SaveAgent
	UnknownAgent            bool
	Live                    func(proto string) []string
}

func MiddlewareDelete(env *EditEnv, in MiddlewareDeleteInput) (*EditResult, error) {
	if live := in.Live; live != nil {
		asked := map[string][]string{}
		in.Live = func(proto string) []string {
			got, done := asked[proto]
			if !done {
				got = live(proto)
				asked[proto] = got
			}
			return got
		}
	}
	return env.attempt(func(er *editRun) *EditResult { return er.middlewareDelete(in) }, in.Name)
}

func (er *editRun) middlewareDelete(in MiddlewareDeleteInput) *EditResult {
	if in.UnknownAgent {
		return er.refused(404, er.msg(agentGone))
	}
	place, usable := er.placed(in.ConfigFile, in.Agent != nil)
	if !usable {
		return er.refused(400, er.msg(fileNoUse, p("file", in.ConfigFile)))
	}
	s := er.entityFiles(in.Agent)
	if msg := s.anyUnreadable(); msg != "" {
		return er.refused(409, msg)
	}
	search := s.list
	if in.ConfigFile != "" {
		search = []*rawFile{s.at(place)}
	}
	var found []string
	for _, proto := range []string{"http", "tcp"} {
		if slices.ContainsFunc(search, func(f *rawFile) bool { return middlewareDefs(f.data, proto).Has(in.Name) }) {
			found = append(found, proto)
		}
	}
	proto := middlewareProto(in.Proto)
	switch {
	case len(found) == 0 || proto != "" && !slices.Contains(found, proto):
		return er.refused(404, er.msg(mwGone, p("name", in.Name)))
	case proto == "" && len(found) == 2:
		return er.refused(409, er.msg(mwBoth, p("name", in.Name)))
	case proto == "":
		proto = found[0]
	}
	users := s.middlewareUsers(proto, in.Name)
	kept := slices.DeleteFunc(s.holding(in.Name, proto, mwSection), func(f *rawFile) bool { return slices.Contains(search, f) })
	if !in.Force {
		external := in.Live(proto)
		if len(kept) > 0 && (users.Any() || len(external) > 0) {
			return er.definedTwice(in.Name, fileNames(kept), users, external)
		}
		if users.Any() || len(external) > 0 {
			return er.inUse(in.Name, users, external)
		}
		if proto == "http" && s.pointsHidden {
			res := er.refused(409, er.msg(mwHidden, p("name", in.Name)))
			res.Body["needsConfirm"] = true
			return res
		}
	}
	last := len(kept) == 0
	var disabled yamlrt.Map
	for _, f := range s.list {
		if slices.Contains(search, f) && middlewareDefs(f.data, proto).Has(in.Name) {
			s.drop(f, in.Name, proto, mwSection)
		}
		if last {
			s.repoint(f, proto, in.Name, "")
		}
	}
	if last {
		disabled = s.repointDisabled(proto, in.Name, "")
	}
	res := s.finish()
	res.DisabledAfter, res.SaveDisabled = disabled, disabled != nil
	res.Deleted = in.Name
	res.Body = map[string]any{"ok": true, "message": er.msg("Middleware %(name)s deleted", p("name", in.Name))}
	return res
}
