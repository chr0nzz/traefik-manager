package command

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

type tokenKind int

const (
	nameToken tokenKind = iota
	numberToken
	textToken
	otherText
	signToken
)

type pyToken struct {
	kind  tokenKind
	text  string
	line  int
	depth int
	inner byte
}

func (t pyToken) is(sign string) bool    { return t.kind == signToken && t.text == sign }
func (t pyToken) named(name string) bool { return t.kind == nameToken && t.text == name }

type sourceLine struct {
	tokens   []pyToken
	indented bool
}

type sourceError struct {
	line int
	text string
}

func (e sourceError) Error() string { return fmt.Sprintf("line %d: %s", e.line, e.text) }

var (
	codingLine = regexp.MustCompile(`^[ \t\f]*#.*?coding[:=][ \t]*([-\w.]+)`)
	pyName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*`)
	pyNumber   = regexp.MustCompile(`^(?:0[xXoObB][0-9A-Fa-f_]+|(?:[0-9][0-9_]*\.?(?:[0-9][0-9_]*)?|\.[0-9][0-9_]*)(?:[eE][-+]?[0-9][0-9_]*)?[jJ]?)`)
	pyText     = regexp.MustCompile(`^([A-Za-z]{0,3})('''|"""|'|")`)
	pySign     = regexp.MustCompile(`^(?:\*\*=|//=|>>=|<<=|:=|->|==|!=|<=|>=|\+=|-=|\*=|/=|%=|&=|\|=|\^=|@=|\*\*|//|<<|>>|[-+*/%@&|^~<>()\[\]{},:.;=])`)
	pyEncoding = map[string]bool{"utf-8": true, "utf8": true, "utf_8": true, "ascii": true, "us-ascii": true}
	closes     = map[byte]byte{')': '(', ']': '[', '}': '{'}
)

func plainSource(raw []byte) (string, error) {
	raw = []byte(strings.TrimPrefix(string(raw), "\ufeff"))
	if !utf8.Valid(raw) || strings.ContainsRune(string(raw), 0) {
		return "", errors.New("it is no UTF-8 text")
	}
	src := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(string(raw))
	for i, line := range strings.SplitN(src, "\n", 3) {
		if m := codingLine.FindStringSubmatch(line); i < 2 && m != nil && !pyEncoding[strings.ToLower(m[1])] {
			return "", sourceError{i + 1, "the encoding is not UTF-8"}
		}
	}
	return src, nil
}

func sourceLines(src string) ([]sourceLine, error) {
	var out []sourceLine
	var open []byte
	now, line, fresh := sourceLine{}, 1, true
	add := func(kind tokenKind, text string) {
		t := pyToken{kind: kind, text: text, line: line, depth: len(open)}
		if len(open) > 0 {
			t.inner = open[len(open)-1]
		}
		now.tokens = append(now.tokens, t)
		fresh = false
	}
	end := func() {
		if len(now.tokens) > 0 {
			out = append(out, now)
		}
		now, fresh = sourceLine{}, true
	}
	for i := 0; i < len(src); {
		c, rest := src[i], src[i:]
		switch {
		case c == '\n':
			if len(open) == 0 {
				end()
			}
			line++
			i++
			continue
		case c == ' ' || c == '\t':
			if fresh && len(open) == 0 {
				now.indented = true
			}
			i++
			continue
		case c == '\f':
			if fresh {
				now.indented = false
			}
			i++
			continue
		case c == '#':
			if at := strings.IndexByte(rest, '\n'); at >= 0 {
				i += at
				continue
			}
			i = len(src)
			continue
		case strings.HasPrefix(rest, "\\\n"):
			line++
			i += 2
			continue
		}
		if m := pyText.FindStringSubmatch(rest); m != nil {
			size, err := textEnd(rest[len(m[0]):], m[2])
			if err != nil {
				return nil, sourceError{line, err.Error()}
			}
			body, prefix := rest[len(m[0]):len(m[0])+size], strings.ToLower(m[1])
			kind, text := textToken, body
			switch prefix {
			case "", "u":
				if text, err = unescaped(body); err != nil {
					kind, text = otherText, body
				}
			case "r":
			case "b", "br", "rb":
				kind = otherText
			case "f", "fr", "rf", "t", "tr", "rt":
				plain := strings.NewReplacer("{{", "", "}}", "").Replace(body)
				if strings.Count(plain, "{") != strings.Count(plain, "}") || strings.Contains(body, ":=") {
					return nil, sourceError{line, "a text with { } in it cannot be read"}
				}
				kind = otherText
			default:
				return nil, sourceError{line, "a text cannot be read"}
			}
			add(kind, text)
			line += strings.Count(body, "\n")
			i += len(m[0]) + size + len(m[2])
			continue
		}
		if m := pyName.FindString(rest); m != "" {
			add(nameToken, m)
			i += len(m)
			continue
		}
		if m := pyNumber.FindString(rest); m != "" {
			add(numberToken, m)
			i += len(m)
			continue
		}
		m := pySign.FindString(rest)
		if m == "" {
			return nil, sourceError{line, "a character cannot be read"}
		}
		if len(m) == 1 && strings.Contains(")]}", m) {
			if len(open) == 0 || open[len(open)-1] != closes[m[0]] {
				return nil, sourceError{line, "a bracket is not in order"}
			}
			open = open[:len(open)-1]
		}
		add(signToken, m)
		if len(m) == 1 && strings.Contains("([{", m) {
			open = append(open, m[0])
		}
		i += len(m)
	}
	if len(open) > 0 {
		return nil, sourceError{line, "a bracket is not closed"}
	}
	end()
	return out, nil
}

func textEnd(rest, quote string) (int, error) {
	for i := 0; i < len(rest); i++ {
		switch {
		case rest[i] == '\\':
			i++
		case strings.HasPrefix(rest[i:], quote):
			return i, nil
		case rest[i] == '\n' && len(quote) == 1:
			return 0, errors.New("a text is not closed")
		}
	}
	return 0, errors.New("a text is not closed")
}

var simpleEscapes = map[byte]string{'\n': "", '\\': "\\", '\'': "'", '"': "\"", 'a': "\a", 'b': "\b", 'f': "\f", 'n': "\n", 'r': "\r", 't': "\t", 'v': "\v"}

func unescaped(s string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		i++
		if plain, ok := simpleEscapes[s[i]]; ok {
			b.WriteString(plain)
			continue
		}
		size := map[byte]int{'x': 2, 'u': 4, 'U': 8}[s[i]]
		switch {
		case size > 0:
			if i+size >= len(s) {
				return "", errors.New("a character is cut off")
			}
			n, err := strconv.ParseUint(s[i+1:i+1+size], 16, 32)
			if err != nil || !utf8.ValidRune(rune(n)) || n == 0 {
				return "", errors.New("a character cannot be read")
			}
			b.WriteRune(rune(n))
			i += size
		case s[i] == 'N' || s[i] >= '0' && s[i] <= '7':
			return "", errors.New("a character cannot be read")
		default:
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return b.String(), nil
}
