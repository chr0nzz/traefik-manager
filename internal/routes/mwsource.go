package routes

import (
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

func (p *Parsed) sourceLines() []string {
	if p.lines == nil && p.src != "" {
		p.lines = strings.Split(p.src, "\n")
	}
	return p.lines
}

func (p *Parsed) middlewareSource(proto, name string, value any) (string, bool) {
	if p == nil || p.root == nil {
		return "", false
	}
	block := valueNode(p.root, proto)
	mws := valueNode(block, "middlewares")
	if mws == nil || mws.Style&yaml.FlowStyle != 0 {
		return "", false
	}
	key, v := p.entryNode(mws, name)
	if v == nil || v.Kind != yaml.MappingNode || v.Style&yaml.FlowStyle != 0 || v.Line <= key.Line || linked(v) {
		return "", false
	}
	lines := p.sourceLines()
	indent, base := v.Column-1, key.Column-1
	if v.Line > len(lines) || indent <= base {
		return "", false
	}
	start := key.Line
	end := v.Line
	for end < len(lines) {
		l := lines[end]
		if t := strings.TrimLeft(l, " "); t != "" && len(l)-len(t) <= base {
			break
		}
		end++
	}
	var b strings.Builder
	for _, l := range lines[start:end] {
		t := strings.TrimLeft(l, " ")
		switch {
		case t == "":
		case len(l)-len(t) >= indent:
			b.WriteString(l[indent:])
		case t[0] == '#':
			b.WriteString(t)
		default:
			return "", false
		}
		b.WriteByte('\n')
	}
	text := strings.TrimRight(b.String(), "\n") + "\n"
	return text, p.sameWhenAlone(text, value)
}

func linked(n *yaml.Node) bool {
	return n.Kind == yaml.AliasNode || n.Anchor != "" || n.Style&yaml.TaggedStyle != 0 || slices.ContainsFunc(n.Content, linked)
}

func (p *Parsed) sameWhenAlone(text string, value any) bool {
	sanitized, mapping := yamlrt.SanitizeTemplates(text)
	cfg, err := ownfile.ParseConfig(sanitized, MaxFileBytes/16)
	if err != nil || cfg.Twice != "" {
		return false
	}
	c := &converter{ctx: noContext, restorer: yamlrt.NewRestorer(mapping), req: NewBudget()}
	return sameValue(c.wide(cfg.Value), value)
}

func sameValue(a, b any) bool {
	switch x := a.(type) {
	case *Dict:
		y, ok := b.(*Dict)
		if !ok || x.Len() != y.Len() {
			return false
		}
		for i, k := range x.Keys {
			if y.Keys[i] != k || !sameValue(x.M[k], y.M[k]) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !sameValue(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	switch b.(type) {
	case *Dict, []any:
		return false
	}
	return a == b
}

func valueNode(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if k := m.Content[i]; k.Kind == yaml.ScalarNode && k.Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func (p *Parsed) entryNode(m *yaml.Node, shown string) (key, value *yaml.Node) {
	if p.entries == nil {
		p.entries = map[*yaml.Node]map[string]int{}
	}
	idx, ok := p.entries[m]
	if !ok {
		idx = map[string]int{}
		for i := 0; i+1 < len(m.Content); i += 2 {
			if k := m.Content[i]; k.Kind == yaml.ScalarNode {
				name := k.Value
				if p.restorer != nil {
					name, _ = p.restorer.RestoreContext(noContext, name, MaxFileBytes)
				}
				if _, seen := idx[name]; !seen {
					idx[name] = i
				}
			}
		}
		p.entries[m] = idx
	}
	i, ok := idx[shown]
	if !ok {
		return nil, nil
	}
	return m.Content[i], m.Content[i+1]
}
