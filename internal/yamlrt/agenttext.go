package yamlrt

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const agentTokenPrefix = "__TM_TPL_"

type TextHider struct {
	prefix string
	off    bool
}

func NoTemplates() *TextHider { return &TextHider{off: true} }

func NewTextHider() *TextHider {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return &TextHider{prefix: agentTokenPrefix + hex.EncodeToString(b[:]) + "_"}
}

func nextTemplate(s string, pos int) (int, int) {
	for {
		i := strings.Index(s[pos:], "{{")
		if i < 0 {
			return -1, -1
		}
		start := pos + i
		j := strings.IndexByte(s[start+2:], '}')
		if j < 0 {
			return -1, -1
		}
		end := start + 2 + j
		if strings.HasPrefix(s[end+1:], "}") {
			return start, end + 2
		}
		pos = end + 1
	}
}

func HasTemplate(s string) bool {
	start, _ := nextTemplate(s, 0)
	return start >= 0
}

func (h *TextHider) Hide(s string) string {
	if h.off {
		return s
	}
	tplStart, tplEnd := nextTemplate(s, 0)
	lit := strings.Index(s, agentTokenPrefix)
	if tplStart < 0 && lit < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 64)
	pos := 0
	for tplStart >= 0 || lit >= 0 {
		start, end := lit, lit+len(agentTokenPrefix)
		if tplStart >= 0 && (lit < 0 || tplStart < lit) {
			start, end = tplStart, tplEnd
		}
		b.WriteString(s[pos:start])
		b.WriteString(h.prefix)
		b.WriteString(hex.EncodeToString([]byte(s[start:end])))
		b.WriteString("__")
		pos = end
		if tplStart >= 0 && tplStart < pos {
			tplStart, tplEnd = nextTemplate(s, pos)
		}
		if lit >= 0 && lit < pos {
			if i := strings.Index(s[pos:], agentTokenPrefix); i >= 0 {
				lit = pos + i
			} else {
				lit = -1
			}
		}
	}
	b.WriteString(s[pos:])
	return b.String()
}

func isTemplate(s string) bool {
	return len(s) >= 4 && strings.HasPrefix(s, "{{") && strings.HasSuffix(s, "}}") && !strings.Contains(s[2:len(s)-2], "}")
}

func (h *TextHider) Show(s string) string {
	if h.off {
		return s
	}
	i := strings.Index(s, h.prefix)
	if i < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i >= 0 {
		b.WriteString(s[:i])
		body := s[i+len(h.prefix):]
		n := 0
		for n < len(body) && (body[n] >= '0' && body[n] <= '9' || body[n] >= 'a' && body[n] <= 'f') {
			n++
		}
		raw, err := hex.DecodeString(body[:n])
		if n > 0 && err == nil && strings.HasPrefix(body[n:], "__") && utf8.Valid(raw) &&
			(string(raw) == agentTokenPrefix || isTemplate(string(raw))) {
			b.Write(raw)
			s = body[n+2:]
		} else {
			b.WriteString(h.prefix)
			s = body
		}
		i = strings.Index(s, h.prefix)
	}
	b.WriteString(s)
	return b.String()
}

func ParseHidden(hidden string, h *TextHider) (*Doc, error) {
	d, err := parseSource(hidden, map[string]string{})
	if err != nil {
		return nil, err
	}
	d.hider = h
	if d.Root != nil {
		d.showScalars(d.Root)
	}
	return d, nil
}

func (d *Doc) showScalars(n *yaml.Node) {
	switch n.Kind {
	case yaml.ScalarNode:
		if v := d.hider.Show(n.Value); v != n.Value {
			n.Value = v
			delete(d.folds, n)
		}
	case yaml.MappingNode:
		moved := map[entryKey]*notes{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			before := entryOf(n, i)
			d.showScalars(n.Content[i])
			if after := entryOf(n, i); after != before {
				if nt, ok := d.notes[before]; ok {
					delete(d.notes, before)
					moved[after] = nt
				}
			}
			d.showScalars(n.Content[i+1])
		}
		for k, nt := range moved {
			d.notes[k] = nt
		}
	case yaml.SequenceNode:
		for _, c := range n.Content {
			d.showScalars(c)
		}
	}
}

func (d *Doc) HiddenText() (hidden, shown string, err error) {
	if d.hider == nil {
		return "", "", errors.New("yamlrt: not parsed with a text hider")
	}
	b, err := d.BytesWith(nil)
	if err != nil {
		return "", "", err
	}
	return string(b), d.hider.Show(string(b)), nil
}

func (e *emitter) text(n *yaml.Node) string {
	if e.d == nil || e.d.hider == nil {
		return n.Value
	}
	return e.d.hider.Hide(n.Value)
}
