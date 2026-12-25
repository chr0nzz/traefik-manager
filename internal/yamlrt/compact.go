package yamlrt

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const (
	compactWidth = 80
	noIndent     = -1
	maxSimpleKey = 128
)

func ParseStatic(raw []byte) (*Doc, error) {
	src, err := normalizeSource(raw)
	if err != nil {
		return nil, err
	}
	d, err := parseSource(src, nil)
	if err != nil {
		return nil, err
	}
	d.compact = true
	return d, nil
}

func NewStatic() *Doc {
	d := newDoc(nil)
	d.compact = true
	d.Root = NewMapping()
	return d
}

func (e *emitter) dashOf(indent int) int {
	if e.compact || e.flat {
		return indent
	}
	return indent + 2
}

func (e *emitter) nestedDash(dash int) int {
	if e.compact {
		return dash + 2
	}
	return dash + 4
}

func (e *emitter) wrapTo(indent int) {
	e.write("\n")
	if indent > 0 {
		e.write(strings.Repeat(" ", indent))
	}
}

type flowWriter struct {
	e     *emitter
	space bool
}

func deeper(indent int) int {
	if indent == noIndent {
		return noIndent
	}
	return indent + 2
}

func (e *emitter) compactValue(n *yaml.Node, indent int, space, simpleKey, root bool) {
	w := &flowWriter{e: e, space: space}
	w.node(n, indent, 0, simpleKey, root)
}

func (w *flowWriter) token(s string) {
	if !w.space {
		s = " " + s
	}
	w.space = false
	w.e.write(s)
}

func (w *flowWriter) open(s string) {
	w.token(s)
	w.space = true
}

func (w *flowWriter) close(s string) {
	w.space = false
	w.e.write(s)
}

func (w *flowWriter) wrap(indent int) {
	if w.e.col > compactWidth {
		w.e.wrapTo(max(indent, 0))
		w.space = true
	}
}

func (w *flowWriter) node(n *yaml.Node, indent, flow int, simpleKey, root bool) {
	w.resolved(w.e.resolve(n), indent, flow, simpleKey, root, false)
}

func (w *flowWriter) align(n *yaml.Node, indent, flow int) {
	if indent == noIndent && flow >= 2 && w.e.col == 0 && n.Kind != yaml.ScalarNode && n.Kind != yaml.AliasNode {
		w.e.write(" ")
	}
}

func (w *flowWriter) resolved(n *yaml.Node, indent, flow int, simpleKey, root, bare bool) {
	if n.Kind == yaml.AliasNode {
		w.token("*" + n.Value)
		return
	}
	if p := w.e.props(n); p != "" {
		w.token(p)
	}
	switch n.Kind {
	case yaml.MappingNode:
		w.mapping(n, indent, flow, bare)
	case yaml.SequenceNode:
		w.sequence(n, indent, flow)
	default:
		w.scalar(n, indent, flow, simpleKey, root)
	}
}

func (w *flowWriter) sequence(n *yaml.Node, indent, flow int) {
	w.open("[")
	for i, c := range n.Content {
		if i > 0 {
			w.close(",")
		}
		w.wrap(indent)
		c = w.e.resolve(c)
		w.align(c, indent, flow+1)
		w.resolved(c, deeper(indent), flow+1, false, false, c.Kind == yaml.MappingNode && len(c.Content) == 2)
	}
	w.close("]")
}

func (w *flowWriter) mapping(n *yaml.Node, indent, flow int, bare bool) {
	first, last := "{", "}"
	if bare {
		first, last = "", ""
	}
	w.open(first)
	for i := 0; i+1 < len(n.Content); i += 2 {
		if i > 0 {
			w.close(",")
		}
		w.wrap(indent)
		k := n.Content[i]
		if w.e.shortKey(k) {
			w.node(k, deeper(indent), flow+1, true, false)
			w.close(":")
		} else {
			w.token("?")
			w.node(k, deeper(indent), flow+1, false, false)
			w.wrap(indent)
			w.token(":")
		}
		w.node(n.Content[i+1], deeper(indent), flow+1, false, false)
	}
	w.close(last)
}

