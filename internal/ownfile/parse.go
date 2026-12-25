package ownfile

import "strings"

const (
	maxDepth = 1000
	maxNodes = 1 << 20

	tooManyValues = "too many values"
)

type nodeKind int

const (
	scalarNode nodeKind = iota
	listNode
	mapNode
)

type node struct {
	kind  nodeKind
	tag   string
	plain bool
	minor int
	text  []rune
	line  int
	items []*node
	busy  bool
	done  bool
	value any
	size  int
}

type parser struct {
	s       *scanner
	handles map[string]string
	anchors map[string]*node
	depth   int
	most    int
	room    int
	count   int
}

const coreTag = "tag:yaml.org,2002:"

func (p *parser) fail(what string) {
	t := p.s.next()
	panic(&SyntaxError{Line: t.line, Msg: what})
}

func parseYAML(text string, most, room int) (docs []*node, err error) {
	defer func() {
		if e := recover(); e != nil {
			se, ok := e.(*SyntaxError)
			if !ok {
				panic(e)
			}
			docs, err = nil, se
		}
	}()
	s, err := newScanner(text)
	if err != nil {
		return nil, err
	}
	p := &parser{s: s, most: most, room: min(room, maxNodes)}
	s.get()
	implicit := true
	for {
		p.anchors = map[string]*node{}
		if implicit && !s.check(tkDirective, tkDocStart, tkStreamEnd) {
			p.handles = map[string]string{"!": "!", "!!": coreTag}
			docs = append(docs, p.node(true, false))
		} else {
			for s.check(tkDocEnd) {
				s.get()
			}
			if s.check(tkStreamEnd) {
				return docs, nil
			}
			p.directives()
			if !s.check(tkDocStart) {
				p.fail("a second document needs a --- line")
			}
			s.get()
			if s.check(tkDirective, tkDocStart, tkDocEnd, tkStreamEnd) {
				docs = append(docs, p.empty())
			} else {
				docs = append(docs, p.node(true, false))
			}
		}
		explicit := false
		if s.check(tkDocEnd) {
			t := s.get()
			if !s.check(tkStreamEnd) && s.next().line == t.line {
				p.fail("text after a document end marker")
			}
			explicit = true
		}
		implicit = explicit && s.minor != 1
	}
}

func (p *parser) directives() {
	p.handles = map[string]string{}
	yaml := false
	for p.s.check(tkDirective) {
		t := p.s.get()
		switch string(t.text) {
		case "YAML":
			if yaml {
				p.fail("two YAML directives")
			}
			yaml = true
		case "TAG":
			if _, dup := p.handles[t.handle]; dup {
				p.fail("two TAG directives for one handle")
			}
			p.handles[t.handle] = t.prefix
		}
	}
	for k, v := range map[string]string{"!": "!", "!!": coreTag} {
		if _, ok := p.handles[k]; !ok {
			p.handles[k] = v
		}
	}
}

func (p *parser) charge() {
	if p.count++; p.count > p.room {
		p.fail(tooManyValues)
	}
}

func (p *parser) empty() *node {
	p.charge()
	return &node{kind: scalarNode, plain: true, minor: p.s.minor, line: p.s.next().line}
}

