package yamlrt

import (
	"errors"

	"go.yaml.in/yaml/v3"
)

func Lookup(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func (d *Doc) Path(keys ...string) *yaml.Node {
	n := d.Root
	for _, k := range keys {
		n = Lookup(n, k)
		if n == nil {
			return nil
		}
	}
	return n
}

func (d *Doc) Set(m *yaml.Node, key string, v any) error {
	if m == nil || m.Kind != yaml.MappingNode {
		return errors.New("yamlrt: not a mapping")
	}
	n, err := FromValue(v)
	if err != nil {
		return err
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			old := m.Content[i+1]
			if _, isStr := v.(string); isStr && old.Kind == yaml.ScalarNode {
				if st := old.Style &^ (yaml.TaggedStyle | yaml.FlowStyle); st != 0 {
					n.Style = st
				}
			}
			if gap := d.openGap[old]; len(gap) > 0 && n != old && old.Kind == yaml.SequenceNode && n.Kind == yaml.SequenceNode {
				d.openGap[n] = gap
			}
			m.Content[i+1] = n
			return nil
		}
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: tagStr, Value: key}, n)
	return nil
}

func (d *Doc) Replace(m *yaml.Node, key string, v *yaml.Node) bool {
	i := indexOfKey(m, key)
	if m == nil || m.Kind != yaml.MappingNode || i < 0 {
		return false
	}
	d.CarryNotes(m, key, m.Content[i+1], v)
	m.Content[i+1] = v
	return true
}

func (d *Doc) CarryNotes(m *yaml.Node, key string, old, v *yaml.Node) {
	if old == v || !isBlockCollection(v) {
		return
	}
	if gap := d.openGap[old]; len(gap) > 0 {
		d.openGap[v] = gap
	}
	if n := d.notes[entryKey{parent: m, key: key}]; n != nil && !isBlockCollection(old) {
		if n.keyEOL == nil {
			n.keyEOL = n.valueEOL
		}
		n.keyGap, n.valueEOL, n.valueGap = append(n.keyGap, n.valueGap...), nil, nil
	}
}

func (d *Doc) TakeNotes(from *yaml.Node, key string, to *yaml.Node, name string) {
	v, n := Lookup(to, name), d.notes[entryKey{parent: from, key: key}]
	if v == nil || n == nil || v.Kind != yaml.MappingNode && v.Kind != yaml.SequenceNode {
		return
	}
	next := d.note(entryKey{parent: to, key: name})
	if isBlockCollection(v) {
		next.keyEOL, next.keyGap = n.keyEOL, n.keyGap
	} else {
		next.valueEOL, next.valueGap = n.valueEOL, n.valueGap
	}
}

func (d *Doc) Delete(m *yaml.Node, key string) bool {
	if m == nil || m.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return true
		}
	}
	return false
}

func (d *Doc) Append(s *yaml.Node, v any) error {
	if s == nil || s.Kind != yaml.SequenceNode {
		return errors.New("yamlrt: not a sequence")
	}
	n, err := FromValue(v)
	if err != nil {
		return err
	}
	s.Content = append(s.Content, n)
	return nil
}

func (d *Doc) RemoveAt(s *yaml.Node, i int) bool {
	if s == nil || s.Kind != yaml.SequenceNode || i < 0 || i >= len(s.Content) {
		return false
	}
	delete(d.notes, entryKey{parent: s, item: s.Content[i]})
	s.Content = append(s.Content[:i], s.Content[i+1:]...)
	return true
}
