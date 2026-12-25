package staticedit

import (
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

type Checked struct {
	Renames  []routes.PluginRename
	Gone     []string
	Warnings []*i18n.Spec
}

type plugin struct{ name, module string }

func plugins(root *yaml.Node) []plugin {
	block := root
	for _, key := range []string{"experimental", "plugins"} {
		next := get(block, key)
		if next == nil || !Truthy(value(next)) {
			return nil
		}
		if next.Kind != yaml.MappingNode {
			stop()
		}
		block = next
	}
	var out []plugin
	for i := 0; i+1 < len(block.Content); i += 2 {
		if entry := follow(block.Content[i+1]); entry.Kind == yaml.MappingNode {
			module := ""
			if v, ok := scalarOf(entry, "moduleName"); ok && Truthy(v) {
				module = settings.PyStrip(pyText(v))
			}
			out = append(out, plugin{block.Content[i].Value, module})
		}
	}
	return out
}

func diff(before, after []plugin) (renames []routes.PluginRename, gone []string) {
	named := func(list []plugin) map[string]bool {
		out := map[string]bool{}
		for _, p := range list {
			out[p.name] = true
		}
		return out
	}
	was, is := named(before), named(after)
	added := map[string][]string{}
	for _, p := range after {
		if !was[p.name] {
			added[p.module] = append(added[p.module], p.name)
		}
	}
	for _, old := range before {
		if is[old.name] {
			continue
		}
		if to := added[old.module]; old.module != "" && len(to) > 0 {
			renames = append(renames, routes.PluginRename{From: old.name, To: to[0]})
			added[old.module] = to[1:]
			continue
		}
		gone = append(gone, old.name)
	}
	return renames, gone
}

func readable(budget *routes.Budget, text string) (root *yaml.Node, bad *yamlrt.Problem) {
	before := *budget
	err := func() (err error) {
		defer guard(&err)
		if root, err = parse(budget, text); err == nil && root != nil {
			value(root)
		}
		return err
	}()
	if err == nil {
		return root, nil
	}
	*budget = before
	return looseRoot(budget, text)
}

func Check(budget *routes.Budget, before, after string) (out *Checked, err error) {
	defer guard(&err)
	next, bad := readable(budget, after)
	if bad != nil && bad.Kind == yamlrt.TooLarge {
		return nil, unreadable(bad)
	}
	if bad != nil {
		return nil, &Refusal{Status: 400, Spec: &i18n.Spec{ID: "Invalid YAML: %(error)s", Params: []i18n.Param{param("error", bad.Text())}}}
	}
	if next != nil {
		if next.Kind != yaml.MappingNode && !isNull(next) {
			refuse(400, "Static config is not a mapping")
		}
	}
	old, bad := readable(budget, before)
	if bad != nil {
		old = nil
	}
	out = &Checked{}
	if old != nil && Truthy(value(old)) {
		if old.Kind != yaml.MappingNode {
			old = nil
		}
		out.Renames, out.Gone = diff(plugins(old), plugins(next))
	}
	if next != nil && next.Kind == yaml.MappingNode {
		out.Warnings = udpClashes(get(next, entryPointsKey(next)), nil)
	}
	return out, nil
}

func Warnings(content string) ([]*i18n.Spec, bool) {
	checked, err := Check(NewBudget(), "", content)
	if err != nil {
		return nil, false
	}
	return checked.Warnings, true
}
