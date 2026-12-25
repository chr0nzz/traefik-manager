package yamlrt

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

type ProblemKind int

const (
	BadSyntax ProblemKind = iota + 1
	BadCharacter
	SplitTemplate
	SecondDocument
	RepeatedKey
	TooLarge
)

type Problem struct {
	Kind   ProblemKind
	Line   int
	First  int
	Name   string
	Detail string
}

func (p *Problem) Error() string {
	return fmt.Sprintf("yamlrt: problem %d on line %d: %s%s", p.Kind, p.Line, p.Name, p.Detail)
}

func (p *Problem) Text() string {
	switch p.Kind {
	case BadCharacter:
		return fmt.Sprintf("line %d holds a character that YAML does not allow, or an unusual line break", p.Line)
	case SplitTemplate:
		return fmt.Sprintf("the template that starts on line %d goes over more than one line", p.Line)
	case SecondDocument:
		return fmt.Sprintf("a second YAML document starts on line %d", p.Line)
	case RepeatedKey:
		return fmt.Sprintf("%s is there twice, on line %d and on line %d", p.Name, p.First, p.Line)
	}
	return fmt.Sprintf("line %d: %s", p.Line, p.Detail)
}

type Comment struct {
	Line, Col int
	Text      string
}

type Source struct {
	Root     *yaml.Node
	Comments []Comment

	raw     []string
	hidden  []string
	crlf    bool
	final   bool
	bom     bool
	end     int
	covered map[int]bool
	byLine  map[int]int
	hider   *TextHider
	flat    *bool
	lean    bool
}

const byteOrderMark = "\ufeff"

var (
	yamlLine      = regexp.MustCompile(`^line (\d+): `)
	unknownAnchor = regexp.MustCompile(`^unknown anchor '(.*)' referenced$`)
)

func badLine(text string) int {
	line := 1
	rest := text
	for len(rest) > 0 {
		r, n := utf8.DecodeRuneInString(rest)
		switch {
		case r == '\n':
			line++
		case r == '\r' && strings.HasPrefix(rest, "\r\n"):
		case r == utf8.RuneError && n == 1, r != '\t' && (r < 0x20 || r > 0x7e) && (r == 0x85 || r == 0x2028 || r == 0x2029 || !printableUnicode(r)):
			return line
		}
		rest = rest[n:]
	}
	return 0
}

func ParseSource(text string, h *TextHider, charge func(hidden string) bool) (*Source, *Problem) {
	s := &Source{hider: h, byLine: map[int]int{}, covered: map[int]bool{}}
	if rest, ok := strings.CutPrefix(text, byteOrderMark); ok {
		s.bom, text = true, rest
	}
	if l := badLine(text); l != 0 {
		return nil, &Problem{Kind: BadCharacter, Line: l}
	}
	s.final = strings.HasSuffix(text, "\n")
	s.raw = strings.Split(text, "\n")
	if s.final || text == "" {
		s.raw = s.raw[:len(s.raw)-1]
	}
	ends := 0
	for _, l := range s.raw {
		if strings.HasSuffix(l, "\r") {
			ends++
		}
	}
	s.crlf = ends*2 > len(s.raw)
	plain := strings.ReplaceAll(text, "\r\n", "\n")
	hidden := h.Hide(plain)
	if strings.Count(hidden, "\n") != strings.Count(plain, "\n") {
		return nil, &Problem{Kind: SplitTemplate, Line: splitTemplateLine(plain)}
	}
	if charge != nil && !charge(hidden) {
		return nil, &Problem{Kind: TooLarge}
	}
	s.hidden = strings.Split(hidden, "\n")[:len(s.raw)]
	if p := s.parse(hidden); p != nil {
		return nil, p
	}
	s.end = len(s.raw) + 1
	if s.Root != nil {
		for i := lastLine(s.Root); i < len(s.hidden); i++ {
			if l := s.hidden[i]; !s.covered[i+1] && (l == "..." || strings.HasPrefix(l, "... ") || strings.HasPrefix(l, "...\t")) {
				s.end = i + 1
				break
			}
		}
	}
	return s, nil
}

func splitTemplateLine(text string) int {
	for pos := 0; ; {
		start, end := nextTemplate(text, pos)
		if start < 0 {
			return 1
		}
		if strings.Contains(text[start:end], "\n") {
			return 1 + strings.Count(text[:start], "\n")
		}
		pos = end
	}
}

func (s *Source) syntaxProblem(err error) *Problem {
	msg := strings.TrimPrefix(err.Error(), "yaml: ")
	p := &Problem{Kind: BadSyntax, Line: 1, Detail: s.hider.Show(msg)}
	if m := yamlLine.FindStringSubmatch(msg); m != nil {
		p.Line, _ = strconv.Atoi(m[1])
		p.Detail = s.hider.Show(msg[len(m[0]):])
	}
	if m := unknownAnchor.FindStringSubmatch(msg); m != nil {
		p.Name = m[1]
		for i, l := range s.hidden {
			if hasAlias(l, m[1]) {
				p.Line = i + 1
				break
			}
		}
	}
	return p
}

func hasAlias(line, name string) bool {
	for from := 0; ; {
		i := strings.Index(line[from:], "*"+name)
		if i < 0 {
			return false
		}
		end := from + i + 1 + len(name)
		if end == len(line) || strings.IndexByte(" \t,]}:", line[end]) >= 0 {
			return true
		}
		from = end
	}
}