func (e *emitter) shortKey(k *yaml.Node) bool {
	size := 0
	if k.Kind == yaml.AliasNode {
		return true
	}
	if k.Anchor != "" {
		size += utf8.RuneCountInString(k.Anchor)
	}
	switch k.Kind {
	case yaml.ScalarNode:
		return size+len(k.ShortTag())+utf8.RuneCountInString(k.Value) < maxSimpleKey && !isBlockScalar(k) && !analyze(k.Value).multiline
	case yaml.MappingNode, yaml.SequenceNode:
		return size < maxSimpleKey && !isBlockCollection(k)
	}
	return false
}

func (w *flowWriter) scalar(n *yaml.Node, indent, flow int, simpleKey, root bool) {
	text, style := w.e.scalarChoice(n, flow, simpleKey, root)
	switch style {
	case yaml.DoubleQuotedStyle:
		w.token(`"`)
		w.e.wrapDouble([]rune(text), max(indent, 0), !simpleKey)
		w.close(`"`)
	case yaml.SingleQuotedStyle:
		w.token("'")
		w.e.wrapSingle([]rune(text), max(indent, 0), !simpleKey)
		w.close("'")
	default:
		if text == "" {
			return
		}
		if !w.space {
			w.e.write(" ")
		}
		w.space = w.e.wrapPlain([]rune(text), indent, !simpleKey)
	}
}

func (e *emitter) wrapPlain(text []rune, indent int, split bool) (space bool) {
	start, spaces := 0, false
	for end := 0; end <= len(text); end++ {
		var ch rune = -1
		if end < len(text) {
			ch = text[end]
		}
		switch {
		case spaces:
			if ch != ' ' {
				if start+1 == end && e.col >= compactWidth && split {
					e.wrapTo(max(indent, 0))
					space = false
				} else {
					e.write(string(text[start:end]))
				}
				start = end
			}
		case ch == -1 || ch == ' ':
			if end-start+e.col > compactWidth && indent != noIndent && e.col > indent {
				e.wrapTo(indent)
				space = true
			}
			e.write(string(text[start:end]))
			start = end
		}
		spaces = ch == ' '
	}
	return space
}

func (e *emitter) wrapSingle(text []rune, indent int, split bool) {
	start := 0
	spaces, breaks := false, false
	for end := 0; end <= len(text); end++ {
		var ch rune = -1
		if end < len(text) {
			ch = text[end]
		}
		switch {
		case spaces:
			if ch != ' ' {
				if start+1 == end && e.col > compactWidth && split && start != 0 && end != len(text) {
					e.wrapTo(indent)
				} else {
					e.write(string(text[start:end]))
				}
				start = end
			}
		case breaks:
			if ch == -1 || !isBreak(ch) {
				if text[start] == '\n' {
					e.write("\n")
				}
				for _, br := range text[start:end] {
					e.write(string(br))
				}
				e.pad(indent)
				start = end
			}
		case ch == -1 || ch == ' ' || isBreak(ch) || ch == '\'':
			if start < end {
				e.write(string(text[start:end]))
				start = end
			}
		}
		if ch == '\'' {
			e.write("''")
			start = end + 1
		}
		spaces = ch == ' '
		breaks = ch != -1 && isBreak(ch)
	}
}

func plainInDouble(r rune) bool {
	switch r {
	case '"', '\\', 0x85, 0x2028, 0x2029, 0xFEFF:
		return false
	}
	return (r >= 0x20 && r <= 0x7E) || (r >= 0xA0 && r <= 0xD7FF) || (r >= 0xE000 && r <= 0xFFFD) || (r >= 0x10000 && r <= 0x10FFFF)
}

func escapeDouble(r rune) string {
	if esc, ok := escapes[r]; ok {
		return "\\" + esc
	}
	switch {
	case r <= 0xFF:
		return fmt.Sprintf("\\x%02X", r)
	case r <= 0xFFFF:
		return fmt.Sprintf("\\u%04X", r)
	}
	return fmt.Sprintf("\\U%08X", r)
}

type runeIndex struct {
	text                  []rune
	space, quote, breakAt int
}

func (x *runeIndex) next(from int, at *int, match func(rune) bool) int {
	if *at >= from {
		return *at
	}
	i := from
	for i < len(x.text) && !match(x.text[i]) {
		i++
	}
	*at = i
	return i
}

func newRuneIndex(text []rune) *runeIndex {
	return &runeIndex{text: text, space: -1, quote: -1, breakAt: -1}
}

