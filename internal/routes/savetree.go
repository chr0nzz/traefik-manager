package routes

import (
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

type tracked struct {
	f    *rawFile
	e    *editDoc
	orig map[*yaml.Node][]*yaml.Node
	seen map[*yaml.Node]bool
	home map[*yaml.Node]entryPlace
	text bool
}

type entryPlace struct {
	parent *yaml.Node
	key    string
}

type movedValue struct {
	from entryPlace
	key  string
}

func (er *editRun) track(f *rawFile) *tracked {
	t := &tracked{f: f, orig: map[*yaml.Node][]*yaml.Node{}, text: er.text}
	t.e = er.editor(f)
	if t.e.entity && f.doc.HasNotes() {
		t.home = map[*yaml.Node]entryPlace{}
	}
	root := f.doc.Root
	if root == nil || root.Kind != yaml.MappingNode {
		stop("document root")
	}
	t.annotate(f.data, root)
	return t
}

func (t *tracked) record(n *yaml.Node) {
	if _, ok := t.orig[n]; ok {
		stop("node shared in the source")
	}
	t.orig[n] = append([]*yaml.Node(nil), n.Content...)
}

func (t *tracked) annotate(d *Dict, n *yaml.Node) {
	if n.Kind != yaml.MappingNode || len(n.Content) != 2*len(d.Keys) {
		stop("tree out of step")
	}
	t.record(n)
	d.node = n
	d.keyNodes = make(map[string]*yaml.Node, len(d.Keys))
	d.src = make(map[string]*yaml.Node, len(d.Keys))
	for i, k := range d.Keys {
		kn, vn := n.Content[2*i], n.Content[2*i+1]
		if kn.Kind != yaml.ScalarNode || kn.Value != k {
			stop("key out of step")
		}
		d.keyNodes[k] = kn
		d.src[k] = vn
		if t.home != nil {
			t.home[vn] = entryPlace{n, k}
		}
		t.annotateValue(d.M[k], vn)
	}
}

func (t *tracked) annotateValue(v any, n *yaml.Node) {
	switch x := v.(type) {
	case *Dict:
		t.annotate(x, n)
	case []any:
		if n.Kind != yaml.SequenceNode || len(n.Content) != len(x) {
			stop("list out of step")
		}
		t.record(n)
		for i, e := range x {
			t.annotateValue(e, n.Content[i])
		}
	default:
		if n.Kind != yaml.ScalarNode {
			stop("scalar out of step")
		}
	}
}

func put(d *Dict, k string, v any) {
	if text, ok := v.(string); ok && d.node != nil && d.src != nil {
		if n := d.src[k]; n != nil && n.Kind == yaml.ScalarNode && keepsStyle(n) {
			if _, wasText := d.M[k].(string); wasText {
				d.Set(k, v)
				d.src[k] = &yaml.Node{Kind: yaml.ScalarNode, Tag: n.Tag, Style: n.Style, Value: text, Line: n.Line, Column: n.Column}
				return
			}
		}
	}
	d.Set(k, v)
	if d.src != nil {
		delete(d.src, k)
	}
}

func keepsStyle(n *yaml.Node) bool {
	switch n.Style &^ (yaml.TaggedStyle | yaml.FlowStyle) {
	case yaml.SingleQuotedStyle, yaml.DoubleQuotedStyle, yaml.LiteralStyle, yaml.FoldedStyle:
		return true
	}
	return false
}

func putFrom(d *Dict, k string, v any, from *Dict, fk string) {
	d.Set(k, v)
	if from == nil || from.src == nil || from.src[fk] == nil {
		if d.src != nil {
			delete(d.src, k)
		}
		return
	}
	if d.src == nil {
		d.src = map[string]*yaml.Node{}
	}
	d.src[k] = from.src[fk]
	if kn := from.keyNodes[fk]; kn != nil && k == fk {
		if d.keyNodes == nil {
			d.keyNodes = map[string]*yaml.Node{}
		}
		if _, ok := d.keyNodes[k]; !ok || !d.Has(k) {
			d.keyNodes[k] = kn
		}
	}
}

func del(d *Dict, k string) {
	if !d.Has(k) {
		stop("del of a missing key")
	}
	d.Delete(k)
	if d.src != nil {
		delete(d.src, k)
	}
	if d.keyNodes != nil {
		delete(d.keyNodes, k)
	}
}

func popKey(d *Dict, k string) {
	if d.Has(k) {
		del(d, k)
	}
}

func shallowCopy(d *Dict) *Dict {
	out := &Dict{Keys: append([]string(nil), d.Keys...), M: make(map[string]any, len(d.M))}
	for k, v := range d.M {
		out.M[k] = v
	}
	if d.src != nil {
		out.src = make(map[string]*yaml.Node, len(d.src))
		for k, v := range d.src {
			out.src[k] = v
		}
	}
	if d.keyNodes != nil {
		out.keyNodes = make(map[string]*yaml.Node, len(d.keyNodes))
		for k, v := range d.keyNodes {
			out.keyNodes[k] = v
		}
	}
	return out
}

func copyNode(n *yaml.Node) *yaml.Node {
	if n == nil {
		return nil
	}
	return &yaml.Node{Kind: n.Kind, Style: n.Style, Tag: n.Tag, Line: n.Line, Column: n.Column}
}

func deepCopyValue(v any, src *yaml.Node) (any, *yaml.Node) {
	switch x := v.(type) {
	case *Dict:
		return deepCopyDict(x), nil
	case []any:
		out := make([]any, len(x))
		var n *yaml.Node
		if src != nil {
			if src.Kind != yaml.SequenceNode || len(src.Content) != len(x) {
				stop("list out of step")
			}
			n = copyNode(src)
		}
		for i, e := range x {
			var es *yaml.Node
			if src != nil {
				es = src.Content[i]
			}
			cv, cn := deepCopyValue(e, es)
			out[i] = cv
			if n != nil {
				if cn == nil {
					cn = es
				}
				n.Content = append(n.Content, cn)
			}
		}
		return out, n
	}
	return v, src
}

func deepCopyDict(d *Dict) *Dict {
	out := &Dict{Keys: append([]string(nil), d.Keys...), M: make(map[string]any, len(d.M))}
	out.node = copyNode(d.node)
	if d.keyNodes != nil {
		out.keyNodes = make(map[string]*yaml.Node, len(d.keyNodes))
		for k, v := range d.keyNodes {
			out.keyNodes[k] = v
		}
	}
	out.src = map[string]*yaml.Node{}
	for _, k := range d.Keys {
		var s *yaml.Node
		if d.src != nil {
			s = d.src[k]
		}
		cv, cn := deepCopyValue(d.M[k], s)
		out.M[k] = cv
		if cn != nil {
			out.src[k] = cn
		}
	}
	return out
}

func sameNodes(a, b []*yaml.Node) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (t *tracked) claim(n *yaml.Node) {
	if t.seen[n] {
		stop("one collection written twice")
	}
	t.seen[n] = true
}

func (t *tracked) emit(v any, src *yaml.Node) *yaml.Node {
	switch x := v.(type) {
	case *Dict:
		return t.emitDict(x)
	case []any:
		if src != nil {
			if src.Kind != yaml.SequenceNode || len(src.Content) != len(x) {
				stop("list out of step")
			}
			t.claim(src)
			content := make([]*yaml.Node, len(x))
			for i, e := range x {
				content[i] = t.emit(e, src.Content[i])
			}
			if !sameNodes(src.Content, content) {
				src.Content = content
			}
			return src
		}
		n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, e := range x {
			n.Content = append(n.Content, t.emit(e, nil))
		}
		return n
	}
	if src != nil {
		if src.Kind != yaml.ScalarNode {
			stop("scalar out of step")
		}
		return src
	}
	switch v.(type) {
	case nil, string, bool, int64, float64:
	default:
		stop("value type")
	}
	n, err := yamlrt.FromValue(v)
	if err != nil {
		stop("value node")
	}
	return n
}

func (t *tracked) emitDict(d *Dict) *yaml.Node {
	n := d.node
	if n != nil {
		t.claim(n)
	} else {
		n = yamlrt.NewMapping()
	}
	content := make([]*yaml.Node, 0, 2*len(d.Keys))
	for _, k := range d.Keys {
		var kn, vs *yaml.Node
		if d.keyNodes != nil {
			kn = d.keyNodes[k]
		}
		if kn == nil {
			kn = yamlrt.NewKey(k)
		}
		if d.src != nil {
			vs = d.src[k]
		}
		content = append(content, kn, t.emit(d.M[k], vs))
	}
	moved := t.replacedValues(n, content)
	if !sameNodes(n.Content, content) {
		n.Content = content
	}
	for _, m := range moved {
		t.f.doc.TakeNotes(m.from.parent, m.from.key, n, m.key)
	}
	return n
}

func (t *tracked) replacedValues(n *yaml.Node, content []*yaml.Node) (moved []movedValue) {
	if t.home == nil {
		return nil
	}
	orig := t.orig[n]
	was := make(map[string]*yaml.Node, len(orig)/2)
	for i := 0; i+1 < len(orig); i += 2 {
		was[orig[i].Value] = orig[i+1]
	}
	for i := 0; i+1 < len(content); i += 2 {
		key, v := content[i].Value, content[i+1]
		if old := was[key]; old != nil {
			t.f.doc.CarryNotes(n, key, old, v)
		}
		if at, known := t.home[v]; known && at != (entryPlace{n, key}) {
			moved = append(moved, movedValue{at, key})
		}
	}
	return moved
}

func (t *tracked) changed(n *yaml.Node) bool {
	orig, ok := t.orig[n]
	if !ok {
		return true
	}
	if !sameNodes(orig, n.Content) {
		return true
	}
	for _, c := range n.Content {
		if c.Kind == yaml.MappingNode || c.Kind == yaml.SequenceNode {
			if t.changed(c) {
				return true
			}
		}
	}
	return false
}

func (t *tracked) finish() {
	if t.text {
		return
	}
	t.seen = map[*yaml.Node]bool{}
	root := t.f.doc.Root
	before := map[string]*yaml.Node{}
	for i, orig := 0, t.orig[root]; i+1 < len(orig); i += 2 {
		before[orig[i].Value] = orig[i+1]
	}
	if t.emitDict(t.f.data) != root {
		stop("root replaced")
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		k := root.Content[i].Value
		v := root.Content[i+1]
		was, ok := before[k]
		switch {
		case !ok:
			t.e.appended = true
			t.e.dirty[k] = true
		case was != v:
			t.e.dirty[k] = true
		case (v.Kind == yaml.MappingNode || v.Kind == yaml.SequenceNode) && t.changed(v):
			t.e.dirty[k] = true
		}
	}
	for k := range before {
		if !t.f.data.Has(k) {
			t.e.dirty[k] = true
		}
	}
}