func (s *Source) parse(hidden string) *Problem {
	dec := yaml.NewDecoder(strings.NewReader(hidden))
	var doc, next yaml.Node
	switch err := dec.Decode(&doc); {
	case errors.Is(err, io.EOF):
	case err != nil:
		return s.syntaxProblem(err)
	default:
		if err := dec.Decode(&next); err == nil {
			return &Problem{Kind: SecondDocument, Line: max(next.Line, 1)}
		} else if !errors.Is(err, io.EOF) {
			return s.syntaxProblem(err)
		}
	}
	if len(doc.Content) > 0 {
		s.Root = doc.Content[0]
	}
	if isEmptyNull(orNull(s.Root)) {
		s.Root = nil
	}
	if p := s.repeated(s.Root); p != nil {
		return p
	}
	s.findComments()
	return nil
}

func orNull(n *yaml.Node) *yaml.Node {
	if n == nil {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: tagNull}
	}
	return n
}

func (s *Source) repeated(n *yaml.Node) *Problem {
	if n == nil {
		return nil
	}
	if n.Kind == yaml.MappingNode {
		seen := make(map[string]int, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind != yaml.ScalarNode {
				continue
			}
			name := s.hider.Show(k.Value)
			if first, ok := seen[name]; ok {
				return &Problem{Kind: RepeatedKey, Line: k.Line, First: first, Name: name}
			}
			seen[name] = k.Line
		}
	}
	for _, c := range n.Content {
		if p := s.repeated(c); p != nil {
			return p
		}
	}
	return nil
}

type quotedPart struct{ from, to int }

func (s *Source) quotedRanges(n *yaml.Node, cols *lineCols, out map[int][]quotedPart) {
	if n == nil {
		return
	}
	if n.Kind == yaml.ScalarNode && n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0 && n.Line <= len(s.hidden) {
		q := byte('"')
		if n.Style&yaml.SingleQuotedStyle != 0 {
			q = '\''
		}
		l := n.Line - 1
		i := cols.byteAt(l, n.Column-1)
		if o := strings.IndexByte(s.hidden[l][i:], q); o >= 0 {
			i += o
		}
		from := i
		i++
		for l < len(s.hidden) {
			t := s.hidden[l]
			closed := false
			for i < len(t) {
				if q == '"' && t[i] == '\\' {
					i += 2
					continue
				}
				if t[i] == q {
					if q == '\'' && i+1 < len(t) && t[i+1] == '\'' {
						i += 2
						continue
					}
					closed = true
					break
				}
				i++
			}
			if closed {
				out[l+1] = append(out[l+1], quotedPart{from, i + 1})
				break
			}
			out[l+1] = append(out[l+1], quotedPart{from, len(t)})
			l, i, from = l+1, 0, 0
		}
	}
	for _, c := range n.Content {
		s.quotedRanges(c, cols, out)
	}
}

func (s *Source) blockLines(n *yaml.Node, out map[int]bool) {
	if n == nil {
		return
	}
	if isBlockScalar(n) {
		end := blockScalarEnd(s.hidden, n.Line, headerIndent(s.hidden, n.Line))
		if strings.HasSuffix(n.Value, "\n\n") || strings.Trim(n.Value, "\n") == "" && n.Value != "" {
			for end < len(s.hidden) && strings.TrimSpace(s.hidden[end]) == "" {
				end++
			}
		}
		for l := n.Line + 1; l <= end; l++ {
			out[l] = true
		}
	}
	for _, c := range n.Content {
		s.blockLines(c, out)
	}
}

func (s *Source) findComments() {
	quoted := map[int][]quotedPart{}
	s.quotedRanges(s.Root, newLineCols(s.hidden), quoted)
	block := map[int]bool{}
	s.blockLines(s.Root, block)
	for l := range block {
		s.covered[l] = true
	}
	for i, t := range s.hidden {
		line := i + 1
		if block[line] {
			continue
		}
		parts := quoted[line]
		if len(parts) > 0 && parts[0].from == 0 {
			s.covered[line] = true
		}
		k := 0
		for j := 0; j < len(t); j++ {
			for k < len(parts) && j >= parts[k].to {
				k++
			}
			if k < len(parts) && j >= parts[k].from {
				j = parts[k].to - 1
				continue
			}
			if t[j] == '#' && (j == 0 || t[j-1] == ' ' || t[j-1] == '\t') {
				s.byLine[line] = len(s.Comments)
				s.Comments = append(s.Comments, Comment{Line: line, Col: j, Text: s.hider.Show(strings.TrimRight(t[j:], " \t"))})
				break
			}
		}
	}
}

func (s *Source) comment(line int) (Comment, bool) {
	i, ok := s.byLine[line]
	if !ok {
		return Comment{}, false
	}
	return s.Comments[i], true
}

func (s *Source) onlyComment(line int) bool {
	c, ok := s.comment(line)
	return ok && !s.covered[line] && strings.TrimSpace(s.hidden[line-1][:c.Col]) == ""
}

func (s *Source) blank(line int) bool {
	return !s.covered[line] && strings.TrimSpace(s.hidden[line-1]) == ""
}

func (s *Source) gap(line int) bool { return s.blank(line) || s.onlyComment(line) }

func (s *Source) CommentsIn(from, to int) []string {
	var out []string
	for _, c := range s.Comments {
		if c.Line >= from && c.Line < to {
			out = append(out, c.Text)
		}
	}
	return out
}

func (s *Source) CommentCount() map[string]int {
	out := make(map[string]int, len(s.Comments))
	for _, c := range s.Comments {
		out[c.Text]++
	}
	return out
}

func (s *Source) Text() string {
	return s.join(s.raw, s.final)
}

func (s *Source) join(lines []string, final bool) string {
	var b strings.Builder
	if s.bom {
		b.WriteString(byteOrderMark)
	}
	for i, l := range lines {
		b.WriteString(l)
		if i+1 < len(lines) || final {
			b.WriteByte('\n')
		}
	}
	return b.String()
}
