package yamlrt

import (
	"errors"

	"go.yaml.in/yaml/v3"
)

func (d *Doc) HasNotes() bool { return len(d.noteLines) > 0 || len(d.head) > 0 }

func (d *Doc) Adopt(o *Doc) {
	if o == nil || o == d {
		return
	}
	if d.notes == nil {
		d.notes = map[entryKey]*notes{}
	}
	if d.folds == nil {
		d.folds = map[*yaml.Node][]int{}
	}
	if d.openGap == nil {
		d.openGap = map[*yaml.Node][]string{}
	}
	if d.endGap == nil {
		d.endGap = map[*yaml.Node][]string{}
	}
	for k, v := range o.notes {
		if _, ok := d.notes[k]; !ok {
			d.notes[k] = v
		}
	}
	for k, v := range o.folds {
		if _, ok := d.folds[k]; !ok {
			d.folds[k] = v
		}
	}
	for k, v := range o.openGap {
		if _, ok := d.openGap[k]; !ok {
			d.openGap[k] = v
		}
	}
	for k, v := range o.endGap {
		if _, ok := d.endGap[k]; !ok {
			d.endGap[k] = v
		}
	}
}

func Merged(docs ...*Doc) *Doc {
	d := &Doc{notes: map[entryKey]*notes{}, folds: map[*yaml.Node][]int{}, openGap: map[*yaml.Node][]string{}, endGap: map[*yaml.Node][]string{}}
	for _, o := range docs {
		d.Adopt(o)
	}
	return d
}

func (d *Doc) SetNode(m *yaml.Node, key, v *yaml.Node) error {
	if m == nil || m.Kind != yaml.MappingNode || key == nil || key.Kind != yaml.ScalarNode {
		return errors.New("yamlrt: not a mapping")
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key.Value {
			m.Content[i+1] = v
			return nil
		}
	}
	k := *key
	m.Content = append(m.Content, &k, v)
	return nil
}

func NewMapping() *yaml.Node { return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"} }

func NewKey(s string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: tagStr, Value: s} }
