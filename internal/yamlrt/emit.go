package yamlrt

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

type emitter struct {
	d   *Doc
	buf strings.Builder
	col int
	eol *eolComment
	gap []string

	scalarIndent  int
	explicitValue bool
	aliased       map[string]bool
	emitted       map[*yaml.Node]bool
	compact       bool
	flat          bool
}

func (e *emitter) resolve(n *yaml.Node) *yaml.Node {
	if e.emitted == nil {
		e.emitted = map[*yaml.Node]bool{}
	}
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		if e.emitted[n.Alias] {
			return n
		}
		e.emitted[n.Alias] = true
		return n.Alias
	}
	if n.Anchor != "" {
		if e.emitted[n] {
			return &yaml.Node{Kind: yaml.AliasNode, Value: n.Anchor, Alias: n}
		}
		e.emitted[n] = true
	}
	return n
}

func (e *emitter) write(s string) {
	e.buf.WriteString(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		e.col = utf8.RuneCountInString(s[i+1:])
	} else {
		e.col += utf8.RuneCountInString(s)
	}
}

func (e *emitter) pad(col int) {
	if e.col < col {
		e.write(strings.Repeat(" ", col-e.col))
	}
}

func (e *emitter) writeEOL(c *eolComment) {
	if c == nil {
		return
	}
	n := c.col - e.col
	if e.col > 0 && n < 1 {
		n = 1
	}
	if n > 0 {
		e.write(strings.Repeat(" ", n))
	}
	e.write(c.text)
}

func (e *emitter) newline() {
	if e.eol != nil {
		e.writeEOL(e.eol)
		e.eol = nil
	}
	e.write("\n")
	e.flushGap()
}

func (e *emitter) writeLines(lines []string) {
	for _, g := range lines {
		e.write(g + "\n")
	}
}

func (e *emitter) flushGap() {
	for _, g := range e.gap {
		e.write(g + "\n")
	}
	e.gap = nil
}

func (e *emitter) notesFor(k entryKey) *notes {
	if e.d == nil {
		return nil
	}
	return e.d.notes[k]
}

func (e *emitter) props(n *yaml.Node) string {
	var parts []string
	if n.Anchor != "" && (n.Kind == yaml.ScalarNode || e.aliased[n.Anchor]) {
		parts = append(parts, "&"+n.Anchor)
	}
	if n.Style&yaml.TaggedStyle != 0 && n.Tag != "" {
		parts = append(parts, n.Tag)
	}
	return strings.Join(parts, " ")
}

func isBlockScalar(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0
}

func (e *emitter) emitRoot(n *yaml.Node) {
	switch {
	case n.Kind == yaml.MappingNode && isBlockCollection(n):
		if p := e.props(n); p != "" {
			e.write(p)
			e.newline()
		}
		e.blockMapping(n, 0, false)
	case n.Kind == yaml.SequenceNode && isBlockCollection(n):
		if p := e.props(n); p != "" {
			e.write(p)
			e.newline()
		}
		e.blockSequence(n, e.dashOf(0), false)
	case isBlockScalar(n):
		e.blockScalarAt(n, 0, nil)
	case e.compact:
		e.compactValue(n, noIndent, true, false, true)
		e.newline()
	default:
		e.write(e.inline(n, 0, false, true))
		e.newline()
	}
}

func (e *emitter) blockMapping(m *yaml.Node, indent int, inline bool) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		nt := e.notesFor(entryOf(m, i))
		if !(i == 0 && inline) {
			if nt != nil {
				e.writeLines(nt.preGap)
			}
			e.pad(indent)
		}
		if !e.simpleKey(k) {
			e.write("?")
			e.itemBody(k, indent, nil)
			e.pad(indent)
			e.write(":")
			e.explicitValue = true
			e.itemBody(v, indent, nt)
			continue
		}
		if e.compact {
			e.compactValue(k, indent+2, true, true, false)
		} else {
			e.write(e.inline(k, 0, true, false))
		}
		e.write(":")
		e.valueBody(v, indent, nt)
	}
	e.endOf(m)
}

func (e *emitter) endOf(c *yaml.Node) {
	if e.d != nil {
		e.writeLines(e.d.endGap[c])
	}
}

