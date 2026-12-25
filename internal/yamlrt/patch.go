package yamlrt

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"slices"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

type PatchKind int

const (
	FromAnchor PatchKind = iota + 1
	SectionShape
	InlineComment
	AnchorUsed
	Unsafe
	PatchTooLarge
)

type PatchProblem struct {
	Kind   PatchKind
	Name   string
	Line   int
	Anchor string
}

func (p *PatchProblem) Error() string {
	return fmt.Sprintf("yamlrt: patch problem %d at %s on line %d", p.Kind, p.Name, p.Line)
}

type PatchOptions struct {
	Sections int
	Static   bool
	Lines    map[string][]string
	Notes    map[string][]string
	Normal   func(Map) Map
	Charge   func(hidden string) bool
	Limit    int
}

func PathKey(parts ...string) string { return strings.Join(parts, "\x00") }

const (
	maxValueDepth   = 400
	maxNumberDigits = 4300
)

type valueReader struct {
	s    *Source
	left int
	made bool
}

func ValuesOf(n *yaml.Node, limit int) (Map, bool) {
	r := &valueReader{s: &Source{hider: NewTextHider()}, left: limit, made: true}
	m, ok := r.value(n, 0).(Map)
	return m, ok && r.left >= 0
}

func (s *Source) Values(limit int) (m Map, ok bool) {
	if s.Root == nil {
		return Map{}, true
	}
	r := &valueReader{s: s, left: limit}
	v := r.value(s.Root, 0)
	if r.left < 0 {
		return nil, false
	}
	m, _ = v.(Map)
	if m == nil {
		m = Map{}
	}
	return m, true
}

func (r *valueReader) value(n *yaml.Node, depth int) any {
	if r.left--; r.left < 0 || depth > maxValueDepth {
		r.left = -1
		return nil
	}
	switch n.Kind {
	case yaml.AliasNode:
		if n.Alias == nil {
			return nil
		}
		return r.value(n.Alias, depth+1)
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			out = append(out, r.value(c, depth+1))
		}
		return out
	case yaml.MappingNode:
		return r.mapping(n, depth)
	}
	if r.made && n.Tag == tagStr {
		return n.Value
	}
	return r.s.scalar(n)
}

func isMergeKey(k *yaml.Node) bool { return k.Kind == yaml.ScalarNode && k.ShortTag() == tagMerge }

func (r *valueReader) mapping(n *yaml.Node, depth int) Map {
	out := make(Map, 0, len(n.Content)/2)
	seen := make(map[string]bool, len(n.Content)/2)
	var merges []any
	for i := 0; i+1 < len(n.Content) && r.left >= 0; i += 2 {
		k := target(n.Content[i])
		if k == nil || k.Kind != yaml.ScalarNode {
			continue
		}
		v := r.value(n.Content[i+1], depth+1)
		if isMergeKey(k) {
			if l, isList := v.([]any); isList {
				merges = append(merges, l...)
			} else {
				merges = append(merges, v)
			}
			continue
		}
		if name := r.s.hider.Show(k.Value); !seen[name] {
			seen[name] = true
			out = append(out, Item{Key: name, Value: v})
		}
	}
	for _, m := range merges {
		from, _ := m.(Map)
		for _, it := range from {
			if !seen[it.Key] {
				seen[it.Key] = true
				out = append(out, it)
			}
		}
	}
	return out
}

func (s *Source) scalar(n *yaml.Node) any {
	text := s.hider.Show(n.Value)
	tag := tagStr
	switch {
	case n.Style&yaml.TaggedStyle != 0:
		tag = n.ShortTag()
	case !quotedStyle(n):
		tag = resolvePlain(n.Value)
	}
	switch tag {
	case tagNull:
		return nil
	case tagBool:
		return strings.EqualFold(n.Value, "true")
	case tagInt:
		if v := wholeNumber(n.Value); v != nil {
			return v
		}
	case tagFloat:
		if v, ok := specialFloat(n.Value); ok {
			return v
		}
		if v, err := strconv.ParseFloat(strings.ReplaceAll(n.Value, "_", ""), 64); err == nil && !strings.ContainsAny(n.Value, "nNiIxX") {
			return v
		}
	}
	return text
}

