package routes

import (
	"reflect"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const pluginFile = "plugin-middlewares.yml"

type PluginMiddlewares struct {
	Defs  yamlrt.Map
	File  string
	Agent *SaveAgent
}

func InstallMiddlewares(env *EditEnv, in PluginMiddlewares) (*EditResult, error) {
	res, err := planInstallMiddlewares(env, in)
	if err == nil {
		return res, nil
	}
	if no := takenPluginMiddleware(env, in); no != nil {
		return no, nil
	}
	return nil, err
}

func takenPluginMiddleware(env *EditEnv, in PluginMiddlewares) (res *EditResult) {
	err := error(nil)
	defer guard(&err, nil)
	names := make([]string, len(in.Defs))
	for i, it := range in.Defs {
		names[i] = it.Key
	}
	return newEditRun(env).refusedBeforeV1(in.Agent, in.File, entryNames{names: names, path: []string{"http", mwSection}, id: mwTaken,
		taken: func(er *editRun, msg string) *EditResult { return er.refused(409, msg) }})
}

func planInstallMiddlewares(env *EditEnv, in PluginMiddlewares) (*EditResult, error) {
	return env.attempt(func(er *editRun) *EditResult {
		if !er.text {
			checkPlain(in.Defs)
		}
		return er.installMiddlewares(in)
	})
}

func (er *editRun) installMiddlewares(in PluginMiddlewares) *EditResult {
	if len(in.Defs) == 0 {
		return er.result()
	}
	place, usable := in.File, true
	switch {
	case in.Agent != nil:
		if place = pyBasename(in.File); place == "" {
			place = pluginFile
		}
		usable = !strings.Contains(place, "..")
		if !strings.HasSuffix(place, ".yml") && !strings.HasSuffix(place, ".yaml") {
			place += ".yml"
		}
	case er.r.env.ActiveDir == "":
		return er.refused(400, er.msg("No config directory is configured, so there is no file to write the middleware to. Nothing was saved. Leave the middleware out to install only the plugin"))
	case place == "":
		place = pyJoin(er.r.env.ActiveDir, pluginFile)
	default:
		place, usable = er.placed(in.File, false)
	}
	if !usable {
		return er.refused(400, er.msg(fileNoUse, p("file", in.File)))
	}
	s := er.entityFiles(in.Agent)
	target := s.at(place)
	label := target
	if msg := s.unreadable(target, true); msg != "" {
		return er.refused(409, msg)
	}
	var fresh yamlrt.Map
	for _, it := range in.Defs {
		held := s.holding(it.Key, "http", mwSection)
		if len(held) == 0 {
			fresh = append(fresh, it)
			continue
		}
		if len(held) > 1 || !reflect.DeepEqual(toYAMLValue(middlewareDefs(held[0].data, "http").M[it.Key]), it.Value) {
			return er.refused(409, er.msg(mwTaken, p("name", it.Key)))
		}
		label = held[0]
	}
	if len(fresh) > 0 {
		label = target
		e := s.touch(target)
		block, bn := e.setdefault(target.data, e.root(), "http", "http")
		defs, dn := e.setdefault(block, bn, mwSection, "http")
		for _, it := range fresh {
			er.setValue(e, defs, dn, it.Key, it.Value, "http")
		}
	}
	res := s.finishWith(false)
	res.Saved = pyBasename(label.path)
	res.Body = map[string]any{"ok": true}
	return res
}
