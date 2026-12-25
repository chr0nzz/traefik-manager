package yamlrt

import (
	"sort"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

type point struct {
	line     int
	entry    entryKey
	keyPoint bool
	block    bool
	flowVal  bool
	host     *entryKey
}

func isBlockCollection(n *yaml.Node) bool {
	return (n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode) && n.Style&yaml.FlowStyle == 0 && len(n.Content) > 0
}

func walkPoints(n *yaml.Node, out *[]point) {
	switch n.Kind {
	case yaml.MappingNode:
		if !isBlockCollection(n) {
			return
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			e := entryOf(n, i)
			*out = append(*out, point{line: k.Line, entry: e, keyPoint: true, block: isBlockCollection(v)})
			if isBlockCollection(v) {
				walkPoints(v, out)
			} else {
				fv := v.Kind == yaml.MappingNode || v.Kind == yaml.SequenceNode || isEmptyNull(v)
				*out = append(*out, point{line: v.Line, entry: e, flowVal: fv})
				flowPoints(v, e, fv, out)
			}
		}
	case yaml.SequenceNode:
		if !isBlockCollection(n) {
			return
		}
		for i, item := range n.Content {
			e := entryOf(n, i)
			if isBlockCollection(item) {
				start := len(*out)
				walkPoints(item, out)
				if start < len(*out) {
					host := e
					(*out)[start].host = &host
				}
				continue
			}
			fv := item.Kind == yaml.MappingNode || item.Kind == yaml.SequenceNode || isEmptyNull(item)
			*out = append(*out, point{line: item.Line, entry: e, flowVal: fv})
			flowPoints(item, e, fv, out)
		}
	}
}

func flowPoints(n *yaml.Node, e entryKey, fv bool, out *[]point) {
	for _, c := range n.Content {
		*out = append(*out, point{line: c.Line, entry: e, flowVal: fv})
		flowPoints(c, e, fv, out)
	}
}

func lineComments(n *yaml.Node, out map[int][]string) {
	if n == nil {
		return
	}
	if n.LineComment != "" {
		out[n.Line] = append(out[n.Line], n.LineComment)
	}
	for _, c := range n.Content {
		lineComments(c, out)
	}
}

func indentOf(s string) int {
	return len(s) - len(strings.TrimLeft(s, " "))
}

func blockScalarEnd(lines []string, header int, parentIndent int) int {
	end := header
	blockIndent := -1
	for i := header; i < len(lines); i++ {
		l := lines[i]
		if strings.TrimSpace(l) == "" {
			continue
		}
		ind := indentOf(l)
		if blockIndent < 0 {
			if ind <= parentIndent {
				break
			}
			blockIndent = ind
		}
		if ind < blockIndent {
			break
		}
		end = i + 1
	}
	return end
}

func headerIndent(lines []string, line int) int {
	if line < 1 || line > len(lines) {
		return 0
	}
	return indentOf(lines[line-1])
}

func quotedEnd(lines []string, cols *lineCols, line, col int, q byte) int {
	l := line - 1
	c := col
	if l < 0 || l >= len(lines) {
		return line
	}
	first := true
	for l < len(lines) {
		s := lines[l]
		i := 0
		if first {
			i = cols.byteAt(l, c-1) + 1
			first = false
		}
		for i < len(s) {
			ch := s[i]
			if q == '"' && ch == '\\' {
				i += 2
				continue
			}
			if ch == q {
				if q == '\'' && i+1 < len(s) && s[i+1] == '\'' {
					i += 2
					continue
				}
				return l + 1
			}
			i++
		}
		l++
	}
	return len(lines)
}

type lineCols struct {
	lines []string
	offs  map[int][]int
}

func newLineCols(lines []string) *lineCols {
	return &lineCols{lines: lines, offs: map[int][]int{}}
}

func (c *lineCols) byteAt(l, runeCol int) int {
	s := c.lines[l]
	if runeCol <= 0 {
		return 0
	}
	offs, ok := c.offs[l]
	if !ok {
		for i := 0; i < len(s); i++ {
			if s[i] >= utf8.RuneSelf {
				offs = make([]int, 0, utf8.RuneCountInString(s))
				for j := range s {
					offs = append(offs, j)
				}
				break
			}
		}
		c.offs[l] = offs
	}
	if offs == nil {
		return min(runeCol, len(s))
	}
	if runeCol >= len(offs) {
		return len(s)
	}
	return offs[runeCol]
}

func markScalarLines(n *yaml.Node, lines []string, cols *lineCols, covered map[int]bool) {
	if n == nil {
		return
	}
	if n.Kind == yaml.ScalarNode {
		end := n.Line
		switch {
		case n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0:
			end = blockScalarEnd(lines, n.Line, headerIndent(lines, n.Line))
			if strings.HasSuffix(n.Value, "\n\n") {
				for end < len(lines) && strings.TrimSpace(lines[end]) == "" {
					end++
				}
			}
		case n.Style&yaml.DoubleQuotedStyle != 0:
			end = quotedEnd(lines, cols, n.Line, n.Column, '"')
		case n.Style&yaml.SingleQuotedStyle != 0:
			end = quotedEnd(lines, cols, n.Line, n.Column, '\'')
		}
		for l := n.Line + 1; l <= end; l++ {
			covered[l] = true
		}
	}
	for _, c := range n.Content {
		markScalarLines(c, lines, cols, covered)
	}
}

func isGapLine(s string) bool {
	t := strings.TrimSpace(s)
	return t == "" || strings.HasPrefix(t, "#")
}

func gapText(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return strings.TrimRight(s, " \t")
}

func (d *Doc) collectComments(lines []string) {
	values := valueIndex{}
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	parents := map[*yaml.Node]*yaml.Node{}
	var walkParents func(n *yaml.Node)
	walkParents = func(n *yaml.Node) {
		for _, c := range n.Content {
			parents[c] = n
			walkParents(c)
		}
	}
	walkParents(d.Root)
	var pts []point
	if isBlockCollection(d.Root) {
		walkPoints(d.Root, &pts)
	}
	covered := map[int]bool{}
	markScalarLines(d.Root, lines, newLineCols(lines), covered)
	eols := map[int][]string{}
	lineComments(d.Root, eols)
	sort.SliceStable(pts, func(i, j int) bool { return pts[i].line < pts[j].line })
	owner := func(line int) (point, bool) {
		i := sort.Search(len(pts), func(i int) bool { return pts[i].line > line })
		if i == 0 {
			return point{}, false
		}
		return pts[i-1], true
	}
	hasEOL := map[int]bool{}
	attach := func(line int, gap []string) {
		p, ok := owner(line)
		if !ok {
			d.head = append(d.head, gap...)
			return
		}
		if p.flowVal && !hasEOL[line] {
			i := sort.Search(len(pts), func(i int) bool { return pts[i].line > line })
			anc := map[*yaml.Node]bool{}
			var next *entryKey
			if i < len(pts) {
				nk := pts[i].entry
				if pts[i].host != nil {
					nk = *pts[i].host
				}
				next = &nk
				for c := nk.parent; c != nil; c = parents[c] {
					anc[c] = true
				}
			}
			for c := p.entry.parent; c != nil && !anc[c]; c = parents[c] {
				if c.Kind == yaml.SequenceNode {
					d.endGap[c] = append(d.endGap[c], gap...)
					return
				}
			}
			if next != nil {
				n := d.note(*next)
				n.preGap = append(n.preGap, gap...)
				return
			}
		}
		n := d.note(p.entry)
		if p.keyPoint && p.block && hasEOL[line] {
			n.keyGap = append(n.keyGap, gap...)
		} else if p.keyPoint && p.block {
			v := values.of(p.entry.parent, p.entry.key)
			d.openGap[v] = append(d.openGap[v], gap...)
		} else {
			n.valueGap = append(n.valueGap, gap...)
		}
	}
	lastContent := 0
	var run []string
	first := len(lines) > 0 && strings.TrimSpace(lines[0]) == ""
	for i, s := range lines {
		ln := i + 1
		if !covered[ln] && isGapLine(s) {
			d.noteLines = append(d.noteLines, ln)
			run = append(run, gapText(s))
			continue
		}
		if lastContent == 0 && first && len(run) > 0 {
			run = run[1:]
		}
		if lastContent == 0 && strings.HasPrefix(s, "---") {
			run = nil
		}
		if len(run) > 0 {
			attach(lastContent, run)
			run = nil
		}
		lastContent = ln
		if covered[ln] {
			continue
		}
		for _, c := range eols[ln] {
			idx := strings.LastIndex(s, c)
			if idx < 0 {
				continue
			}
			p, ok := owner(ln)
			if !ok {
				continue
			}
			ec := &eolComment{text: strings.TrimRight(s[idx:], " \t"), col: utf8.RuneCountInString(s[:idx])}
			hasEOL[ln] = true
			d.noteLines = append(d.noteLines, ln)
			n := d.note(p.entry)
			if p.keyPoint && p.block {
				n.keyEOL = ec
			} else {
				n.valueEOL = ec
			}
			break
		}
	}
	if len(run) > 0 {
		attach(lastContent, run)
	}
}

func (d *Doc) collectFolds(lines []string, n *yaml.Node) {
	if n == nil {
		return
	}
	if n.Kind == yaml.ScalarNode && n.Style&yaml.FoldedStyle != 0 {
		if pos, ok := foldPositions(lines, n); ok && len(pos) > 0 {
			d.folds[n] = pos
		}
	}
	for _, c := range n.Content {
		d.collectFolds(lines, c)
	}
}

func foldPositions(lines []string, n *yaml.Node) ([]int, bool) {
	end := blockScalarEnd(lines, n.Line, headerIndent(lines, n.Line))
	var body []string
	for l := n.Line + 1; l <= end; l++ {
		body = append(body, lines[l-1])
	}
	indent := -1
	for _, l := range body {
		if strings.TrimSpace(l) != "" {
			indent = indentOf(l)
			break
		}
	}
	if indent < 0 {
		return nil, false
	}
	var out []rune
	var pos []int
	prevNonSpace := false
	breaks := 0
	started := false
	for _, l := range body {
		if strings.TrimSpace(l) == "" {
			if started {
				breaks++
			}
			continue
		}
		text := l[min(indent, len(l)):]
		leading := text != "" && text[0] != ' ' && text[0] != '\t'
		if started {
			if prevNonSpace && leading && breaks == 0 {
				pos = append(pos, len(out))
				out = append(out, ' ')
			} else {
				if !(prevNonSpace && leading) {
					out = append(out, '\n')
				}
				for i := 0; i < breaks; i++ {
					out = append(out, '\n')
				}
			}
		}
		out = append(out, []rune(text)...)
		prevNonSpace = leading
		breaks = 0
		started = true
	}
	value := strings.TrimRight(n.Value, "\n")
	if string(out) != value {
		return nil, false
	}
	return pos, true
}

type valueIndex map[*yaml.Node]map[string]*yaml.Node

func (x valueIndex) of(m *yaml.Node, key string) *yaml.Node {
	idx, ok := x[m]
	if !ok {
		idx = make(map[string]*yaml.Node, len(m.Content)/2)
		for i := 0; i+1 < len(m.Content); i += 2 {
			if _, seen := idx[m.Content[i].Value]; !seen {
				idx[m.Content[i].Value] = m.Content[i+1]
			}
		}
		x[m] = idx
	}
	return idx[key]
}

func indexOfKey(m *yaml.Node, key string) int {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return i
		}
	}
	return -1
}

func isEmptyNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Value == "" && n.Style == 0 && n.Tag == tagNull
}
