package yamlrt

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

type entryKey struct {
	parent *yaml.Node
	key    string
	item   *yaml.Node
}

type eolComment struct {
	text string
	col  int
}

type notes struct {
	preGap   []string
	keyEOL   *eolComment
	keyGap   []string
	valueEOL *eolComment
	valueGap []string
}

type Doc struct {
	Root      *yaml.Node
	Templates map[string]string
	head      []string
	notes     map[entryKey]*notes
	folds     map[*yaml.Node][]int
	openGap   map[*yaml.Node][]string
	endGap    map[*yaml.Node][]string
	empty     bool
	noteLines []int
	hider     *TextHider
	compact   bool
	oddNotes  bool
}

func entryOf(parent *yaml.Node, i int) entryKey {
	if parent.Kind == yaml.MappingNode {
		return entryKey{parent: parent, key: parent.Content[i].Value}
	}
	return entryKey{parent: parent, item: parent.Content[i]}
}

func (d *Doc) note(k entryKey) *notes {
	n := d.notes[k]
	if n == nil {
		n = &notes{}
		d.notes[k] = n
	}
	return n
}

func normalizeSource(raw []byte) (string, error) {
	if !utf8.Valid(raw) {
		return "", errors.New("yaml: input is not valid UTF-8")
	}
	s := strings.TrimPrefix(string(raw), "\ufeff")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return s, nil
}

func Parse(raw []byte) (*Doc, error) {
	src, err := normalizeSource(raw)
	if err != nil {
		return nil, err
	}
	sanitized, mapping := sanitizeTemplates(src)
	return parseSource(sanitized, mapping)
}

func newDoc(mapping map[string]string) *Doc {
	return &Doc{Templates: mapping, notes: map[entryKey]*notes{}, folds: map[*yaml.Node][]int{}, openGap: map[*yaml.Node][]string{}, endGap: map[*yaml.Node][]string{}}
}

func parseSource(sanitized string, mapping map[string]string) (*Doc, error) {
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(sanitized), &root); err != nil {
		return nil, err
	}
	d := newDoc(mapping)
	if root.Kind == 0 || len(root.Content) == 0 {
		d.empty = true
		return d, nil
	}
	d.Root = root.Content[0]
	if err := checkDuplicates(d.Root); err != nil {
		return nil, err
	}
	clearEmptyFlow(d.Root)
	lines := strings.Split(sanitized, "\n")
	d.collectComments(lines)
	d.collectFolds(lines, d.Root)
	d.findOddNotes(lines)
	return d, nil
}

func clearEmptyFlow(n *yaml.Node) {
	if (n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode) && len(n.Content) == 0 {
		n.Style &^= yaml.FlowStyle
	}
	for _, c := range n.Content {
		clearEmptyFlow(c)
	}
}

func checkDuplicates(n *yaml.Node) error {
	if n.Kind == yaml.MappingNode {
		seen := map[string]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind == yaml.ScalarNode && k.Value != "<<" {
				id := k.Tag + "\x00" + k.Value
				if seen[id] {
					return fmt.Errorf("yaml: line %d: found duplicate key %q", k.Line, k.Value)
				}
				seen[id] = true
			}
		}
	}
	for _, c := range n.Content {
		if err := checkDuplicates(c); err != nil {
			return err
		}
	}
	return nil
}