func (e *emitter) valueBody(v *yaml.Node, indent int, nt *notes) {
	v = e.resolve(v)
	if isBlockCollection(v) {
		if p := e.props(v); p != "" {
			e.write(" " + p)
		}
		if nt != nil {
			e.eol = nt.keyEOL
			e.gap = append(e.gap, nt.keyGap...)
		}
		if e.d != nil {
			e.gap = append(e.gap, e.d.openGap[v]...)
		}
		e.newline()
		if v.Kind == yaml.MappingNode {
			e.blockMapping(v, indent+2, false)
		} else {
			e.blockSequence(v, e.dashOf(indent), false)
		}
		if nt != nil && len(nt.valueGap) > 0 {
			e.gap = append(e.gap, nt.valueGap...)
			e.flushGap()
		}
		return
	}
	if isBlockScalar(v) {
		e.write(" ")
		if p := e.props(v); p != "" {
			e.write(p + " ")
		}
		var hdr *eolComment
		var gap []string
		if nt != nil {
			hdr = nt.valueEOL
			gap = append(append(gap, nt.keyGap...), nt.valueGap...)
		}
		e.blockScalarAt(v, indent+2, hdr)
		e.gap = append(e.gap, gap...)
		e.flushGap()
		return
	}
	e.scalarIndent = indent + 2
	if e.compact {
		e.compactResolved(v, indent+2)
	} else if s := e.inlineResolved(v, 0, false, false); s != "" {
		e.write(" " + s)
	}
	if nt != nil {
		e.eol = nt.valueEOL
		if e.eol == nil {
			e.eol = nt.keyEOL
		}
		e.gap = append(append(e.gap, nt.keyGap...), nt.valueGap...)
	}
	e.newline()
}

func (e *emitter) itemBody(item *yaml.Node, dash int, nt *notes) {
	item = e.resolve(item)
	explicitValue := e.explicitValue
	e.explicitValue = false
	switch {
	case isBlockCollection(item):
		if p := e.props(item); p != "" {
			e.write(" " + p)
			e.newline()
			if item.Kind == yaml.MappingNode {
				e.blockMapping(item, dash+2, false)
			} else {
				e.blockSequence(item, dash+2, false)
			}
			return
		}
		if item.Kind == yaml.MappingNode {
			e.write(" ")
			e.blockMapping(item, dash+2, true)
		} else {
			e.pad(e.nestedDash(dash))
			e.blockSequence(item, e.nestedDash(dash), true)
		}
	case isBlockScalar(item):
		e.write(" ")
		if p := e.props(item); p != "" {
			e.write(p + " ")
		}
		var hdr *eolComment
		if nt != nil {
			hdr = nt.valueEOL
		}
		e.blockScalarAt(item, dash+2, hdr)
		if nt != nil {
			e.gap = append(e.gap, nt.valueGap...)
		}
		e.flushGap()
	default:
		e.scalarIndent = dash + 2
		if e.compact {
			e.compactItem(item, dash+2, explicitValue)
		} else if s := e.inlineResolved(item, 0, false, false); s != "" || !explicitValue {
			e.write(" " + s)
		}
		if nt != nil {
			e.eol = nt.valueEOL
			e.gap = append(e.gap, nt.valueGap...)
		}
		e.newline()
	}
}

func (e *emitter) blockSequence(s *yaml.Node, dash int, inline bool) {
	for i, item := range s.Content {
		if !(i == 0 && inline) {
			if nt := e.notesFor(entryOf(s, i)); nt != nil {
				e.writeLines(nt.preGap)
			}
			e.pad(dash)
		}
		e.write("-")
		e.itemBody(item, dash, e.notesFor(entryOf(s, i)))
	}
	e.endOf(s)
}

func (e *emitter) simpleKey(k *yaml.Node) bool {
	if isBlockCollection(k) || isBlockScalar(k) {
		return false
	}
	if e.compact {
		return e.shortKey(k)
	}
	if k.Kind == yaml.ScalarNode && analyze(e.text(k)).multiline {
		return false
	}
	s := e.inline(k, 0, true, false)
	return utf8.RuneCountInString(s) < 128 && !strings.Contains(s, "\n")
}

func (e *emitter) inline(n *yaml.Node, flow int, simpleKey, root bool) string {
	return e.inlineResolved(e.resolve(n), flow, simpleKey, root)
}

func (e *emitter) inlineResolved(n *yaml.Node, flow int, simpleKey, root bool) string {
	switch n.Kind {
	case yaml.AliasNode:
		return "*" + n.Value
	case yaml.MappingNode:
		var b strings.Builder
		if p := e.props(n); p != "" {
			b.WriteString(p + " ")
		}
		b.WriteString("{")
		for i := 0; i+1 < len(n.Content); i += 2 {
			if i > 0 {
				b.WriteString(", ")
			}
			if k := n.Content[i]; k.Kind == yaml.ScalarNode && analyze(e.text(k)).multiline {
				b.WriteString("? " + e.inline(k, flow+1, false, false) + " :")
			} else {
				b.WriteString(e.inline(k, flow+1, true, false))
				b.WriteString(":")
			}
			if v := e.inline(n.Content[i+1], flow+1, false, false); v != "" {
				b.WriteString(" " + v)
			}
		}
		b.WriteString("}")
		return b.String()
	case yaml.SequenceNode:
		var b strings.Builder
		if p := e.props(n); p != "" {
			b.WriteString(p + " ")
		}
		b.WriteString("[")
		for i, c := range n.Content {
			if i > 0 {
				b.WriteString(", ")
			}
			if c.Kind == yaml.MappingNode && len(c.Content) == 2 && e.props(c) == "" {
				b.WriteString(e.inline(c.Content[0], flow+1, true, false))
				b.WriteString(":")
				if v := e.inline(c.Content[1], flow+1, false, false); v != "" {
					b.WriteString(" " + v)
				}
				continue
			}
			b.WriteString(e.inline(c, flow+1, false, false))
		}
		b.WriteString("]")
		return b.String()
	}
	text := e.scalarText(n, flow, simpleKey, root)
	if p := e.props(n); p != "" {
		if text == "" {
			return p
		}
		return p + " " + text
	}
	return text
}

