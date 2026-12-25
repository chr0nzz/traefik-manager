package settings

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

var (
	directiveLine = regexp.MustCompile(`(?m)^%`)
	plainStamp    = regexp.MustCompile(`^(?:[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]|[0-9][0-9][0-9][0-9]-[0-9][0-9]?-[0-9][0-9]?(?:[Tt]|[ \t]+)[0-9][0-9]?:[0-9][0-9]:[0-9][0-9](?:\.[0-9]*)?(?:[ \t]*(?:Z|[-+][0-9][0-9]?(?::[0-9][0-9])?))?)$`)
	stampParts    = regexp.MustCompile(`^([0-9]{4})-([0-9]{1,2})-([0-9]{1,2})(?:(?:[Tt]|[ \t]+)([0-9]{1,2}):([0-9]{2}):([0-9]{2})(?:\.([0-9]*))?(?:[ \t]*(?:Z|([-+])([0-9]{1,2})(?::([0-9]{2}))?))?)?$`)
)

const (
	featureTag   = "a tag (!)"
	featurePlace = "a node Go cannot place"
	featureStamp = "a timestamp Go reads differently"
	featureMerge = "more than one merge key (<<) in a mapping"
)

var unusualChars = []struct {
	text    string
	feature string
}{
	{"\u0085", "a NEL line break (U+0085)"},
	{"\u2028", "a line separator (U+2028)"},
	{"\u2029", "a paragraph separator (U+2029)"},
	{"\t", "a tab"},
}

func unusualText(blob []byte) string {
	first, feature := -1, ""
	for _, c := range unusualChars {
		if i := bytes.Index(blob, []byte(c.text)); i >= 0 && (first < 0 || i < first) {
			first, feature = i, c.feature
		}
	}
	if loc := directiveLine.FindIndex(blob); loc != nil && (first < 0 || loc[0] < first) {
		feature = "a directive (%)"
	}
	return feature
}

type sourceLines struct {
	lines   []string
	offsets map[int][]int
	run     blankRun
}

type blankRun struct {
	have bool
	line int
	from int
	end  int
	tag  bool
}

func splitSource(raw string) *sourceLines {
	raw = strings.TrimPrefix(raw, "\ufeff")
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	return &sourceLines{lines: strings.Split(raw, "\n"), offsets: map[int][]int{}}
}

func asciiOnly(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func (s *sourceLines) at(line, col int) (int, bool) {
	if line < 1 || line > len(s.lines) || col < 1 {
		return 0, false
	}
	text := s.lines[line-1]
	offs, cached := s.offsets[line]
	if !cached {
		if !asciiOnly(text) {
			offs = make([]int, 0, utf8.RuneCountInString(text)+1)
			for i := range text {
				offs = append(offs, i)
			}
			offs = append(offs, len(text))
		}
		s.offsets[line] = offs
	}
	if offs == nil {
		if col-1 > len(text) {
			return 0, false
		}
		return col - 1, true
	}
	if col-1 >= len(offs) {
		return 0, false
	}
	return offs[col-1], true
}

func blank(c byte) bool { return c == ' ' || c == '\t' }

func (s *sourceLines) startsWithTag(line, p int) bool {
	text := s.lines[line-1]
	switch {
	case strings.HasPrefix(text[p:], "!"):
		return true
	case !strings.HasPrefix(text[p:], "&"):
		return false
	}
	r := &s.run
	if r.have && r.line == line {
		if p >= r.from && p < r.end {
			return r.tag
		}
		if p < r.from {
			j := p
			for j < r.from && !blank(text[j]) {
				j++
			}
			if j == r.from {
				r.from = p
				return r.tag
			}
		}
	}
	end := p
	for end < len(text) && !blank(text[end]) {
		end++
	}
	k := end
	for k < len(text) && blank(text[k]) {
		k++
	}
	*r = blankRun{have: true, line: line, from: p, end: end, tag: end < len(text) && k < len(text) && text[k] == '!'}
	return r.tag
}

func strictStamp(v string) bool {
	m := stampParts.FindStringSubmatch(v)
	if m == nil {
		return false
	}
	num := func(s string) int {
		n, _ := strconv.Atoi(s)
		return n
	}
	year, month, day := num(m[1]), num(m[2]), num(m[3])
	if year < 1 || month < 1 || month > 12 || day < 1 || day > time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day() {
		return false
	}
	if m[4] == "" {
		return true
	}
	if num(m[4]) > 23 || num(m[5]) > 59 || num(m[6]) > 59 || len(m[7]) > 6 {
		return false
	}
	if m[8] != "" && (num(m[9]) > 23 || (m[10] != "" && num(m[10]) > 59)) {
		return false
	}
	return true
}

func unusualNode(n *yaml.Node, src *sourceLines, seen map[*yaml.Node]bool) string {
	if n == nil || seen[n] {
		return ""
	}
	seen[n] = true
	if n.Style&yaml.TaggedStyle != 0 {
		return featureTag
	}
	if n.Kind != yaml.DocumentNode && n.Kind != yaml.AliasNode {
		off, ok := src.at(n.Line, n.Column)
		if !ok {
			return featurePlace
		}
		if src.startsWithTag(n.Line, off) {
			return featureTag
		}
	}
	switch n.Kind {
	case yaml.AliasNode:
		return unusualNode(n.Alias, src, seen)
	case yaml.ScalarNode:
		if n.Style&(yaml.SingleQuotedStyle|yaml.DoubleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) == 0 && plainStamp.MatchString(n.Value) {
			var t time.Time
			if n.ShortTag() != "!!timestamp" || n.Decode(&t) != nil || !strictStamp(n.Value) {
				return featureStamp
			}
		}
		return ""
	case yaml.MappingNode:
		merges := 0
		for i := 0; i+1 < len(n.Content); i += 2 {
			if k := n.Content[i]; k.Kind == yaml.ScalarNode && k.ShortTag() == "!!merge" {
				merges++
			}
		}
		if merges > 1 {
			return featureMerge
		}
	}
	for _, c := range n.Content {
		if f := unusualNode(c, src, seen); f != "" {
			return f
		}
	}
	return ""
}

func UnusualYAML(src string, doc *yaml.Node) string {
	if f := unusualText([]byte(src)); f != "" {
		return f
	}
	return unusualNode(doc, splitSource(src), map[*yaml.Node]bool{})
}

func UnusualText(src string) string { return unusualText([]byte(src)) }
