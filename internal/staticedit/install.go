package staticedit

import (
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

type Plugin struct {
	Name string
	Data yamlrt.Map
}

func Install(budget *routes.Budget, src string, list []Plugin) (string, error) {
	return twice(budget, src, func(open func() *editor) string { return open().install(list) })
}

func (e *editor) install(list []Plugin) string {
	exp := e.block("experimental")
	plugins := get(exp, "plugins")
	switch {
	case plugins == nil || isNull(plugins):
		plugins = yamlrt.NewMapping()
		e.set(exp, "plugins", plugins)
	case plugins.Kind != yaml.MappingNode:
		e.odd("experimental", "plugins")
	}
	for _, it := range list {
		entry, p := dict(plugins, it.Name), payload{it.Data}
		if entry == nil {
			entry = yamlrt.NewMapping()
		}
		e.pluginEntry(entry, p, false)
		for _, key := range []string{"settings", "hash"} {
			if v := p.get(key, nil); settings.Truthy(v) {
				e.set(entry, key, v)
			}
		}
		e.set(plugins, it.Name, entry)
	}
	raw, _ := e.finish()
	return raw
}
