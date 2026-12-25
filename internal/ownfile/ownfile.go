package ownfile

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type Form int

const (
	Blank Form = iota
	JSON
	YAML
	Edited
)

type Doc struct {
	Value      any
	Form       Form
	Duplicates bool
	Refused    error
}

var ErrEncoding = errors.New("the file is not UTF-8 text")

func Parse(blob []byte) (Doc, error) {
	if !utf8.Valid(blob) {
		return Doc{}, ErrEncoding
	}
	text := strings.TrimPrefix(string(blob), "\ufeff")
	lead := strings.TrimLeft(text, " \t\r\n")
	if lead == "" {
		return Doc{Form: Blank}, nil
	}
	if lead[0] != '{' && lead[0] != '[' {
		return parseText(text)
	}
	if v, dup, err := parseJSON(text); err == nil {
		return Doc{Value: v, Form: JSON, Duplicates: dup}, nil
	}
	doc, err := parseText(text)
	if err != nil {
		if fixed, ferr := parseEdited(text); ferr == nil {
			return fixed, nil
		}
		return Doc{}, err
	}
	return doc, nil
}

func parseText(text string) (Doc, error) {
	budget := 2*len(text) + spareNodes
	return parseWith(text, false, maxDepth, maxNodes, &budget)
}

const v1Depth = 400

type V1Reader struct{ budget, room int }

func NewV1Reader(size int) *V1Reader {
	return &V1Reader{budget: 2*size + spareNodes, room: maxNodes}
}

func (r *V1Reader) Limit(values int) *V1Reader {
	r.budget, r.room = min(r.budget, values), min(r.room, values)
	return r
}

func (r *V1Reader) Parse(text string) (any, error) {
	doc, err := parseWith(strings.TrimPrefix(text, "\ufeff"), true, v1Depth, r.room, &r.budget)
	if err == nil {
		err = doc.Refused
	}
	if err != nil {
		return nil, err
	}
	return doc.Value, nil
}

func parseWith(text string, pyBytes bool, most, room int, budget *int) (Doc, error) {
	docs, err := parseYAML(text, most, room)
	if err != nil {
		return Doc{}, err
	}
	b := &builder{budget: *budget, pyBytes: pyBytes}
	defer func() { *budget = b.budget }()
	var out any
	for i, n := range docs {
		v, err := b.value(n)
		if err != nil {
			return Doc{}, err
		}
		if i == 0 || out == nil {
			out = v
			continue
		}
		if v == nil {
			continue
		}
		merged, ok := overlay(out, v)
		if !ok {
			return Doc{}, errors.New("more than one document, and they are not all maps")
		}
		out = merged
		b.duplicates = true
	}
	form := YAML
	if out == nil {
		form = Blank
		for _, n := range docs {
			if n.tag != "" || len(n.text) > 0 {
				form = YAML
			}
		}
	}
	doc := Doc{Value: out, Form: form, Duplicates: b.duplicates}
	if b.refused != nil {
		doc.Refused = b.refused
	} else if len(docs) > 1 {
		doc.Refused = &SyntaxError{Line: docs[1].line, Msg: "a second document"}
	}
	return doc, nil
}

func overlay(base, over any) (any, bool) {
	a, ok1 := base.(yamlrt.Map)
	b, ok2 := over.(yamlrt.Map)
	if !ok1 || !ok2 {
		return nil, false
	}
	m := newMapBuilder(len(a) + len(b))
	for _, it := range a {
		m.set(it.Key, it.Value)
	}
	for _, it := range b {
		m.set(it.Key, it.Value)
	}
	return m.items, true
}

func parseEdited(text string) (Doc, error) {
	object, rest := splitObject(text)
	head, err := parseText(object)
	if err != nil {
		return Doc{}, err
	}
	head.Form = Edited
	if strings.TrimSpace(rest) == "" {
		return head, nil
	}
	tail, err := parseText(rest)
	if err != nil {
		return Doc{}, err
	}
	if tail.Value == nil {
		return head, nil
	}
	merged, ok := overlay(head.Value, tail.Value)
	if !ok {
		return Doc{}, errors.New("text after the closing brace is not a list of keys")
	}
	return Doc{Value: merged, Form: Edited, Duplicates: true}, nil
}

func splitObject(text string) (object, rest string) {
	var b strings.Builder
	depth := 0
	last := byte('{')
	comma := false
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case c == '\n':
			comma = depth > 0 && !strings.ContainsRune(",{[:", rune(last))
			b.WriteByte(c)
			i++
			continue
		case c == ' ' || c == '\t' || c == '\r':
			b.WriteByte(c)
			i++
			continue
		case c == '#' && (i == 0 || strings.IndexByte(" \t\r\n", text[i-1]) >= 0):
			for i < len(text) && text[i] != '\n' {
				i++
			}
			continue
		}
		if comma && !strings.ContainsRune(",]}:", rune(c)) {
			b.WriteByte(',')
			last = ','
		}
		comma = false
		starts := strings.ContainsRune(",{[:", rune(last))
		if (c == '"' || c == '\'') && starts {
			end := quotedEnd(text, i)
			b.WriteString(text[i:end])
			i, last = end, c
			continue
		}
		switch c {
		case '{', '[':
			depth++
		case '}', ']':
			depth--
		}
		b.WriteByte(c)
		last = c
		i++
		if depth == 0 && (c == '}' || c == ']') {
			return b.String(), text[i:]
		}
	}
	return b.String(), ""
}

func quotedEnd(text string, i int) int {
	quote := text[i]
	for i++; i < len(text); i++ {
		switch {
		case text[i] == '\\' && quote == '"':
			i++
		case text[i] == quote && quote == '\'' && i+1 < len(text) && text[i+1] == '\'':
			i++
		case text[i] == quote:
			return i + 1
		}
	}
	return len(text)
}
