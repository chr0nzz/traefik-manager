package routes

import "go.yaml.in/yaml/v3"

func (p *Parsed) mapValue(m *yaml.Node, key string) (*yaml.Node, int) {
	if m == nil || m.Kind != yaml.MappingNode || m.Anchor != "" {
		stop("middleware path")
	}
	if p.keyIndex == nil {
		p.keyIndex = map[*yaml.Node]map[string]int{}
	}
	idx, ok := p.keyIndex[m]
	if !ok {
		idx = map[string]int{}
		for i := 0; i+1 < len(m.Content); i += 2 {
			k := m.Content[i]
			if k.Kind != yaml.ScalarNode || k.Anchor != "" || k.Tag == "!!merge" || (k.Value == "<<" && !quoted(k)) {
				stop("middleware path key")
			}
			if _, seen := idx[k.Value]; !seen {
				idx[k.Value] = i
			}
		}
		p.keyIndex[m] = idx
	}
	i, ok := idx[key]
	if !ok {
		stop("middleware path missing")
	}
	return m.Content[i+1], i
}

func plainTree(n *yaml.Node) {
	if n.Kind == yaml.AliasNode || n.Anchor != "" || n.Style&yaml.TaggedStyle != 0 {
		stop("middleware anchors or tags")
	}
	if n.Kind == yaml.MappingNode {
		for i := 0; i < len(n.Content); i += 2 {
			if k := n.Content[i]; k.Kind == yaml.ScalarNode && k.Value == "<<" && !quoted(k) {
				stop("middleware merge key")
			}
		}
	}
	for _, c := range n.Content {
		plainTree(c)
	}
}

func nextLine(m *yaml.Node, i int) int {
	if i+2 < len(m.Content) {
		return m.Content[i+2].Line
	}
	return 0
}

func dumpMiddleware(l loaded, proto, name string, value any) (text string) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(bail); !ok {
				panic(r)
			}
			var ok bool
			if text, ok = l.p.middlewareSource(proto, name, value); !ok {
				text = dumpPlain(value)
			}
		}
	}()
	p := l.p
	if p == nil || p.doc == nil || p.templated || p.doc.Root == nil {
		stop("middleware dump source")
	}
	root := p.doc.Root
	block, bi := p.mapValue(root, proto)
	mws, mi := p.mapValue(block, "middlewares")
	v, vi := p.mapValue(mws, name)
	plainTree(v)
	if v.Kind != yaml.MappingNode && v.Kind != yaml.SequenceNode {
		stop("middleware scalar")
	}
	end := nextLine(mws, vi)
	if end == 0 {
		end = nextLine(block, mi)
	}
	if end == 0 {
		end = nextLine(root, bi)
	}
	start := mws.Content[vi].Line
	first := end
	if len(v.Content) > 0 {
		first = v.Content[0].Line
	}
	if p.doc.NotesIn(start, first) || ((hasBlockScalar(v) || v.Style&yaml.FlowStyle != 0) && p.doc.NotesIn(start, end)) {
		stop("middleware comments")
	}
	return string(p.doc.Dump(v))
}

func hasBlockScalar(n *yaml.Node) bool {
	if n.Kind == yaml.ScalarNode && n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
		return true
	}
	for _, c := range n.Content {
		if hasBlockScalar(c) {
			return true
		}
	}
	return false
}
