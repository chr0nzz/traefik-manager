package staticedit

import (
	"math"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

type Refusal struct {
	Status int
	Spec   *i18n.Spec
}

func (r *Refusal) Error() string { return i18n.Render(r.Spec, i18n.Null) }

func param(k string, v any) i18n.Param { return i18n.Param{Key: k, Value: v} }

func refuse(status int, id string, params ...i18n.Param) {
	panic(bail{&Refusal{Status: status, Spec: &i18n.Spec{ID: id, Params: params}}})
}

type editor struct {
	doc    *yamlrt.Doc
	root   *yaml.Node
	budget *routes.Budget
	text   *source
}

func open(budget *routes.Budget, src string) *editor {
	root, err := parse(budget, src)
	if err != nil {
		panic(bail{err})
	}
	if root == nil {
		return empty(budget)
	}
	if v := value(root); !Truthy(v) {
		return empty(budget)
	}
	if root.Kind != yaml.MappingNode {
		refuse(400, "Static config is not a mapping")
	}
	d, perr := yamlrt.ParseStatic([]byte(src))
	if perr != nil || d.OddNotes() {
		stop()
	}
	return &editor{doc: d, root: d.Root, budget: budget}
}

func empty(budget *routes.Budget) *editor {
	d := yamlrt.NewStatic()
	return &editor{doc: d, root: d.Root, budget: budget}
}

func (e *editor) finish() (string, any) {
	if e.text != nil {
		raw := e.finishText()
		parsed, err := Shown(e.budget, raw)
		if err != nil {
			panic(bail{&Refusal{Status: 409, Spec: &i18n.Spec{ID: "%(file)s cannot be read: %(error)s", Params: []i18n.Param{param("file", FileName), param("error", err.Error())}}}})
		}
		return raw, OrEmpty(parsed)
	}
	raw, err := e.doc.Bytes()
	if err != nil {
		stop()
	}
	parsed, err := Parsed(e.budget, string(raw))
	if err != nil {
		panic(bail{err})
	}
	return string(raw), OrEmpty(parsed)
}

func follow(n *yaml.Node) *yaml.Node {
	if n != nil && n.Kind == yaml.AliasNode {
		return n.Alias
	}
	return n
}

func get(m *yaml.Node, key string) *yaml.Node { return follow(yamlrt.Lookup(m, key)) }

func has(m *yaml.Node, key string) bool { return yamlrt.Lookup(m, key) != nil }

func dict(m *yaml.Node, key string) *yaml.Node {
	if n := get(m, key); n != nil && n.Kind == yaml.MappingNode {
		return n
	}
	return nil
}

func dictOrNew(m *yaml.Node, key string) *yaml.Node {
	if n := dict(m, key); n != nil {
		return n
	}
	return yamlrt.NewMapping()
}

func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && !quoted(n) && yamlrt.ResolvePlain(n.Value) == "!!null"
}

func (e *editor) block(key string) *yaml.Node {
	n := get(e.root, key)
	switch {
	case n == nil || isNull(n):
		n = yamlrt.NewMapping()
		e.set(e.root, key, n)
	case n.Kind != yaml.MappingNode:
		e.odd(key)
	}
	return n
}

func (e *editor) set(m *yaml.Node, key string, v any) {
	if e.doc.Set(m, key, v) != nil {
		stop()
	}
}

func (e *editor) pop(m *yaml.Node, key string) *yaml.Node {
	n := get(m, key)
	e.doc.Delete(m, key)
	return n
}

func (e *editor) setOrPop(m *yaml.Node, key string, keep bool, v any) {
	if keep {
		e.set(m, key, v)
	} else {
		e.pop(m, key)
	}
}

func (e *editor) attach(m *yaml.Node, key string, child *yaml.Node) {
	e.setOrPop(m, key, len(child.Content) > 0, child)
}

func scalarOf(m *yaml.Node, key string) (any, bool) {
	n := get(m, key)
	if n == nil {
		return nil, false
	}
	return value(n), true
}

func pyText(v any) string {
	switch v.(type) {
	case map[string]any, []any:
		stop()
	}
	return settings.PyStr(v)
}

func sameValue(a, b any) bool {
	switch a.(type) {
	case map[string]any, yamlrt.Map, []any:
		stop()
	}
	switch b.(type) {
	case map[string]any, yamlrt.Map, []any:
		return false
	}
	x, ok1 := number(a)
	y, ok2 := number(b)
	if ok1 || ok2 {
		return ok1 && ok2 && x == y
	}
	return a == b
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int64:
		if x > 1<<53 || x < -(1<<53) {
			stop()
		}
		return float64(x), true
	case float64:
		if math.IsNaN(x) {
			stop()
		}
		return x, true
	case nil, string:
		return 0, false
	}
	stop()
	return 0, false
}
