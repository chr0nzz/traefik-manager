package yamlrt

import (
	"strings"

	"go.yaml.in/yaml/v3"
)

const maxCompareDepth = 200

type Comparer struct {
	Left int
}

func plainText(n *yaml.Node) (string, string) {
	tag := n.ShortTag()
	switch tag {
	case tagNull:
		return tag, ""
	case tagBool:
		return tag, strings.ToLower(n.Value)
	case tagInt, tagFloat:
		return tag, strings.TrimPrefix(n.Value, "+")
	}
	return tag, n.Value
}

func target(n *yaml.Node) *yaml.Node {
	if n != nil && n.Kind == yaml.AliasNode {
		return n.Alias
	}
	return n
}

func (c *Comparer) Same(a, b *yaml.Node) bool { return c.same(a, b, 0) }

func (c *Comparer) same(a, b *yaml.Node, depth int) bool {
	a, b = target(a), target(b)
	c.Left--
	if c.Left < 0 || depth > maxCompareDepth || a == nil || b == nil {
		return a == nil && b == nil && c.Left >= 0
	}
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case yaml.ScalarNode:
		at, av := plainText(a)
		bt, bv := plainText(b)
		return at == bt && av == bv
	case yaml.SequenceNode:
		if len(a.Content) != len(b.Content) || a.ShortTag() != b.ShortTag() {
			return false
		}
		for i := range a.Content {
			if !c.same(a.Content[i], b.Content[i], depth+1) {
				return false
			}
		}
		return true
	case yaml.MappingNode:
		if len(a.Content) != len(b.Content) || a.ShortTag() != b.ShortTag() {
			return false
		}
		at := make(map[[2]string]int, len(b.Content)/2)
		for i := 0; i+1 < len(b.Content); i += 2 {
			if target(b.Content[i]).Kind == yaml.ScalarNode {
				t, v := plainText(target(b.Content[i]))
				at[[2]string{t, v}] = i
			}
		}
		for i := 0; i+1 < len(a.Content); i += 2 {
			j := i
			if k := target(a.Content[i]); k.Kind == yaml.ScalarNode {
				t, v := plainText(k)
				var ok bool
				if j, ok = at[[2]string{t, v}]; !ok {
					return false
				}
			} else if !c.same(k, b.Content[i], depth+1) {
				return false
			}
			if !c.same(a.Content[i+1], b.Content[j+1], depth+1) {
				return false
			}
		}
		return true
	}
	return false
}

func (c *Comparer) flowText(b *strings.Builder, n *yaml.Node, depth int) bool {
	n = target(n)
	c.Left--
	if n == nil || c.Left < 0 || depth > maxCompareDepth {
		return false
	}
	if n.Style&yaml.TaggedStyle != 0 && n.Tag != "" {
		b.WriteString(n.Tag + " ")
	}
	switch n.Kind {
	case yaml.ScalarNode:
		if n.ShortTag() == tagStr || quotedStyle(n) || n.Style&yaml.TaggedStyle != 0 {
			b.WriteString(doubleQuoted(n.Value))
		} else if n.Value == "" {
			b.WriteString("null")
		} else {
			b.WriteString(n.Value)
		}
	case yaml.SequenceNode:
		b.WriteByte('[')
		for i, x := range n.Content {
			if i > 0 {
				b.WriteString(", ")
			}
			if !c.flowText(b, x, depth+1) {
				return false
			}
		}
		b.WriteByte(']')
	case yaml.MappingNode:
		b.WriteByte('{')
		for i := 0; i+1 < len(n.Content); i += 2 {
			if i > 0 {
				b.WriteString(", ")
			}
			if target(n.Content[i]).Kind != yaml.ScalarNode || !c.flowText(b, n.Content[i], depth+1) {
				return false
			}
			b.WriteString(": ")
			if !c.flowText(b, n.Content[i+1], depth+1) {
				return false
			}
		}
		b.WriteByte('}')
	default:
		return false
	}
	return true
}

func quotedStyle(n *yaml.Node) bool {
	return n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) != 0
}

func (c *Comparer) AnchorLine(name string, n *yaml.Node) (string, bool) {
	var b strings.Builder
	b.WriteString("  - &" + name + " ")
	if !c.flowText(&b, n, 0) {
		return "", false
	}
	return b.String(), true
}

func (c *Comparer) Spent() bool { return c.Left < 0 }

func AliasNames(text string) map[string]bool {
	out := map[string]bool{}
	for {
		i := strings.IndexByte(text, '*')
		if i < 0 {
			return out
		}
		text = text[i+1:]
		end := strings.IndexAny(text, " \t\r\n,]}:")
		if end < 0 {
			end = len(text)
		}
		if end > 0 {
			out[text[:end]] = true
		}
	}
}

func ParseSourceWith(anchors []string, text string, h *TextHider, charge func(string) bool) (*Source, *Problem) {
	n := len(anchors) + 1
	text = strings.ReplaceAll(strings.TrimPrefix(text, byteOrderMark), "\r\n", "\n")
	s, p := ParseSource("\""+h.prefix+"anchors\":\n"+strings.Join(anchors, "\n")+"\n"+text, h, charge)
	if p != nil {
		p.Line = max(p.Line-n, 1)
		p.First = max(p.First-n, 0)
		return nil, p
	}
	s.raw, s.hidden, s.end = s.raw[n:], s.hidden[n:], s.end-n
	covered, byLine := map[int]bool{}, map[int]int{}
	for l := range s.covered {
		covered[l-n] = true
	}
	kept := s.Comments[:0]
	for _, c := range s.Comments {
		if c.Line > n {
			c.Line -= n
			byLine[c.Line] = len(kept)
			kept = append(kept, c)
		}
	}
	s.Comments, s.covered, s.byLine = kept, covered, byLine
	if s.Root.Kind == yaml.MappingNode && len(s.Root.Content) >= 2 {
		s.Root.Content = s.Root.Content[2:]
	}
	if len(s.Root.Content) == 0 {
		s.Root = nil
	}
	moveUp(s.Root, n)
	return s, nil
}

func moveUp(n *yaml.Node, by int) {
	if n == nil {
		return
	}
	n.Line -= by
	for _, c := range n.Content {
		moveUp(c, by)
	}
}

func dumpNode(n *yaml.Node, flat bool) []byte {
	e := &emitter{d: newDoc(nil), flat: flat, aliased: map[string]bool{}, emitted: map[*yaml.Node]bool{}}
	inside := map[*yaml.Node]bool{}
	var targets []*yaml.Node
	var walk func(n *yaml.Node)
	walk = func(n *yaml.Node) {
		if n.Kind == yaml.AliasNode {
			targets = append(targets, n.Alias)
			return
		}
		if n.Anchor != "" {
			inside[n] = true
			e.aliased[n.Anchor] = true
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(n)
	for _, t := range targets {
		if !inside[t] {
			e.emitted[t] = true
		}
	}
	e.emitRoot(n)
	return []byte(e.buf.String())
}