func (x *runeIndex) foldsCleanly(start, end int) bool {
	text := x.text
	space := x.next(end, &x.space, func(r rune) bool { return r == ' ' })
	if space >= len(text) {
		return false
	}
	stop := space
	if br := x.next(end, &x.breakAt, func(r rune) bool { return r == '\n' }); br < space {
		stop = br
	}
	if stop+1 >= len(text) {
		return false
	}
	if text[stop] == '\n' && text[stop+1] != ' ' {
		return false
	}
	quote := x.next(end, &x.quote, func(r rune) bool { return r == '"' || r == '\'' })
	return quote >= stop && text[stop+1] != ' ' && text[stop+1] != '\n' && !(text[end-1] == ' ' && text[end] == ' ') && start != end
}

func (e *emitter) wrapDouble(text []rune, indent int, split bool) {
	index := newRuneIndex(text)
	start := 0
	for end := 0; end <= len(text); end++ {
		var ch rune = -1
		if end < len(text) {
			ch = text[end]
		}
		if ch == -1 || !plainInDouble(ch) {
			if start < end {
				e.write(string(text[start:end]))
				start = end
			}
			if ch != -1 {
				e.write(escapeDouble(ch))
				start = end + 1
			}
		}
		if end == 0 || end >= len(text)-1 || (ch != ' ' && start < end) || e.col+end-start <= compactWidth || !split {
			continue
		}
		clean := index.foldsCleanly(start, end)
		if start < end {
			e.write(string(text[start:end]))
			start = end
		}
		if !clean {
			e.write("\\")
		}
		e.wrapTo(indent)
		if text[start] == ' ' {
			if clean {
				start++
			} else {
				e.write("\\")
			}
		}
	}
}

func (e *emitter) foldedSpace(count int) bool {
	return e.compact && count == 1 && e.col > compactWidth
}

func (e *emitter) compactResolved(n *yaml.Node, indent int) {
	w := &flowWriter{e: e}
	w.resolved(n, indent, 0, false, false, false)
}

func (e *emitter) compactItem(n *yaml.Node, indent int, explicit bool) {
	w := &flowWriter{e: e, space: !explicit}
	if !explicit {
		e.write(" ")
	}
	w.resolved(n, indent, 0, false, false, false)
}

func (d *Doc) OddNotes() bool { return d.oddNotes }

func (d *Doc) findOddNotes(lines []string) {
	if !d.HasNotes() || d.Root == nil {
		return
	}
	if !isBlockCollection(d.Root) {
		d.oddNotes = true
		return
	}
	d.scanNotes(d.Root, lines)
}

func (d *Doc) scanNotes(n *yaml.Node, lines []string) {
	if d.oddNotes {
		return
	}
	for i, c := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 1 && !isBlockCollection(c) && c.Line > n.Content[i-1].Line {
			d.oddNotes = d.oddNotes || d.NotesIn(n.Content[i-1].Line, c.Line)
		}
		switch {
		case isBlockCollection(c):
			d.scanNotes(c, lines)
		case len(c.Content) > 0:
			d.oddNotes = d.oddNotes || d.NotesIn(c.Line, flowEnd(c, lines))
		}
	}
}

func lastLine(n *yaml.Node) int {
	last := n.Line
	for _, c := range n.Content {
		last = max(last, lastLine(c))
	}
	return last
}

func flowEnd(n *yaml.Node, lines []string) int {
	last := lastLine(n)
	if last < 1 || last > len(lines) {
		return last
	}
	text := lines[last-1]
	if i := strings.Index(text, " #"); i >= 0 {
		text = text[:i]
	}
	if text = strings.TrimRight(text, " \t"); strings.HasSuffix(text, "]") || strings.HasSuffix(text, "}") {
		return last
	}
	for last < len(lines) && isGapLine(lines[last]) {
		last++
	}
	return last + 1
}

func (d *Doc) MoveEntry(from *yaml.Node, key string, to *yaml.Node, name string) bool {
	v := Lookup(from, key)
	if v == nil {
		return false
	}
	old := d.notes[entryKey{parent: from, key: key}]
	d.Delete(from, key)
	if d.Set(to, name, v) != nil {
		return false
	}
	if old == nil || !isBlockCollection(v) || v.Kind != yaml.MappingNode || (old.keyEOL == nil && len(old.keyGap) == 0) {
		return true
	}
	n := d.note(entryKey{parent: to, key: name})
	n.keyEOL, n.keyGap = old.keyEOL, old.keyGap
	kept := *old
	kept.keyEOL, kept.keyGap = nil, nil
	d.notes[entryKey{parent: from, key: key}] = &kept
	return true
}