func isFresh(n *yaml.Node) bool { return n.Line == 0 }

func (e *emitter) scalarText(n *yaml.Node, flow int, simpleKey, root bool) string {
	v, style := e.scalarChoice(n, flow, simpleKey, root)
	switch style {
	case yaml.DoubleQuotedStyle:
		return doubleQuoted(v)
	case yaml.SingleQuotedStyle:
		return singleQuoted(v, e.scalarIndent)
	}
	return v
}

func (e *emitter) scalarChoice(n *yaml.Node, flow int, simpleKey, root bool) (string, yaml.Style) {
	v := e.text(n)
	style := n.Style &^ (yaml.TaggedStyle | yaml.FlowStyle)
	if n.Style&yaml.TaggedStyle != 0 && !isFresh(n) {
		if style == yaml.DoubleQuotedStyle || style == yaml.SingleQuotedStyle {
			return v, style
		}
		return v, 0
	}
	switch style {
	case yaml.DoubleQuotedStyle:
		return v, style
	case yaml.SingleQuotedStyle:
		a := analyze(v)
		if a.allowSingleQuoted && !(simpleKey && a.multiline) {
			return v, style
		}
		return v, yaml.DoubleQuotedStyle
	}
	tag := n.Tag
	if !isFresh(n) || tag == "" {
		tag = resolvePlain(v)
		if !isFresh(n) && n.Tag == tagStr && tag != tagStr && style == 0 {
			tag = tagStr
		}
	}
	switch tag {
	case tagStr:
		return v, chooseStr(v, resolvePlain(v) == tagStr, flow, simpleKey)
	case tagNull:
		if flow > 0 || root || simpleKey {
			return "null", 0
		}
		return "", 0
	case tagBool:
		return strings.ToLower(v), 0
	case tagInt:
		return strings.TrimPrefix(v, "+"), 0
	case tagFloat:
		switch strings.ToLower(strings.TrimPrefix(v, "+")) {
		case ".inf":
			return ".inf", 0
		case "-.inf":
			return "-.inf", 0
		case ".nan":
			return ".nan", 0
		}
		return strings.TrimPrefix(v, "+"), 0
	}
	return v, 0
}

func chooseStr(v string, implicit bool, flow int, simpleKey bool) yaml.Style {
	if strings.ContainsAny(v, "\u0085\u2028\u2029") {
		return yaml.DoubleQuotedStyle
	}
	a := analyze(v)
	if implicit && !(simpleKey && (a.empty || a.multiline)) && ((flow > 0 && a.allowFlowPlain) || (flow == 0 && a.allowBlockPlain)) {
		return 0
	}
	if a.allowDoubleQuoted && (strings.ContainsRune(v, '\'') || strings.ContainsRune(v, '\n')) {
		return yaml.DoubleQuotedStyle
	}
	if a.allowSingleQuoted && !(simpleKey && a.multiline) {
		return yaml.SingleQuotedStyle
	}
	return yaml.DoubleQuotedStyle
}

func singleQuoted(v string, indent int) string {
	var b strings.Builder
	b.WriteByte('\'')
	rs := []rune(v)
	for i := 0; i < len(rs); {
		r := rs[i]
		if isBreak(r) {
			j := i
			for j < len(rs) && isBreak(rs[j]) {
				j++
			}
			if r == '\n' {
				b.WriteByte('\n')
			}
			for _, br := range rs[i:j] {
				b.WriteRune(br)
			}
			b.WriteString(strings.Repeat(" ", indent))
			i = j
			continue
		}
		if r == '\'' {
			b.WriteString("''")
		} else {
			b.WriteRune(r)
		}
		i++
	}
	b.WriteByte('\'')
	return b.String()
}

var escapes = map[rune]string{
	0: "0", 0x07: "a", 0x08: "b", 0x09: "t", 0x0A: "n", 0x0B: "v", 0x0C: "f", 0x0D: "r", 0x1B: "e",
	'"': "\"", '\\': "\\", 0x85: "N", 0xA0: "_", 0x2028: "L", 0x2029: "P",
}

