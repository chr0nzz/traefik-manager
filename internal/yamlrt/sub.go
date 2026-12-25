package yamlrt

import (
	"sort"

	"go.yaml.in/yaml/v3"
)

func ResolvePlain(v string) string { return resolvePlain(v) }

func (d *Doc) NotesIn(from, to int) bool {
	i := sort.SearchInts(d.noteLines, from)
	return i < len(d.noteLines) && (to <= 0 || d.noteLines[i] < to)
}

func (d *Doc) Dump(n *yaml.Node) []byte {
	sub := &Doc{Root: n, notes: d.notes, folds: d.folds, openGap: d.openGap, endGap: d.endGap}
	e := &emitter{d: sub, aliased: map[string]bool{}}
	collectAliases(n, e.aliased)
	e.emitRoot(n)
	return []byte(e.buf.String())
}
