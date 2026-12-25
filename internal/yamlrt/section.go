package yamlrt

import (
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

type SectionForm int

const (
	Missing SectionForm = iota
	Empty
	Block
	Flow
	Aliased
	Odd
)

type Entry struct {
	Name       string
	Key, Value *yaml.Node
	Head       int
	Start      int
	End        int
}

type Section struct {
	Form    SectionForm
	Line    int
	Limit   int
	Indent  int
	Key     *yaml.Node
	Node    *yaml.Node
	Entries []*Entry
	byName  map[string]*Entry
	item    bool
}

func (c *Section) Entry(name string) *Entry {
	if c == nil {
		return nil
	}
	return c.byName[name]
}

func (s *Source) Top() *Section {
	return s.section(nil, s.Root, 0, s.end)
}

func (s *Source) Inside(e *Entry) *Section {
	if e == nil {
		return &Section{Form: Missing}
	}
	return s.section(e.Key, e.Value, e.Key.Line, e.End)
}

func (s *Source) Section(keys ...string) *Section {
	c := s.Top()
	for _, k := range keys {
		c = s.Inside(c.Entry(k))
	}
	return c
}

func (s *Source) section(key, n *yaml.Node, line, limit int) *Section {
	c := &Section{Key: key, Node: n, Line: line, Limit: limit, byName: map[string]*Entry{}}
	switch {
	case n == nil:
		c.Form = Empty
		return c
	case n.Kind == yaml.AliasNode:
		c.Form = Aliased
		return c
	case n.Style&yaml.TaggedStyle != 0 && len(n.Content) == 0:
		c.Form = Odd
		return c
	case n.Kind == yaml.ScalarNode && n.Tag == tagNull && n.Anchor == "":
		c.Form = Empty
		return c
	case n.Kind != yaml.MappingNode:
		c.Form = Odd
		return c
	case len(n.Content) == 0 && n.Anchor == "":
		c.Form = Empty
		return c
	case n.Style&yaml.FlowStyle != 0:
		c.Form = Flow
	default:
		c.Form = Block
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		e := &Entry{Name: s.hider.Show(n.Content[i].Value), Key: n.Content[i], Value: n.Content[i+1]}
		c.Entries = append(c.Entries, e)
		if n.Content[i].Kind == yaml.ScalarNode {
			c.byName[e.Name] = e
		}
	}
	if c.Form == Flow {
		for _, e := range c.Entries {
			e.Head, e.Start, e.End = e.Key.Line, e.Key.Line, limit
		}
	} else if !s.place(c) {
		c.Form = Odd
	}
	return c
}

func (s *Source) place(c *Section) bool {
	if len(c.Entries) == 0 {
		return false
	}
	c.Indent = c.Entries[0].Key.Column - 1
	prev := c.Line + 1
	for i, e := range c.Entries {
		k := e.Key
		if k.Kind != yaml.ScalarNode || k.Anchor != "" || k.Style&yaml.TaggedStyle != 0 || k.Line < prev || k.Line >= c.Limit {
			return false
		}
		if at := headerIndent(s.hidden, k.Line); at != c.Indent && !(c.item && i == 0) || k.Column-1 != c.Indent {
			return false
		}
		next := c.Limit
		if i+1 < len(c.Entries) {
			next = c.Entries[i+1].Key.Line
		}
		e.Start = k.Line
		e.End = next
		for e.End-1 > e.Start && s.gap(e.End-1) {
			e.End--
		}
		for l := e.End; l < next; l++ {
			if s.blank(l) {
				continue
			}
			if cm, _ := s.comment(l); cm.Col <= c.Indent {
				break
			}
			e.End = l + 1
		}
		e.Head = e.Start
		for e.Head-1 >= prev && s.onlyComment(e.Head-1) {
			if cm, _ := s.comment(e.Head - 1); cm.Col != c.Indent {
				break
			}
			e.Head--
		}
		prev = e.End
	}
	return true
}

func (s *Source) KeyComment(c *Section) (Comment, bool) {
	if c.Line == 0 {
		return Comment{}, false
	}
	return s.comment(c.Line)
}

func (s *Source) InlineComments(c *Section) bool {
	return len(s.CommentsIn(max(c.Line, 1), c.Limit)) > 0
}

func reindent(l string, shift int) string {
	if shift >= 0 {
		return strings.Repeat(" ", shift) + l
	}
	n := min(-shift, indentOf(l))
	return l[n:]
}

func (s *Source) EntryLines(c *Section, e *Entry, indent int) []string {
	if c.Form != Block {
		return s.dumpEntry(e, indent)
	}
	out := make([]string, 0, e.End-e.Head)
	for l := e.Head; l < e.End; l++ {
		t := strings.TrimSuffix(s.raw[l-1], "\r")
		if s.blank(l) {
			t = ""
		} else {
			t = reindent(t, indent-c.Indent)
		}
		out = append(out, t)
	}
	return out
}

func (s *Source) dumpEntry(e *Entry, indent int) []string {
	m := NewMapping()
	key := *e.Key
	key.HeadComment, key.LineComment, key.FootComment = "", "", ""
	m.Content = []*yaml.Node{&key, e.Value}
	text := s.hider.Show(string(s.dump(m)))
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i := range lines {
		if lines[i] != "" {
			lines[i] = reindent(lines[i], indent)
		}
	}
	return lines
}

func (s *Source) step() int {
	if s.Root == nil || s.Root.Kind != yaml.MappingNode {
		return 2
	}
	for _, e := range s.Top().Entries {
		if e.Value.Kind == yaml.MappingNode && isBlockCollection(e.Value) {
			if d := e.Value.Content[0].Column - e.Key.Column; d > 0 {
				return d
			}
		}
	}
	return 2
}

type change struct {
	from, to int
	lines    []string
	seq      int
}

type Edit struct {
	s       *Source
	changes []change
}

func (s *Source) Edit() *Edit { return &Edit{s: s} }

func (e *Edit) Replace(from, to int, lines []string) {
	e.changes = append(e.changes, change{from, to, lines, len(e.changes)})
}

func (e *Edit) Changed() bool { return len(e.changes) > 0 }

func (e *Edit) Text() (string, bool) {
	s := e.s
	sort.SliceStable(e.changes, func(i, j int) bool {
		a, b := e.changes[i], e.changes[j]
		if a.from != b.from {
			return a.from < b.from
		}
		if (a.to == a.from) != (b.to == b.from) {
			return a.to == a.from
		}
		return a.seq < b.seq
	})
	out := make([]string, 0, len(s.raw)+16)
	at, final := 1, s.final || len(s.raw) == 0
	copyTo := func(line int) {
		for ; at < line; at++ {
			out = append(out, s.raw[at-1])
		}
	}
	for _, c := range e.changes {
		if c.from < at || c.to < c.from || c.to > len(s.raw)+1 {
			return "", false
		}
		copyTo(c.from)
		if len(c.lines) > 0 && c.from == len(s.raw)+1 && !final {
			final = true
			if s.crlf && len(out) > 0 && !strings.HasSuffix(out[len(out)-1], "\r") {
				out[len(out)-1] += "\r"
			}
		}
		for _, l := range c.lines {
			if s.crlf {
				l += "\r"
			}
			out = append(out, l)
		}
		at = c.to
	}
	copyTo(len(s.raw) + 1)
	if n := len(out); !final && n > 0 {
		out[n-1] = strings.TrimSuffix(out[n-1], "\r")
	}
	return s.join(out, final && len(out) > 0), true
}

func (s *Source) bareKeyLine(c *Section) (string, bool) {
	t := s.hidden[c.Line-1]
	i := c.Key.Column - 1
	if indentOf(t) != i || i >= len(t) {
		return "", false
	}
	j := i + len(c.Key.Value)
	if t[i] == '"' || t[i] == '\'' {
		j += 2
	}
	if j > len(t) {
		return "", false
	}
	colon := j + strings.IndexByte(t[j:], ':')
	if colon < j || strings.TrimSpace(t[j:colon]) != "" {
		return "", false
	}
	line := t[:colon+1]
	if cm, ok := s.comment(c.Line); ok {
		line += " " + cm.Text
	}
	return line, true
}

func (e *Edit) OpenSection(c *Section) bool {
	s := e.s
	if c.Form != Empty || c.Line == 0 {
		return false
	}
	if c.Node.Kind != yaml.ScalarNode || c.Node.Value != "" {
		if c.Node.Line != c.Line {
			return false
		}
	}
	for l := c.Line + 1; l < c.Limit; l++ {
		if !s.gap(l) {
			return false
		}
	}
	line, ok := s.bareKeyLine(c)
	if !ok {
		return false
	}
	if line != strings.TrimRight(strings.TrimSuffix(s.hidden[c.Line-1], "\r"), " \t") {
		e.Replace(c.Line, c.Line+1, []string{s.hider.Show(line)})
	}
	return true
}

func (e *Edit) DropKeyLine(c *Section) {
	var keep []string
	if cm, ok := e.s.comment(c.Line); ok {
		keep = []string{strings.Repeat(" ", c.Key.Column-1) + cm.Text}
	}
	e.Replace(c.Line, c.Line+1, keep)
}

func (s *Source) ClearEmptyRoot(e *Edit) bool {
	if s.Root == nil {
		return true
	}
	l := s.Root.Line
	text := strings.TrimSuffix(s.hidden[l-1], "\r")
	var keep []string
	if cm, ok := s.comment(l); ok {
		text, keep = text[:cm.Col], []string{cm.Text}
	}
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "{") || !strings.HasSuffix(text, "}") || strings.TrimSpace(text[1:len(text)-1]) != "" {
		return false
	}
	e.Replace(l, l+1, keep)
	return true
}