func doubleQuoted(v string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range v {
		plain := (r >= 0x20 && r <= 0x7E) || (r >= 0xA0 && r <= 0xD7FF) || (r >= 0xE000 && r <= 0xFFFD) || (r >= 0x10000 && r <= 0x10FFFF)
		special := r == '"' || r == '\\' || r == 0x85 || r == 0x2028 || r == 0x2029 || r == 0xFEFF
		if plain && !special {
			b.WriteRune(r)
			continue
		}
		if esc, ok := escapes[r]; ok {
			b.WriteString("\\" + esc)
		} else if r <= 0xFF {
			b.WriteString(fmt.Sprintf("\\x%02X", r))
		} else if r <= 0xFFFF {
			b.WriteString(fmt.Sprintf("\\u%04X", r))
		} else {
			b.WriteString(fmt.Sprintf("\\U%08X", r))
		}
	}
	b.WriteByte('"')
	return b.String()
}

func blockHints(text []rune) (string, string) {
	hints, indicator := "", ""
	if len(text) > 0 {
		if text[0] == ' ' || isBreak(text[0]) {
			hints = "2"
		}
		last := text[len(text)-1]
		if !isBreak(last) {
			indicator = "-"
		} else if len(text) == 1 || isBreak(text[len(text)-2]) {
			indicator = "+"
		}
	}
	return hints + indicator, indicator
}

func (e *emitter) blockScalarAt(n *yaml.Node, indent int, hdr *eolComment) {
	text := []rune(e.text(n))
	folded := n.Style&yaml.FoldedStyle != 0
	if folded && e.d != nil {
		text = insertFolds(text, e.d.folds[n])
	}
	hints, _ := blockHints([]rune(strings.ReplaceAll(string(text), "\a", "")))
	if folded {
		e.write(">" + hints)
	} else {
		e.write("|" + hints)
	}
	e.writeEOL(hdr)
	e.write("\n")
	if folded {
		e.writeFolded(text, indent)
	} else {
		e.writeLiteral(text, indent)
	}
}

func insertFolds(text []rune, folds []int) []rune {
	out := make([]rune, 0, len(text)+len(folds))
	next, last := 0, -1
	for _, p := range folds {
		if p <= last {
			continue
		}
		last = p
		if p > 0 && p+1 < len(text) && text[p] == ' ' && !unicode.IsSpace(text[p-1]) && !unicode.IsSpace(text[p+1]) {
			out = append(out, text[next:p]...)
			out = append(out, '\a')
			next = p
		}
	}
	return append(out, text[next:]...)
}

func (e *emitter) writeLiteral(text []rune, indent int) {
	breaks := true
	start := 0
	for end := 0; end <= len(text); end++ {
		var ch rune = -1
		if end < len(text) {
			ch = text[end]
		}
		if breaks {
			if ch == -1 || !isBreak(ch) {
				for _, br := range text[start:end] {
					e.write(string(br))
				}
				if ch != -1 {
					e.write(strings.Repeat(" ", indent))
				}
				start = end
			}
		} else if ch == -1 || isBreak(ch) {
			e.write(string(text[start:end]))
			if ch == -1 {
				e.write("\n")
			}
			start = end
		}
		if ch != -1 {
			breaks = isBreak(ch)
		}
	}
}

func (e *emitter) writeFolded(text []rune, indent int) {
	leadingSpace := true
	spaces, breaks := false, true
	start := 0
	for end := 0; end <= len(text); end++ {
		var ch rune = -1
		if end < len(text) {
			ch = text[end]
		}
		if breaks {
			if ch == -1 || !(isBreak(ch) || ch == '\a') {
				if !leadingSpace && ch != -1 && ch != ' ' && text[start] == '\n' {
					e.write("\n")
				}
				leadingSpace = ch == ' '
				for _, br := range text[start:end] {
					e.write(string(br))
				}
				if ch != -1 {
					e.write(strings.Repeat(" ", indent))
				}
				start = end
			}
		} else if spaces {
			if ch != ' ' {
				if e.foldedSpace(end - start) {
					e.write("\n" + strings.Repeat(" ", indent))
				} else {
					e.write(string(text[start:end]))
				}
				start = end
			}
		} else if ch == -1 || ch == ' ' || isBreak(ch) || ch == '\a' {
			e.write(string(text[start:end]))
			if ch == '\a' {
				e.write("\n" + strings.Repeat(" ", indent))
				end += 2
			}
			if ch == -1 {
				e.write("\n")
			}
			start = end
		}
		if ch != -1 {
			breaks = isBreak(ch)
			spaces = ch == ' '
		}
	}
}
