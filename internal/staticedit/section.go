package staticedit

import (
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

type Edit struct {
	Section string
	Action  string
	Name    string
	OldName string
	Data    yamlrt.Map
}

type Result struct {
	Raw    string
	Parsed any
}

const (
	actionSet    = "set"
	actionEdit   = "edit"
	actionRemove = "remove"
	actionAdd    = "add"
)

func (ed Edit) renames() bool { return ed.Action == actionEdit && ed.OldName != ed.Name }

func Apply(budget *routes.Budget, src string, ed Edit) (*Result, error) {
	return twice(budget, src, func(open func() *editor) *Result { return open().apply(ed) })
}

func (e *editor) apply(ed Edit) *Result {
	p := payload{ed.Data}
	switch {
	case ed.Section == "entrypoints":
		e.entryPoints(ed, p)
	case ed.Section == "resolvers":
		e.resolvers(ed, p)
	case ed.Section == "plugins":
		e.plugins(ed, p)
	case ed.Section == "api" && ed.Action == actionSet:
		e.api(p)
	case ed.Section == "log" && ed.Action == actionSet:
		e.logs(p)
	case ed.Section == "providers" && ed.Action == actionSet:
		e.providers(p)
	case ed.Section == "providers" && (ed.Action == actionAdd || ed.Action == actionEdit || ed.Action == actionRemove):
		e.provider(ed, p)
	case ed.Section == "observability" && ed.Action == actionSet:
		e.observability(p)
	case ed.Section == "system" && ed.Action == actionSet:
		e.system(p)
	default:
		refuse(400, "Unknown section: %(section)s", param("section", settings.PyRepr(ed.Section)))
	}
	raw, parsed := e.finish()
	return &Result{Raw: raw, Parsed: parsed}
}

func (e *editor) taken(ed Edit, id string, blocks ...*yaml.Node) {
	if !ed.renames() {
		return
	}
	for _, b := range blocks {
		if has(b, ed.Name) {
			refuse(409, id, i18n.Param{Key: "name", Value: ed.Name})
		}
	}
}