func specialFloat(v string) (float64, bool) {
	switch strings.ToLower(strings.TrimPrefix(v, "+")) {
	case ".inf":
		return math.Inf(1), true
	case "-.inf":
		return math.Inf(-1), true
	case ".nan":
		return math.NaN(), true
	}
	return 0, false
}

func wholeNumber(v string) any {
	s := strings.ReplaceAll(v, "_", "")
	sign := ""
	if s != "" && (s[0] == '-' || s[0] == '+') {
		sign, s = strings.Trim(s[:1], "+"), s[1:]
	}
	base := 10
	if len(s) > 2 && s[0] == '0' {
		switch s[1] {
		case 'b':
			base, s = 2, s[2:]
		case 'o':
			base, s = 8, s[2:]
		case 'x':
			base, s = 16, s[2:]
		}
	}
	if len(s) > maxNumberDigits {
		return nil
	}
	n, ok := new(big.Int).SetString(sign+s, base)
	if !ok {
		return nil
	}
	if !n.IsInt64() {
		return json.Number(n.String())
	}
	return n.Int64()
}

func indexed(m Map) map[string]any {
	out := make(map[string]any, len(m))
	for _, it := range m {
		out[it.Key] = it.Value
	}
	return out
}

func SameValue(a, b any) bool {
	switch x := a.(type) {
	case Map:
		y, ok := b.(Map)
		if !ok || len(x) != len(y) {
			return false
		}
		at := indexed(y)
		for _, it := range x {
			v, has := at[it.Key]
			if !has || !SameValue(it.Value, v) {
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
			if !SameValue(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	switch y := b.(type) {
	case Map, []any:
		return false
	case float64:
		if x, ok := a.(float64); ok && math.IsNaN(x) && math.IsNaN(y) {
			return true
		}
	}
	return a == b
}

type touch struct {
	name string
	line int
	from int
	to   int
	node *yaml.Node
}

type patcher struct {
	s       *Source
	ed      *Edit
	opt     PatchOptions
	gone    []string
	added   []string
	lost    map[string]bool
	touched []touch
}

func (p *patcher) fail(kind PatchKind, name string, line int) {
	panic(&PatchProblem{Kind: kind, Name: name, Line: max(line, 1)})
}

func (s *Source) Patch(old, now Map, opt PatchOptions) (text string, problem *PatchProblem) {
	defer func() {
		if r := recover(); r != nil {
			p, ok := r.(*PatchProblem)
			if !ok {
				panic(r)
			}
			text, problem = "", p
		}
	}()
	if SameValue(old, now) {
		return s.Text(), nil
	}
	s.lean = opt.Static
	if top := s.Top(); top.Form == Flow {
		flat, ok := s.Unfold(top)
		if !ok {
			return "", &PatchProblem{Kind: InlineComment, Name: firstName(old), Line: s.Root.Line}
		}
		next, bad := ParseSource(flat, s.hider, opt.Charge)
		if bad != nil {
			return "", &PatchProblem{Kind: Unsafe, Name: firstName(old), Line: s.Root.Line}
		}
		return next.Patch(old, now, opt)
	}
	p := &patcher{s: s, ed: s.Edit(), opt: opt, lost: map[string]bool{}}
	p.top(old, now)
	text, ok := p.ed.Text()
	if !ok {
		p.blame()
	}
	return p.verified(text, now), nil
}

func firstName(m Map) string {
	if len(m) == 0 {
		return ""
	}
	return m[0].Key
}

func (p *patcher) top(old, now Map) {
	c := p.s.Top()
	switch c.Form {
	case Empty:
		if !p.s.ClearEmptyRoot(p.ed) {
			p.fail(SectionShape, firstName(now), c.Line)
		}
		var lines []string
		for _, it := range now {
			lines = append(lines, p.compose(nil, it.Key, it.Value, 0)...)
		}
		p.ed.Replace(p.s.End(), p.s.End(), lines)
	case Block:
		p.entries(c, nil, old, now)
	default:
		p.fail(SectionShape, firstName(old), c.Line)
	}
}

func under(path []string, k string) []string { return append(path[:len(path):len(path)], k) }

func (p *patcher) entries(c *Section, path []string, old, now Map) {
	was, is := indexed(old), indexed(now)
	var gone, fresh []Item
	for _, it := range old {
		if _, stays := is[it.Key]; !stays {
			gone = append(gone, it)
		}
	}
	for _, it := range now {
		if _, there := was[it.Key]; !there {
			fresh = append(fresh, it)
		}
	}
	for _, it := range gone {
		if c.Entry(it.Key) == nil {
			p.fail(FromAnchor, it.Key, p.mergeLine(c))
		}
	}
	if len(gone) == 1 && len(fresh) == 1 && len(path) >= p.opt.Sections {
		a, okA := gone[0].Value.(Map)
		b, okB := fresh[0].Value.(Map)
		_, written := p.opt.Lines[PathKey(under(path, fresh[0].Key)...)]
		if okA && okB && !written {
			p.change(c, c.Entry(gone[0].Key), path, a, b, fresh[0].Key)
			gone, fresh = nil, nil
		}
	}
	for _, it := range gone {
		p.drop(c, c.Entry(it.Key), under(path, it.Key))
	}
	for _, it := range now {
		before, there := was[it.Key]
		if !there || SameValue(before, it.Value) {
			continue
		}
		if e := c.Entry(it.Key); e != nil {
			p.change(c, e, path, before, it.Value, it.Key)
		} else {
			fresh = append(fresh, it)
		}
	}
	if len(fresh) == 0 {
		return
	}
	var lines []string
	for _, it := range fresh {
		lines = append(lines, p.compose(path, it.Key, it.Value, c.Indent)...)
	}
	end := c.Entries[len(c.Entries)-1].End
	p.ed.Replace(end, end, lines)
}

func (p *patcher) mergeLine(c *Section) int {
	for _, e := range c.Entries {
		if isMergeKey(e.Key) {
			return e.Key.Line
		}
	}
	return c.Line
}

func (p *patcher) note(name string, line, from, to int, n *yaml.Node) {
	p.touched = append(p.touched, touch{name, line, from, to, n})
}

func (p *patcher) forget(n *yaml.Node) { AnchorsIn(n, p.lost, map[string]bool{}) }

func (p *patcher) drop(c *Section, e *Entry, path []string) {
	p.note(e.Name, e.Key.Line, e.Head, e.End, e.Value)
	if inner := p.s.Inside(e); len(path) <= p.opt.Sections && inner.Form == Block {
		for _, child := range inner.Entries {
			p.drop(inner, child, under(path, child.Name))
		}
		p.ed.DropKeyLine(inner)
		return
	}
	p.gone = append(p.gone, p.s.CommentsIn(e.Head, e.End)...)
	p.forget(e.Value)
	p.ed.Replace(e.Head, e.End, nil)
}

func (p *patcher) change(c *Section, e *Entry, path []string, old, now any, name string) {
	p.note(e.Name, e.Key.Line, e.Start, e.End, e.Value)
	inner, at := p.s.Inside(e), under(path, name)
	om, okO := old.(Map)
	nm, okN := now.(Map)
	if len(at) <= p.opt.Sections {
		switch inner.Form {
		case Aliased:
			p.fail(FromAnchor, e.Name, e.Key.Line)
		case Odd:
			p.fail(SectionShape, e.Name, e.Key.Line)
		}
	}
	if okO && okN && inner.Form == Block && len(nm) > 0 && (name == e.Name || p.rename(inner, name)) {
		p.entries(inner, at, om, nm)
		return
	}
	if ol, ok := old.([]any); ok && name == e.Name {
		if nl, ok := now.([]any); ok && p.list(e, at, ol, nl) {
			return
		}
	}
	key := e.Key
	if name != e.Name {
		key = p.fresh(name)
	}
	p.replace(c, e, key, p.rebuild(e.Value, old, now))
}

func (p *patcher) rename(inner *Section, name string) bool {
	line, k := inner.Line, inner.Key
	t := p.s.hidden[line-1]
	from := k.Column - 1
	if indentOf(t) != from || from >= len(t) {
		return false
	}
	to := from + len(k.Value)
	if q := t[from]; q == '"' || q == '\'' {
		if strings.ContainsAny(k.Value, `"'\`) {
			return false
		}
		to += 2
	}
	if to > len(t) || !strings.HasPrefix(strings.TrimLeft(t[to:], " \t"), ":") {
		return false
	}
	e := &emitter{}
	p.ed.Replace(line, line+1, []string{p.s.hider.Show(t[:from] + e.inline(p.fresh(name), 0, true, false) + strings.TrimSuffix(t[to:], "\r"))})
	return true
}

func (p *patcher) replace(c *Section, e *Entry, key, value *yaml.Node) {
	lines := p.s.dumpEntry(&Entry{Key: key, Value: value}, c.Indent)
	raw := p.s.raw[e.Start-1]
	dashed := indentOf(raw) != c.Indent
	if dashed {
		lines[0] = raw[:c.Indent] + strings.TrimLeft(lines[0], " ")
	}
	var others []string
	for _, cm := range p.s.commentsBetween(e.Start, e.End) {
		if cm.Line == e.Start {
			lines[0] += p.trailing(cm)
			continue
		}
		others = append(others, strings.Repeat(" ", c.Indent)+cm.Text)
	}
	if dashed {
		lines = append(lines, others...)
	} else {
		lines = append(others, lines...)
	}
	p.ed.Replace(e.Start, p.lastLine(e), lines)
}

func (p *patcher) trailing(cm Comment) string {
	t := p.s.hidden[cm.Line-1][:cm.Col]
	return t[len(strings.TrimRight(t, " \t")):] + cm.Text
}

func (p *patcher) lastLine(e *Entry) int {
	end := e.End
	for end-1 > e.Start && p.s.blank(end-1) {
		end--
	}
	return end
}

func (s *Source) commentsBetween(from, to int) []Comment {
	i := sort.Search(len(s.Comments), func(i int) bool { return s.Comments[i].Line >= from })
	j := sort.Search(len(s.Comments), func(i int) bool { return s.Comments[i].Line >= to })
	return s.Comments[i:max(i, j)]
}

func (p *patcher) compose(path []string, name string, v any, indent int) []string {
	at := under(path, name)
	pad := strings.Repeat(" ", indent)
	var out []string
	for _, c := range p.opt.Notes[PathKey(at...)] {
		p.added = append(p.added, c)
		out = append(out, pad+c)
	}
	if lines, ok := p.opt.Lines[PathKey(at...)]; ok {
		if own, bad := ParseSnippet(strings.Join(lines, "\n")+"\n", p.s.hider, p.opt.Charge); bad == nil {
			p.added = append(p.added, own.CommentsIn(1, len(lines)+1)...)
			for _, l := range lines {
				if l != "" {
					l = pad + l
				}
				out = append(out, l)
			}
			return out
		}
	}
	key := p.fresh(name)
	if m, ok := v.(Map); ok && len(m) > 0 && len(at) <= p.opt.Sections {
		head := p.s.dumpEntry(&Entry{Key: key, Value: &yaml.Node{Kind: yaml.ScalarNode, Tag: tagNull}}, indent)
		out = append(out, strings.TrimRight(head[0], " "))
		for _, it := range m {
			out = append(out, p.compose(at, it.Key, it.Value, indent+p.s.Step())...)
		}
		return out
	}
	return append(out, p.s.dumpEntry(&Entry{Key: key, Value: p.fresh(v)}, indent)...)
}

func (p *patcher) fresh(v any) *yaml.Node {
	n, err := FromValue(v)
	if err != nil {
		p.fail(Unsafe, "", 1)
	}
	p.dress(n)
	return n
}

func (p *patcher) dress(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && n.Tag == tagStr {
		p.text(n, n.Value)
	}
	for _, c := range n.Content {
		p.dress(c)
	}
}

func (p *patcher) text(n *yaml.Node, text string) {
	a := analyze(text)
	switch {
	case a.multiline || !a.allowSingleQuoted && text != "":
		n.Style = yaml.DoubleQuotedStyle
	case n.Style == 0 && ((p.opt.Static || HasTemplate(text)) && !a.allowBlockPlain || strings.HasPrefix(text, "?") || strings.HasPrefix(text, ":")):
		n.Style = yaml.SingleQuotedStyle
		if p.opt.Static {
			n.Style = yaml.DoubleQuotedStyle
		}
	}
	n.Value = p.s.hider.Hide(text)
}

func (p *patcher) rebuild(n *yaml.Node, old, now any) *yaml.Node {
	if SameValue(old, now) {
		return n
	}
	if n.Kind == yaml.AliasNode {
		return p.fresh(now)
	}
	out := *n
	out.Content = nil
	if emptyMap, was := old.(Map); was && len(emptyMap) == 0 && len(n.Content) == 0 {
		old = nil
	}
	switch x := now.(type) {
	case Map:
		om, ok := old.(Map)
		if !ok || n.Kind != yaml.MappingNode {
			break
		}
		p.rebuildMap(n, &out, om, x)
		if len(out.Content) == 0 {
			out.Style |= yaml.FlowStyle
		}
		return &out
	case []any:
		ol, ok := old.([]any)
		if !ok || n.Kind != yaml.SequenceNode || len(ol) != len(n.Content) {
			break
		}
		head, tail := commonEnds(ol, x)
		for i, v := range x {
			switch {
			case i < head:
				out.Content = append(out.Content, n.Content[i])
			case i >= len(x)-tail:
				out.Content = append(out.Content, n.Content[len(ol)-(len(x)-i)])
			case i < len(ol)-tail:
				out.Content = append(out.Content, p.rebuild(n.Content[i], ol[i], v))
			default:
				out.Content = append(out.Content, p.fresh(v))
			}
		}
		for i := max(head, len(x)-tail); i < len(ol)-tail; i++ {
			p.forget(n.Content[i])
		}
		return &out
	case string:
		if n.Kind == yaml.ScalarNode && quotedStyle(n) && n.Style&yaml.TaggedStyle == 0 {
			out.Tag = tagStr
			if isBlockScalar(n) {
				out.Style = 0
			}
			p.text(&out, x)
			return &out
		}
	}
	next := p.fresh(now)
	p.forget(n)
	if n.Anchor != "" {
		next.Anchor = n.Anchor
		delete(p.lost, n.Anchor)
	}
	return next
}

func (p *patcher) rebuildMap(n, out *yaml.Node, old, now Map) {
	was, is := indexed(old), indexed(now)
	done := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if target(k).Kind != yaml.ScalarNode || isMergeKey(target(k)) {
			out.Content = append(out.Content, k, v)
			continue
		}
		name := p.s.hider.Show(target(k).Value)
		next, stays := is[name]
		done[name] = true
		if !stays {
			p.forget(v)
			continue
		}
		out.Content = append(out.Content, k, p.rebuild(v, was[name], next))
	}
	for _, it := range old {
		if _, stays := is[it.Key]; !stays && !done[it.Key] {
			p.fail(FromAnchor, it.Key, n.Line)
		}
	}
	for _, it := range now {
		if before, there := was[it.Key]; !done[it.Key] && !(there && SameValue(before, it.Value)) {
			out.Content = append(out.Content, p.fresh(it.Key), p.fresh(it.Value))
		}
	}
}

func commonEnds(a, b []any) (head, tail int) {
	n := min(len(a), len(b))
	for head < n && SameValue(a[head], b[head]) {
		head++
	}
	for tail < n-head && SameValue(a[len(a)-1-tail], b[len(b)-1-tail]) {
		tail++
	}
	return head, tail
}

type itemRange struct{ head, start, end int }

func (p *patcher) items(e *Entry) ([]itemRange, int, bool) {
	n := e.Value
	out := make([]itemRange, len(n.Content))
	dash := -1
	for i, item := range n.Content {
		if item.Line < 1 || item.Line > len(p.s.hidden) || item.Anchor != "" || item.Style&yaml.TaggedStyle != 0 {
			return nil, 0, false
		}
		t := p.s.hidden[item.Line-1]
		at := indentOf(t)
		if dash < 0 {
			dash = at
		}
		if at != dash || !strings.HasPrefix(t[at:], "- ") || item.Line <= e.Start || i > 0 && item.Line <= out[i-1].start || strings.HasPrefix(strings.TrimLeft(t[at+1:], " "), "- ") {
			return nil, 0, false
		}
		out[i].start = item.Line
	}
	for i := range out {
		next, low := p.lastLine(e), e.Start+1
		if i+1 < len(out) {
			next = out[i+1].start
		}
		if i > 0 {
			low = out[i-1].start + 1
		}
		out[i].end = next
		out[i].head = out[i].start
		for out[i].head-1 >= low && p.s.onlyComment(out[i].head-1) {
			if cm, _ := p.s.comment(out[i].head - 1); cm.Col != dash {
				break
			}
			out[i].head--
		}
		if i > 0 {
			out[i-1].end = out[i].head
		}
	}
	return out, dash, true
}

func (p *patcher) list(e *Entry, path []string, old, now []any) bool {
	n := e.Value
	if n.Kind != yaml.SequenceNode || !isBlockCollection(n) || len(n.Content) != len(old) || len(now) == 0 {
		return false
	}
	at, dash, ok := p.items(e)
	if !ok {
		return false
	}
	head, tail := commonEnds(old, now)
	oldEnd, newEnd := len(old)-tail, len(now)-tail
	i := head
	for ; i < min(oldEnd, newEnd); i++ {
		p.item(n.Content[i], at[i], path, old[i], now[i], dash)
	}
	for j := i; j < oldEnd; j++ {
		p.gone = append(p.gone, p.s.CommentsIn(at[j].head, at[j].end)...)
		p.forget(n.Content[j])
		p.ed.Replace(at[j].head, at[j].end, nil)
	}
	var lines []string
	for j := i; j < newEnd; j++ {
		lines = append(lines, p.itemLines(p.fresh(now[j]), dash)...)
	}
	if len(lines) > 0 {
		where := at[len(at)-1].end
		if oldEnd < len(at) {
			where = at[oldEnd].head
		}
		p.ed.Replace(where, where, lines)
	}
	return true
}

func (p *patcher) item(n *yaml.Node, at itemRange, path []string, old, now any, dash int) {
	om, okO := old.(Map)
	nm, okN := now.(Map)
	if okO && okN && isBlockCollection(n) && n.Kind == yaml.MappingNode {
		c := &Section{Node: n, Line: at.start - 1, Limit: at.end, Form: Block, item: true, byName: map[string]*Entry{}}
		for i := 0; i+1 < len(n.Content); i += 2 {
			e := &Entry{Name: p.s.hider.Show(n.Content[i].Value), Key: n.Content[i], Value: n.Content[i+1]}
			c.Entries = append(c.Entries, e)
			c.byName[e.Name] = e
		}
		if _, stays := nm.Get(c.Entries[0].Name); stays && p.s.place(c) && p.sameKeys(c, om, nm) {
			p.entries(c, path, om, nm)
			return
		}
	}
	lines := p.itemLines(p.rebuild(n, old, now), dash)
	var above []string
	for _, cm := range p.s.commentsBetween(at.start, at.end) {
		if cm.Line == at.start {
			lines[0] += p.trailing(cm)
			continue
		}
		above = append(above, strings.Repeat(" ", dash)+cm.Text)
	}
	p.ed.Replace(at.start, at.end, append(above, lines...))
}

func (p *patcher) sameKeys(c *Section, old, now Map) bool {
	is := indexed(now)
	for _, it := range old {
		if _, stays := is[it.Key]; !stays && c.Entry(it.Key) == nil {
			return false
		}
	}
	return true
}

func (p *patcher) itemLines(n *yaml.Node, dash int) []string {
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: tagSeq, Content: []*yaml.Node{n}}
	lines := strings.Split(strings.TrimSuffix(p.s.hider.Show(string(p.s.dump(seq))), "\n"), "\n")
	shift := dash - indentOf(lines[0])
	for i := range lines {
		if lines[i] != "" {
			lines[i] = reindent(lines[i], shift)
		}
	}
	return lines
}

func (p *patcher) blame() {
	uses := p.s.AliasLines()
	for _, t := range p.touched {
		defined := map[string]bool{}
		AnchorsIn(t.node, defined, map[string]bool{})
		names := make([]string, 0, len(defined))
		for n := range defined {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			for _, l := range uses[n] {
				if l < t.from || l >= t.to {
					panic(&PatchProblem{Kind: AnchorUsed, Name: t.name, Line: l, Anchor: n})
				}
			}
		}
	}
	at := touch{line: 1}
	if len(p.touched) > 0 {
		at = p.touched[len(p.touched)-1]
	}
	p.fail(Unsafe, at.name, at.line)
}

func (p *patcher) verified(text string, now Map) string {
	next := p.reparse(text)
	if next.Root == nil {
		if text != "" && text != byteOrderMark && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		end := "\n"
		if p.s.crlf {
			end = "\r\n"
		}
		text += "{}" + end
		next = p.reparse(text)
	}
	values, ok := next.Values(p.opt.Limit)
	if !ok {
		p.fail(PatchTooLarge, "", 1)
	}
	if p.opt.Normal != nil {
		values = p.opt.Normal(values)
	}
	if !SameValue(values, now) || !p.commentsKept(next) {
		p.blame()
	}
	kept := next.Anchors()
	for name := range p.s.Anchors() {
		if len(kept[name]) == 0 && !p.lost[name] {
			p.blame()
		}
	}
	return text
}

func (p *patcher) reparse(text string) *Source {
	next, bad := ParseSource(text, p.s.hider, p.opt.Charge)
	if bad != nil {
		if bad.Kind == TooLarge {
			p.fail(PatchTooLarge, "", 1)
		}
		p.blame()
	}
	next.flat = p.s.flat
	return next
}

func (p *patcher) commentsKept(next *Source) bool {
	left := p.s.CommentCount()
	for _, c := range p.gone {
		left[c]--
	}
	for _, c := range p.added {
		left[c]++
	}
	for c, n := range next.CommentCount() {
		left[c] -= n
	}
	for _, n := range left {
		if n != 0 {
			return false
		}
	}
	return true
}

func (s *Source) flatLists() bool {
	if s.flat == nil {
		flat := s.lean
		var walk func(n *yaml.Node) bool
		walk = func(n *yaml.Node) bool {
			for i, c := range n.Content {
				if n.Kind == yaml.MappingNode && i%2 == 1 && c.Kind == yaml.SequenceNode && isBlockCollection(c) {
					flat = indentOf(s.hidden[c.Content[0].Line-1]) <= n.Content[i-1].Column-1
					return true
				}
				if walk(c) {
					return true
				}
			}
			return false
		}
		if s.Root != nil {
			walk(s.Root)
		}
		s.flat = &flat
	}
	return *s.flat
}

func (s *Source) dump(n *yaml.Node) []byte { return dumpNode(n, s.flatLists()) }

func (s *Source) PathLines(path ...string) ([]string, bool) {
	if len(path) == 0 {
		return nil, false
	}
	c := s.Section(path[:len(path)-1]...)
	e := c.Entry(path[len(path)-1])
	if e == nil {
		return nil, false
	}
	return s.EntryLines(c, e, 0), true
}

func (s *Source) PathComments(path ...string) []string {
	if len(path) == 0 {
		return nil
	}
	c := s.Section(path[:len(path)-1]...)
	if e := c.Entry(path[len(path)-1]); e != nil && c.Form == Block {
		return slices.Clone(s.CommentsIn(e.Head, e.End))
	}
	return nil
}

func (s *Source) PathLine(path ...string) int {
	line := 1
	c := s.Top()
	for _, k := range path {
		e := c.Entry(k)
		if e == nil {
			break
		}
		line, c = e.Key.Line, s.Inside(e)
	}
	return line
}

func (s *Source) PathMarked(path ...string) bool {
	if len(path) == 0 {
		return false
	}
	e := s.Section(path[:len(path)-1]...).Entry(path[len(path)-1])
	return e != nil && marked(e.Value)
}

func marked(n *yaml.Node) bool {
	if n.Anchor != "" || n.Kind == yaml.AliasNode || n.Style&yaml.TaggedStyle != 0 {
		return true
	}
	return slices.ContainsFunc(n.Content, marked)
}

func DocOf(m Map) (*Doc, error) {
	root, err := FromValue(m)
	if err != nil {
		return nil, err
	}
	quoteLookalikes(root)
	d := newDoc(nil)
	d.Root = root
	return d, nil
}

func quoteLookalikes(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && n.Tag == tagStr && resolvePlain(n.Value) != tagStr {
		n.Style = yaml.DoubleQuotedStyle
	}
	for _, c := range n.Content {
		quoteLookalikes(c)
	}
}

func ParseSnippet(text string, h *TextHider, charge func(string) bool) (*Source, *Problem) {
	src, bad := ParseSource(text, h, charge)
	if bad == nil || bad.Kind != BadSyntax || bad.Name == "" {
		return src, bad
	}
	var anchors []string
	for name := range AliasNames(h.Hide(text)) {
		anchors = append(anchors, "  - &"+name+" {}")
	}
	slices.Sort(anchors)
	return ParseSourceWith(anchors, text, h, charge)
}
