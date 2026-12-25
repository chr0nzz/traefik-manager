package routes

import (
	"sort"

	"go.yaml.in/yaml/v3"
)

type PluginRename struct{ From, To string }

func pluginBlocks(cfg *Dict, visit func(section, middleware string, block *Dict)) {
	for _, section := range []string{"http", "tcp"} {
		mws := orDictGet(orDictGet(cfg, section), "middlewares")
		for _, name := range mws.keys() {
			data, ok := mws.M[name].(*Dict)
			if !ok {
				continue
			}
			if block, ok := data.GetOr("plugin", nil).(*Dict); ok {
				visit(section, name, block)
			}
		}
	}
}

type PluginUse struct {
	Plugin string
	Users  []string
	No     *EditResult
}

func PluginUsers(env *EditEnv, plugins []string) (use PluginUse, err error) {
	res, err := env.attempt(func(er *editRun) *EditResult {
		use.Plugin, use.Users = er.pluginUsers(plugins)
		return er.result()
	})
	if err == nil && res.Status != 200 {
		use = PluginUse{No: res}
	}
	return use, err
}

func (er *editRun) pluginUsers(plugins []string) (plugin string, users []string) {
	env := er.env
	wanted := map[string]map[string]bool{}
	for _, name := range plugins {
		wanted[name] = map[string]bool{}
	}
	for _, path := range env.Raw.Paths {
		pluginBlocks(er.file(path).data, func(_, middleware string, block *Dict) {
			for _, name := range block.Keys {
				if seen, ok := wanted[name]; ok {
					seen[middleware] = true
				}
			}
		})
	}
	for _, name := range plugins {
		if len(wanted[name]) == 0 {
			continue
		}
		for middleware := range wanted[name] {
			er.plainName(middleware)
			users = append(users, middleware)
		}
		sort.Strings(users)
		return name, users
	}
	return "", nil
}

func RenamePlugins(env *EditEnv, renames []PluginRename) (*EditResult, error) {
	return env.attempt(func(er *editRun) *EditResult { return er.renamePlugins(renames) })
}

func (er *editRun) renamePlugins(renames []PluginRename) *EditResult {
	env := er.env
	used := map[string]map[string]bool{}
	for _, path := range env.Raw.Paths {
		names := map[string]bool{}
		pluginBlocks(er.file(path).data, func(_, _ string, block *Dict) {
			for _, name := range block.Keys {
				names[name] = true
			}
		})
		used[path] = names
	}
	for _, rename := range renames {
		for _, path := range env.Raw.Paths {
			f := er.file(path)
			if !used[path][rename.From] {
				continue
			}
			e := er.editor(f)
			pluginBlocks(f.data, func(section, middleware string, block *Dict) {
				if !block.Has(rename.From) {
					return
				}
				if block.Has(rename.To) {
					line := 1
					if f.src != nil {
						line = f.src.PathLine(section, "middlewares", middleware)
					}
					if er.text {
						refuse("raw_unsafe", named(middleware, pyBasename(f.path), line))
					}
				}
				n := nodeOf(f, section, "middlewares", middleware, "plugin")
				if n.Kind != yaml.MappingNode || n.Anchor != "" || block.Has(rename.To) || !e.doc.MoveEntry(n, rename.From, n, rename.To) {
					stop("plugin block of a middleware")
				}
				v := block.M[rename.From]
				block.Delete(rename.From)
				block.Set(rename.To, v)
			})
			er.save(f)
		}
	}
	return er.result()
}