func (s *Source) End() int { return s.end }

func (s *Source) Step() int { return s.step() }

func (s *Source) Unfold(c *Section) (string, bool) {
	if c.Form != Flow || s.InlineComments(c) || c.Node.Anchor != "" || c.Node.Style&yaml.TaggedStyle != 0 {
		return "", false
	}
	m := *c.Node
	m.Style &^= yaml.FlowStyle
	var lines []string
	from, to := c.Line, c.Limit
	if c.Key == nil {
		from = s.Root.Line
		if strings.HasPrefix(s.hidden[from-1], "---") {
			return "", false
		}
		lines = strings.Split(strings.TrimSuffix(s.hider.Show(string(s.dump(&m))), "\n"), "\n")
	} else {
		if headerIndent(s.hidden, c.Line) != c.Key.Column-1 {
			return "", false
		}
		lines = s.dumpEntry(&Entry{Key: c.Key, Value: &m}, c.Key.Column-1)
	}
	for to-1 > from && s.gap(to-1) {
		to--
	}
	e := s.Edit()
	e.Replace(from, to, lines)
	return e.Text()
}

func (s *Source) Anchors() map[string][]*yaml.Node {
	out := map[string][]*yaml.Node{}
	var walk func(n *yaml.Node)
	walk = func(n *yaml.Node) {
		if n == nil {
			return
		}
		if n.Anchor != "" && n.Kind != yaml.AliasNode {
			out[n.Anchor] = append(out[n.Anchor], n)
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(s.Root)
	return out
}

func AnchorsIn(n *yaml.Node, defined, used map[string]bool) {
	if n == nil {
		return
	}
	if n.Kind == yaml.AliasNode {
		used[n.Value] = true
		return
	}
	if n.Anchor != "" {
		defined[n.Anchor] = true
	}
	for _, c := range n.Content {
		AnchorsIn(c, defined, used)
	}
}

func (s *Source) AliasLines() map[string][]int {
	out := map[string][]int{}
	var walk func(n *yaml.Node)
	walk = func(n *yaml.Node) {
		if n == nil {
			return
		}
		if n.Kind == yaml.AliasNode {
			out[n.Value] = append(out[n.Value], n.Line)
			return
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(s.Root)
	return out
}
