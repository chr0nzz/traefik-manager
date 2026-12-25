package routes

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const (
	maxTomlDepth  = 50
	maxTomlValues = 250_000
)

type tomlReader struct {
	src    string
	at     int
	values int
}

func tomlRoot(text string) (root *yaml.Node, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, ours := r.(bail); !ours {
				panic(r)
			}
			root, ok = nil, false
		}
	}()
	if !utf8.ValidString(text) {
		return nil, false
	}
	r := &tomlReader{src: strings.ReplaceAll(text, "\r\n", "\n")}
	root = tomlTable()
	index := map[*yaml.Node]map[string]*yaml.Node{}
	at := root
	for r.next(true); r.at < len(r.src); r.next(true) {
		if r.peek() != '[' {
			r.pair(index, at, 0)
			r.lineEnd()
			continue
		}
		r.at++
		list := r.peek() == '['
		if list {
			r.at++
		}
		keys := r.keys()
		r.expect(']')
		if list {
			r.expect(']')
		}
		r.lineEnd()
		at = tomlSection(index, root, keys, list)
	}
	return root, true
}

func tomlTable() *yaml.Node { return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"} }

func tomlText(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
}

func tomlPut(index map[*yaml.Node]map[string]*yaml.Node, in *yaml.Node, key string, v *yaml.Node) {
	if index[in] == nil {
		index[in] = map[string]*yaml.Node{}
	}
	if index[in][key] != nil {
		stop("a key twice")
	}
	index[in][key] = v
	in.Content = append(in.Content, tomlText(key), v)
}

func tomlInside(index map[*yaml.Node]map[string]*yaml.Node, in *yaml.Node, key string) *yaml.Node {
	next := index[in][key]
	if next == nil {
		next = tomlTable()
		tomlPut(index, in, key, next)
	}
	if next.Kind == yaml.SequenceNode && len(next.Content) > 0 {
		next = next.Content[len(next.Content)-1]
	}
	if next.Kind != yaml.MappingNode {
		stop("a value where a table is wanted")
	}
	return next
}

func tomlSection(index map[*yaml.Node]map[string]*yaml.Node, at *yaml.Node, keys []string, list bool) *yaml.Node {
	last := len(keys) - 1
	for _, key := range keys[:last] {
		at = tomlInside(index, at, key)
	}
	if !list {
		return tomlInside(index, at, keys[last])
	}
	seq := index[at][keys[last]]
	if seq == nil {
		seq = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		tomlPut(index, at, keys[last], seq)
	}
	if seq.Kind != yaml.SequenceNode {
		stop("a table where a list is wanted")
	}
	entry := tomlTable()
	seq.Content = append(seq.Content, entry)
	return entry
}

func (r *tomlReader) count() {
	if r.values++; r.values > maxTomlValues {
		stop("too many values")
	}
}

func (r *tomlReader) peek() byte {
	if r.at < len(r.src) {
		return r.src[r.at]
	}
	return 0
}

func (r *tomlReader) next(lines bool) {
	for r.at < len(r.src) {
		switch c := r.src[r.at]; {
		case c == ' ' || c == '\t' || lines && c == '\n':
			r.at++
		case c == '#':
			end := strings.IndexByte(r.src[r.at:], '\n')
			if end < 0 {
				end = len(r.src) - r.at
			}
			r.at += end
		default:
			return
		}
	}
}

func (r *tomlReader) expect(c byte) {
	r.next(false)
	if r.peek() != c {
		stop("not TOML")
	}
	r.at++
}

func (r *tomlReader) lineEnd() {
	r.next(false)
	if r.at < len(r.src) && r.src[r.at] != '\n' {
		stop("text after a value")
	}
}

func tomlBare(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

func (r *tomlReader) keys() (keys []string) {
	for {
		r.next(false)
		switch c := r.peek(); {
		case c == '"' || c == '\'':
			keys = append(keys, r.quoted(c))
		case tomlBare(c):
			from := r.at
			for tomlBare(r.peek()) {
				r.at++
			}
			keys = append(keys, r.src[from:r.at])
		default:
			stop("no key")
		}
		if r.count(); len(keys) > maxTomlDepth {
			stop("too deep")
		}
		if r.next(false); r.peek() != '.' {
			return keys
		}
		r.at++
	}
}

func (r *tomlReader) pair(index map[*yaml.Node]map[string]*yaml.Node, at *yaml.Node, depth int) {
	keys := r.keys()
	r.expect('=')
	last := len(keys) - 1
	for _, key := range keys[:last] {
		at = tomlInside(index, at, key)
	}
	tomlPut(index, at, keys[last], r.value(depth))
}

func (r *tomlReader) value(depth int) *yaml.Node {
	if r.count(); depth > maxTomlDepth {
		stop("too deep")
	}
	r.next(false)
	switch c := r.peek(); c {
	case '"', '\'':
		if strings.HasPrefix(r.src[r.at:], strings.Repeat(string(c), 3)) {
			return tomlText(r.block(c))
		}
		return tomlText(r.quoted(c))
	case '[':
		r.at++
		seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for r.next(true); r.peek() != ']'; r.next(true) {
			seq.Content = append(seq.Content, r.value(depth+1))
			if r.next(true); r.peek() == ',' {
				r.at++
			} else if r.peek() != ']' {
				stop("a list without an end")
			}
		}
		r.at++
		return seq
	case '{':
		r.at++
		table, index := tomlTable(), map[*yaml.Node]map[string]*yaml.Node{}
		for r.next(true); r.peek() != '}'; r.next(true) {
			r.pair(index, table, depth+1)
			if r.next(true); r.peek() == ',' {
				r.at++
			} else if r.peek() != '}' {
				stop("a table without an end")
			}
		}
		r.at++
		return table
	}
	from := r.at
	for r.at < len(r.src) && strings.IndexByte(" \t\n#,]}", r.src[r.at]) < 0 {
		r.at++
	}
	word := r.src[from:r.at]
	switch {
	case word == "true" || word == "false":
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: word}
	case word == "" || strings.IndexByte("0123456789+-in", word[0]) < 0:
		stop("not a value")
	}
	return tomlText(word)
}

func (r *tomlReader) quoted(q byte) string {
	r.at++
	from := r.at
	for r.at < len(r.src) && r.src[r.at] != '\n' {
		switch c := r.src[r.at]; {
		case c == q:
			r.at++
			return tomlPlain(r.src[from:r.at-1], q)
		case c == '\\' && q == '"':
			r.at++
		}
		r.at++
	}
	stop("text without an end")
	return ""
}

func (r *tomlReader) block(q byte) string {
	r.at += 3
	r.at += len(r.src[r.at:]) - len(strings.TrimPrefix(r.src[r.at:], "\n"))
	from, end := r.at, strings.Repeat(string(q), 3)
	for r.at < len(r.src) {
		if strings.HasPrefix(r.src[r.at:], end) {
			for r.at+3 < len(r.src) && r.src[r.at+3] == q {
				r.at++
			}
			r.at += 3
			return tomlPlain(r.src[from:r.at-3], q)
		}
		if r.src[r.at] == '\\' && q == '"' {
			r.at++
		}
		r.at++
	}
	stop("text without an end")
	return ""
}

var tomlEscapes = map[byte]string{'b': "\b", 't': "\t", 'n': "\n", 'f': "\f", 'r': "\r", 'e': "\x1b", '"': `"`, '\\': `\`}

func tomlPlain(s string, q byte) string {
	if q == '\'' || !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		if i++; i == len(s) {
			stop("an escape without an end")
		}
		digits := map[byte]int{'x': 2, 'u': 4, 'U': 8}[s[i]]
		switch plain, known := tomlEscapes[s[i]]; {
		case known:
			b.WriteString(plain)
		case digits > 0 && i+digits < len(s):
			n, err := strconv.ParseUint(s[i+1:i+1+digits], 16, 32)
			if err != nil || !utf8.ValidRune(rune(n)) {
				stop("a character that does not exist")
			}
			b.WriteRune(rune(n))
			i += digits
		case strings.TrimLeft(s[i:], " \t") != "" && strings.TrimLeft(s[i:], " \t")[0] == '\n':
			rest := strings.TrimLeft(s[i:], " \t\n")
			i = len(s) - len(rest) - 1
		default:
			stop("an unknown escape")
		}
	}
	return b.String()
}