func (p *parser) node(block, indentless bool) *node {
	s := p.s
	if s.check(tkAlias) {
		t := s.get()
		n := p.anchors[string(t.text)]
		if n == nil {
			panic(&SyntaxError{Line: t.line, Msg: "an alias without its anchor"})
		}
		return n
	}
	p.charge()
	p.depth++
	if p.depth > p.most {
		p.fail("nested too deep")
	}
	defer func() { p.depth-- }()
	n := &node{line: s.next().line}
	anchor, tagged := "", false
	property := func(k tokenKind) {
		if !s.check(k) {
			return
		}
		t := s.get()
		if k == tkAnchor {
			anchor = string(t.text)
			return
		}
		tagged = true
		n.tag = t.suffix
		if t.handle != "" {
			prefix, ok := p.handles[t.handle]
			if !ok {
				panic(&SyntaxError{Line: t.line, Msg: "an unknown tag handle"})
			}
			n.tag = prefix + t.suffix
		}
	}
	if s.check(tkAnchor) {
		property(tkAnchor)
		property(tkTag)
	} else {
		property(tkTag)
		property(tkAnchor)
	}
	if n.tag == "!" {
		n.tag = ""
	}
	n.minor = s.minor
	keep := func() {
		if anchor != "" {
			p.anchors[anchor] = n
		}
	}
	switch {
	case indentless && s.check(tkBlockEntry):
		n.kind = listNode
		keep()
		for s.check(tkBlockEntry) {
			s.get()
			if s.check(tkBlockEntry, tkKey, tkValue, tkBlockEnd) {
				n.items = append(n.items, p.empty())
			} else {
				n.items = append(n.items, p.node(true, false))
			}
		}
	case s.check(tkScalar):
		t := s.get()
		n.text = t.text
		n.plain = t.plain && n.tag == "" || tagged && n.tag == ""
		keep()
	case s.check(tkFlowSeqStart):
		n.kind = listNode
		keep()
		p.flowList(n)
	case s.check(tkFlowMapStart):
		n.kind = mapNode
		keep()
		p.flowMap(n)
	case block && s.check(tkBlockSeqStart):
		n.kind = listNode
		keep()
		s.get()
		for s.check(tkBlockEntry) {
			s.get()
			if s.check(tkBlockEntry, tkBlockEnd) {
				n.items = append(n.items, p.empty())
			} else {
				n.items = append(n.items, p.node(true, false))
			}
		}
		if !s.check(tkBlockEnd) {
			p.fail("a list item was expected")
		}
		s.get()
	case block && s.check(tkBlockMapStart):
		n.kind = mapNode
		keep()
		p.blockMap(n)
	case anchor != "" || tagged:
		n.plain = n.tag == ""
		keep()
	default:
		p.fail("a value was expected")
	}
	return n
}

func (p *parser) blockMap(n *node) {
	s := p.s
	s.get()
	for {
		var key *node
		switch {
		case s.check(tkKey):
			s.get()
			if s.check(tkKey, tkValue, tkBlockEnd) {
				key = p.empty()
			} else {
				key = p.node(true, true)
			}
		case s.minor != 1 && s.check(tkValue):
			key = p.empty()
		case s.check(tkBlockEnd):
			s.get()
			return
		default:
			p.fail("a key was expected")
		}
		val := (*node)(nil)
		if s.check(tkValue) {
			s.get()
			if !s.check(tkKey, tkValue, tkBlockEnd) {
				val = p.node(true, true)
			}
		}
		if val == nil {
			val = p.empty()
		}
		n.items = append(n.items, key, val)
	}
}

func (p *parser) flowList(n *node) {
	s := p.s
	s.get()
	for first := true; !s.check(tkFlowSeqEnd); first = false {
		if !first {
			if !s.check(tkFlowEntry) {
				p.fail("a comma or ] was expected")
			}
			s.get()
		}
		if s.check(tkKey) {
			pair := &node{kind: mapNode, minor: s.minor, line: s.next().line}
			s.get()
			key, val := (*node)(nil), (*node)(nil)
			if !s.check(tkValue, tkFlowEntry, tkFlowSeqEnd) {
				key = p.node(false, false)
			} else {
				key = p.empty()
			}
			if s.check(tkValue) {
				s.get()
				if !s.check(tkFlowEntry, tkFlowSeqEnd) {
					val = p.node(false, false)
				}
			}
			if val == nil {
				val = p.empty()
			}
			pair.items = []*node{key, val}
			n.items = append(n.items, pair)
			continue
		}
		if s.check(tkFlowSeqEnd) {
			break
		}
		n.items = append(n.items, p.node(false, false))
	}
	s.get()
}

func (p *parser) flowMap(n *node) {
	s := p.s
	s.get()
	for first := true; !s.check(tkFlowMapEnd); first = false {
		if !first {
			if !s.check(tkFlowEntry) {
				p.fail("a comma or } was expected")
			}
			s.get()
		}
		var key, val *node
		switch {
		case s.check(tkKey):
			s.get()
			if s.check(tkValue, tkFlowEntry, tkFlowMapEnd) {
				key = p.empty()
			} else {
				key = p.node(false, false)
			}
		case s.minor != 1 && s.check(tkValue):
			key = p.empty()
		case s.check(tkFlowMapEnd):
			s.get()
			return
		default:
			key = p.node(false, false)
			n.items = append(n.items, key, p.empty())
			continue
		}
		if s.check(tkValue) {
			s.get()
			if !s.check(tkFlowEntry, tkFlowMapEnd) {
				val = p.node(false, false)
			}
		}
		if val == nil {
			val = p.empty()
		}
		n.items = append(n.items, key, val)
	}
	s.get()
}

func shortTag(tag string) string { return strings.TrimPrefix(tag, coreTag) }
