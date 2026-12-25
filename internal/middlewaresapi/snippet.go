package middlewaresapi

import (
	"errors"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const StaticSyntax = "Invalid static config YAML: %(error)s"

var (
	errTwice    = errors.New("a key is used twice")
	errNoMap    = errors.New("it is not a map")
	errNotClean = errors.New("it is not one complete YAML document")

	openMarks  = []string{"{{", "TM_TEMPLATE_", "TM_USER_", "__TM_"}
	closeMarks = []string{"}}"}
)

type PluginEntry struct {
	Name string
	Data yamlrt.Map
}

type PluginInstall struct {
	Plugins     []PluginEntry
	Middlewares yamlrt.Map
}

func spec(id string, params ...i18n.Param) *i18n.Spec { return &i18n.Spec{ID: id, Params: params} }

func readSnippet(text string) (yamlrt.Map, error) {
	doc, err := ownfile.Parse([]byte(text))
	switch {
	case err != nil:
		return nil, err
	case doc.Duplicates:
		return nil, errTwice
	case doc.Form == ownfile.Edited:
		return nil, errNotClean
	case !settings.Truthy(doc.Value):
		return nil, nil
	}
	m, ok := doc.Value.(yamlrt.Map)
	if !ok {
		return nil, errNoMap
	}
	return m, nil
}

func holdsAny(text string, marks []string) bool {
	return slices.ContainsFunc(marks, func(m string) bool { return strings.Contains(text, m) })
}

func holdsTemplate(v any) bool {
	switch x := v.(type) {
	case string:
		return holdsAny(x, openMarks) || holdsAny(x, closeMarks)
	case []any:
		for _, e := range x {
			if holdsTemplate(e) {
				return true
			}
		}
	case yamlrt.Map:
		for _, it := range x {
			if holdsTemplate(it.Key) || holdsTemplate(it.Value) {
				return true
			}
		}
	}
	return false
}

func inner(m yamlrt.Map, key string) yamlrt.Map {
	v, _ := m.Get(key)
	out, _ := v.(yamlrt.Map)
	return out
}

func ReadInstall(static, middleware string) (*PluginInstall, *i18n.Spec) {
	if settings.PyStrip(static) == "" {
		return nil, spec("Paste the static config snippet")
	}
	top, err := readSnippet(settings.PyStrip(static))
	if err != nil && err != errNoMap {
		return nil, spec(StaticSyntax, i18n.Param{Key: "error", Value: err.Error()})
	}
	block := inner(inner(top, "experimental"), "plugins")
	if len(block) == 0 {
		block = inner(top, "plugins")
	}
	noBlock := spec("Could not find plugins block - paste the experimental.plugins YAML from the Traefik plugin page")
	if len(block) == 0 {
		return nil, noBlock
	}
	out := &PluginInstall{}
	for _, it := range block {
		if problem := routes.NameProblem(it.Key); problem != nil {
			return nil, problem
		}
		data, ok := it.Value.(yamlrt.Map)
		if !ok {
			return nil, noBlock
		}
		out.Plugins = append(out.Plugins, PluginEntry{Name: it.Key, Data: data})
	}
	var problem *i18n.Spec
	out.Middlewares, problem = ReadMiddlewares(middleware)
	if problem != nil {
		return nil, problem
	}
	return out, nil
}

func ReadMiddlewares(text string) (yamlrt.Map, *i18n.Spec) {
	text = settings.PyStrip(text)
	if text == "" {
		return nil, nil
	}
	template := spec("The middleware snippet contains template placeholders (%(example)s) that must be replaced with real values before saving. Edit the middleware in the editor and replace all %(marker)s placeholders.",
		i18n.Param{Key: "example", Value: "{{ ... }}"}, i18n.Param{Key: "marker", Value: "{{ }}"})
	if holdsAny(text, openMarks) {
		return nil, template
	}
	top, err := readSnippet(text)
	if err != nil {
		return nil, spec("Invalid YAML: %(error)s", i18n.Param{Key: "error", Value: err.Error()})
	}
	if holdsTemplate(top) {
		return nil, template
	}
	defs := inner(top, "middlewares")
	if _, wrapped := top.Get("http"); wrapped {
		defs = inner(inner(top, "http"), "middlewares")
	}
	if _, tcp := top.Get("tcp"); tcp || len(defs) == 0 {
		return nil, spec("The middleware snippet must hold http middlewares, so nothing was saved")
	}
	for _, it := range defs {
		if problem := routes.NameProblem(it.Key); problem != nil {
			return nil, problem
		}
		if body, ok := it.Value.(yamlrt.Map); !ok || len(body) == 0 {
			return nil, spec("The middleware in that block has no configuration")
		}
	}
	return defs, nil
}
