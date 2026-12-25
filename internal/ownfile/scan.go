package ownfile

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

type tokenKind int

const (
	tkStreamStart tokenKind = iota
	tkStreamEnd
	tkDirective
	tkDocStart
	tkDocEnd
	tkBlockSeqStart
	tkBlockMapStart
	tkBlockEnd
	tkFlowSeqStart
	tkFlowMapStart
	tkFlowSeqEnd
	tkFlowMapEnd
	tkKey
	tkValue
	tkBlockEntry
	tkFlowEntry
	tkAlias
	tkAnchor
	tkTag
	tkScalar
)

type token struct {
	kind   tokenKind
	text   []rune
	plain  bool
	line   int
	end    int
	handle string
	suffix string
	prefix string
}

type SyntaxError struct {
	Line int
	Msg  string
}

func (e *SyntaxError) Error() string { return fmt.Sprintf("line %d: %s", e.Line+1, e.Msg) }

type simpleKey struct {
	level    int
	number   int
	required bool
	index    int
	line     int
	column   int
}

type scanner struct {
	buf    []rune
	index  int
	line   int
	column int

	done      bool
	flow      []rune
	tokens    []token
	head      int
	taken     int
	indent    int
	indents   []int
	allowKey  bool
	keys      []simpleKey
	minor     int
	versioned bool
}

func newScanner(text string) (*scanner, error) {
	buf := make([]rune, 0, utf8.RuneCountInString(text)+4)
	line := 0
	for _, r := range text {
		if !printable(r) {
			return nil, &SyntaxError{Line: line, Msg: fmt.Sprintf("character U+%04X is not allowed", r)}
		}
		if r == '\n' {
			line++
		}
		buf = append(buf, r)
	}
	s := &scanner{buf: append(buf, 0, 0, 0, 0), indent: -1, allowKey: true, minor: 2}
	s.tokens = append(s.tokens, token{kind: tkStreamStart})
	return s, nil
}

func printable(r rune) bool {
	switch {
	case r == '\t', r == '\n', r == '\r', r == 0x85:
		return true
	case r >= 0x20 && r <= 0x7e, r >= 0xa0 && r <= 0xd7ff, r >= 0xe000 && r <= 0xfffd, r >= 0x10000 && r <= 0x10ffff:
		return true
	}
	return false
}

func isBreak(r rune) bool {
	return r == '\n' || r == '\r' || r == 0x85 || r == 0x2028 || r == 0x2029
}

func isEnd(r rune) bool { return r == 0 || isBreak(r) }

func isBlankEnd(r rune) bool { return r == ' ' || r == '\t' || isEnd(r) }

func (s *scanner) fail(format string, args ...any) {
	panic(&SyntaxError{Line: s.line, Msg: fmt.Sprintf(format, args...)})
}

func (s *scanner) peek(n int) rune {
	if s.index+n >= len(s.buf) {
		return 0
	}
	return s.buf[s.index+n]
}

func (s *scanner) forward(n int) {
	for ; n > 0 && s.index < len(s.buf); n-- {
		ch := s.buf[s.index]
		s.index++
		switch {
		case ch == '\n' || ch == '\r' && s.peek(0) != '\n':
			s.line++
			s.column = 0
		case ch != 0xfeff:
			s.column++
		}
	}
}

func (s *scanner) take(n int) []rune {
	out := s.buf[s.index : s.index+n]
	s.forward(n)
	return out
}

func (s *scanner) atMarker(ch rune) bool {
	return s.peek(0) == ch && s.peek(1) == ch && s.peek(2) == ch && isBlankEnd(s.peek(3))
}

func (s *scanner) needMore() bool {
	if s.done {
		return false
	}
	if s.head == len(s.tokens) {
		return true
	}
	s.staleKeys()
	return len(s.keys) > 0 && s.keys[0].number == s.taken
}

func (s *scanner) fill() {
	for s.needMore() {
		s.fetch()
	}
}

func (s *scanner) next() *token {
	s.fill()
	return &s.tokens[s.head]
}

func (s *scanner) check(kinds ...tokenKind) bool {
	s.fill()
	if s.head == len(s.tokens) {
		return false
	}
	k := s.tokens[s.head].kind
	for _, want := range kinds {
		if k == want {
			return true
		}
	}
	return false
}

func (s *scanner) get() token {
	s.fill()
	t := s.tokens[s.head]
	s.tokens[s.head] = token{}
	s.head++
	s.taken++
	if s.head == len(s.tokens) {
		s.tokens, s.head = s.tokens[:0], 0
	}
	return t
}

func (s *scanner) add(k tokenKind) {
	s.tokens = append(s.tokens, token{kind: k, line: s.line, end: s.line})
}

func (s *scanner) insert(number int, k tokenKind, line int) {
	at := s.head + number - s.taken
	s.tokens = append(s.tokens, token{})
	copy(s.tokens[at+1:], s.tokens[at:])
	s.tokens[at] = token{kind: k, line: line, end: line}
}

func (s *scanner) staleKeys() {
	n := 0
	for n < len(s.keys) {
		k := s.keys[n]
		if k.line == s.line && s.index-k.index <= 1024 {
			break
		}
		if k.required {
			s.fail("could not find expected ':'")
		}
		n++
	}
	if n > 0 {
		s.keys = append(s.keys[:0], s.keys[n:]...)
	}
}

func (s *scanner) saveKey() {
	if !s.allowKey {
		return
	}
	s.dropKey()
	s.keys = append(s.keys, simpleKey{level: len(s.flow), number: s.taken + len(s.tokens) - s.head,
		required: len(s.flow) == 0 && s.indent == s.column, index: s.index, line: s.line, column: s.column})
}

func (s *scanner) dropKey() {
	n := len(s.keys)
	if n == 0 || s.keys[n-1].level != len(s.flow) {
		return
	}
	if s.keys[n-1].required {
		s.fail("could not find expected ':'")
	}
	s.keys = s.keys[:n-1]
}

func (s *scanner) unwind(column int) {
	if len(s.flow) > 0 {
		return
	}
	for s.indent > column {
		s.indent = s.indents[len(s.indents)-1]
		s.indents = s.indents[:len(s.indents)-1]
		s.add(tkBlockEnd)
	}
}

func (s *scanner) addIndent(column int) bool {
	if s.indent < column {
		s.indents = append(s.indents, s.indent)
		s.indent = column
		return true
	}
	return false
}

func (s *scanner) fetch() {
	s.toNextToken()
	s.staleKeys()
	s.unwind(s.column)
	ch := s.peek(0)
	switch {
	case ch == 0:
		s.unwindAll()
		s.dropKey()
		s.allowKey = false
		s.keys = nil
		s.add(tkStreamEnd)
		s.done = true
		return
	case ch == '%' && s.column == 0:
		s.unwindAll()
		s.dropKey()
		s.allowKey = false
		s.tokens = append(s.tokens, s.directive())
		return
	case ch == '-' && s.column == 0 && s.atMarker('-'):
		s.marker(tkDocStart)
		return
	case ch == '.' && s.column == 0 && s.atMarker('.'):
		s.marker(tkDocEnd)
		return
	case ch == '[':
		s.openFlow(tkFlowSeqStart, ch)
		return
	case ch == '{':
		s.openFlow(tkFlowMapStart, ch)
		return
	case ch == ']':
		s.closeFlow(tkFlowSeqEnd)
		return
	case ch == '}':
		s.closeFlow(tkFlowMapEnd)
		return
	case ch == ',':
		s.allowKey = true
		s.dropKey()
		s.indicator(tkFlowEntry)
		return
	case ch == '-' && isBlankEnd(s.peek(1)):
		s.blockEntry()
		return
	case ch == '?' && (len(s.flow) > 0 || isBlankEnd(s.peek(1))):
		s.key()
		return
	case ch == ':' && s.isValue():
		s.value()
		return
	case ch == '*', ch == '&':
		s.saveKey()
		s.allowKey = false
		s.tokens = append(s.tokens, s.anchor())
		return
	case ch == '!':
		s.saveKey()
		s.allowKey = false
		s.tokens = append(s.tokens, s.tag())
		return
	case (ch == '|' || ch == '>') && len(s.flow) == 0:
		s.allowKey = true
		s.dropKey()
		s.tokens = append(s.tokens, s.blockScalar())
		return
	case ch == '\'' || ch == '"':
		s.saveKey()
		s.allowKey = false
		s.tokens = append(s.tokens, s.quoted())
		return
	case s.isPlain():
		s.saveKey()
		s.allowKey = false
		s.tokens = append(s.tokens, s.plain())
		return
	}
	s.fail("character %q cannot start a value", ch)
}

func (s *scanner) unwindAll() { s.unwind(-1) }

func (s *scanner) indicator(k tokenKind) {
	s.add(k)
	s.forward(1)
}

func (s *scanner) marker(k tokenKind) {
	s.unwindAll()
	s.dropKey()
	s.allowKey = false
	s.add(k)
	s.forward(3)
}

func (s *scanner) openFlow(k tokenKind, ch rune) {
	s.saveKey()
	s.flow = append(s.flow, ch)
	s.allowKey = true
	s.indicator(k)
}

func (s *scanner) closeFlow(k tokenKind) {
	s.dropKey()
	if len(s.flow) > 0 {
		s.flow = s.flow[:len(s.flow)-1]
	}
	s.allowKey = false
	s.indicator(k)
}

func (s *scanner) blockEntry() {
	if len(s.flow) == 0 {
		if !s.allowKey {
			s.fail("a list item is not allowed here")
		}
		if s.addIndent(s.column) {
			s.add(tkBlockSeqStart)
		}
	}
	s.allowKey = true
	s.dropKey()
	s.indicator(tkBlockEntry)
}

func (s *scanner) key() {
	if len(s.flow) == 0 {
		if !s.allowKey {
			s.fail("a key is not allowed here")
		}
		if s.addIndent(s.column) {
			s.add(tkBlockMapStart)
		}
	}
	s.allowKey = len(s.flow) == 0
	s.dropKey()
	s.indicator(tkKey)
}

func (s *scanner) isValue() bool {
	if len(s.flow) > 0 {
		if s.minor == 1 {
			return true
		}
		switch {
		case s.flow[len(s.flow)-1] == '[', len(s.tokens) > s.head && s.tokens[len(s.tokens)-1].kind == tkValue:
			return isBlankEnd(s.peek(1))
		}
		return true
	}
	return isBlankEnd(s.peek(1))
}

func (s *scanner) value() {
	if n := len(s.keys); n > 0 && s.keys[n-1].level == len(s.flow) {
		k := s.keys[n-1]
		s.keys = s.keys[:n-1]
		s.insert(k.number, tkKey, k.line)
		if len(s.flow) == 0 && s.addIndent(k.column) {
			s.insert(k.number, tkBlockMapStart, k.line)
		}
		s.allowKey = false
	} else {
		if len(s.flow) == 0 {
			if !s.allowKey {
				s.fail("a value is not allowed here")
			}
			if s.addIndent(s.column) {
				s.add(tkBlockMapStart)
			}
		}
		s.allowKey = len(s.flow) == 0
		s.dropKey()
	}
	s.indicator(tkValue)
}

func (s *scanner) isPlain() bool {
	ch := s.peek(0)
	if !isBlankEnd(ch) && !strings.ContainsRune("-?:,[]{}#&*!|>'\"%@`", ch) {
		return true
	}
	next := s.peek(1)
	if s.minor != 1 && ch == ':' && len(s.flow) > 0 && next != ' ' && next != '\t' {
		return true
	}
	return !isBlankEnd(next) && (ch == '-' || len(s.flow) == 0 && (ch == '?' || ch == ':'))
}

func (s *scanner) toNextToken() {
	if s.index == 0 && s.peek(0) == 0xfeff {
		s.forward(1)
	}
	for {
		for s.peek(0) == ' ' || len(s.flow) > 0 && s.peek(0) == '\t' {
			s.forward(1)
		}
		if s.peek(0) == '#' {
			for !isEnd(s.peek(0)) {
				s.forward(1)
			}
		}
		if s.lineBreak() == 0 {
			return
		}
		if len(s.flow) == 0 {
			s.allowKey = true
		}
	}
}

func (s *scanner) lineBreak() rune {
	switch ch := s.peek(0); ch {
	case '\r', '\n', 0x85:
		if ch == '\r' && s.peek(1) == '\n' {
			s.forward(2)
		} else {
			s.forward(1)
		}
		return '\n'
	case 0x2028, 0x2029:
		s.forward(1)
		return ch
	}
	return 0
}

func (s *scanner) spaces() {
	for s.peek(0) == ' ' {
		s.forward(1)
	}
}

func isWord(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r == '-' || r == '_'
}

func (s *scanner) directive() token {
	t := token{kind: tkDirective, line: s.line}
	s.forward(1)
	n := 0
	for ch := s.peek(n); isWord(ch) || ch == ':' || ch == '.'; ch = s.peek(n) {
		n++
	}
	if n == 0 {
		s.fail("a directive has no name")
	}
	t.text = s.take(n)
	if ch := s.peek(0); ch != ' ' && !isEnd(ch) {
		s.fail("a directive name holds %q", ch)
	}
	switch string(t.text) {
	case "YAML":
		s.spaces()
		major := s.number()
		if s.peek(0) != '.' {
			s.fail("a YAML directive has no version")
		}
		s.forward(1)
		minor := s.number()
		if ch := s.peek(0); ch != ' ' && !isEnd(ch) {
			s.fail("a YAML directive holds %q", ch)
		}
		if major != "1" {
			s.fail("YAML version %s is not known", major)
		}
		s.minor = 2
		if strings.TrimLeft(minor, "0") == "1" {
			s.minor = 1
		}
	case "TAG":
		s.spaces()
		t.handle = s.tagHandle()
		if s.peek(0) != ' ' {
			s.fail("a TAG directive has no prefix")
		}
		s.spaces()
		t.prefix = s.tagURI()
		if ch := s.peek(0); ch != ' ' && !isEnd(ch) {
			s.fail("a TAG directive holds %q", ch)
		}
	default:
		for !isEnd(s.peek(0)) {
			s.forward(1)
		}
	}
	s.restOfLine()
	t.end = s.line
	return t
}

func (s *scanner) number() string {
	n := 0
	for ch := s.peek(n); ch >= '0' && ch <= '9'; ch = s.peek(n) {
		n++
	}
	if n == 0 {
		s.fail("a digit is missing in a directive")
	}
	return string(s.take(n))
}

func (s *scanner) restOfLine() {
	s.spaces()
	if s.peek(0) == '#' {
		for !isEnd(s.peek(0)) {
			s.forward(1)
		}
	}
	if !isEnd(s.peek(0)) {
		s.fail("expected a comment or a line break, but found %q", s.peek(0))
	}
	s.lineBreak()
}

func isAnchor(r rune) bool {
	switch {
	case strings.ContainsRune(",[]{}", r), r == 0xfeff:
		return false
	case r >= 0x21 && r <= 0x7e, r >= 0xa0 && r <= 0xd7ff, r >= 0xe000 && r <= 0xfffd, r >= 0x10000:
		return true
	}
	return false
}

func (s *scanner) anchor() token {
	t := token{kind: tkAnchor, line: s.line}
	if s.peek(0) == '*' {
		t.kind = tkAlias
	}
	s.forward(1)
	n := 0
	for isAnchor(s.peek(n)) {
		n++
	}
	if n == 0 {
		s.fail("an anchor or alias has no name")
	}
	t.text = s.take(n)
	if ch := s.peek(0); !isBlankEnd(ch) && !strings.ContainsRune("?:,[]{}%@`", ch) {
		s.fail("an anchor or alias name holds %q", ch)
	}
	t.end = s.line
	return t
}

func (s *scanner) tag() token {
	t := token{kind: tkTag, line: s.line}
	short := "!"
	ch := s.peek(1)
	if ch == '!' {
		short = "!!"
		s.forward(1)
		ch = s.peek(1)
	}
	switch {
	case ch == '<':
		s.forward(2)
		t.suffix = s.tagURI()
		if s.peek(0) != '>' {
			s.fail("a tag is not closed")
		}
		s.forward(1)
	case isBlankEnd(ch):
		t.suffix = short
		s.forward(1)
	default:
		t.handle = short
		named := false
		for n := 1; !isEnd(s.peek(n)) && s.peek(n) != ' '; n++ {
			if s.peek(n) == '!' {
				named = true
				break
			}
		}
		if named {
			t.handle = s.tagHandle()
		} else {
			s.forward(1)
		}
		t.suffix = s.tagURI()
	}
	if ch := s.peek(0); ch != ' ' && !isEnd(ch) {
		s.fail("a tag holds %q", ch)
	}
	t.end = s.line
	return t
}

func (s *scanner) tagHandle() string {
	if s.peek(0) != '!' {
		s.fail("a tag handle does not start with !")
	}
	n := 1
	if s.peek(n) != ' ' {
		for isWord(s.peek(n)) {
			n++
		}
		if s.peek(n) != '!' {
			s.fail("a tag handle does not end with !")
		}
		n++
	}
	return string(s.take(n))
}

func (s *scanner) tagURI() string {
	var b strings.Builder
	for {
		ch := s.peek(0)
		if ch == '%' {
			s.escapedURI(&b)
			continue
		}
		if !(isWord(ch) || ch != 0 && strings.ContainsRune(";/?:@&=+$,_.!~*'()[]", ch) || ch == '#' && s.minor != 1) {
			break
		}
		b.WriteRune(ch)
		s.forward(1)
	}
	if b.Len() == 0 {
		s.fail("a tag has no name")
	}
	return b.String()
}

func (s *scanner) escapedURI(b *strings.Builder) {
	var raw []byte
	for s.peek(0) == '%' {
		s.forward(1)
		hi, lo := hexDigit(s.peek(0)), hexDigit(s.peek(1))
		if hi < 0 || lo < 0 {
			s.fail("a tag holds a bad %% escape")
		}
		raw = append(raw, byte(hi<<4|lo))
		s.forward(2)
	}
	if !utf8.Valid(raw) {
		s.fail("a tag holds a %% escape that is not UTF-8")
	}
	b.Write(raw)
}

func hexDigit(r rune) int {
	switch {
	case r >= '0' && r <= '9':
		return int(r - '0')
	case r >= 'a' && r <= 'f':
		return int(r-'a') + 10
	case r >= 'A' && r <= 'F':
		return int(r-'A') + 10
	}
	return -1
}

func (s *scanner) blockScalar() token {
	t := token{kind: tkScalar, line: s.line}
	folded := s.peek(0) == '>'
	s.forward(1)
	chomp, increment := s.blockHeader()
	s.restOfLine()
	least := s.indent + 1
	var breaks []rune
	var indent int
	if increment < 0 {
		var most int
		breaks, most = s.blockIndentation()
		indent = max(least, most)
	} else {
		least = max(least, 1)
		indent = least + increment - 1
		breaks = s.blockBreaks(indent)
	}
	var out []rune
	var br rune
	for s.column == indent && s.peek(0) != 0 {
		out = append(out, breaks...)
		leading := s.peek(0) != ' ' && s.peek(0) != '\t'
		n := 0
		for !isEnd(s.peek(n)) {
			n++
		}
		out = append(out, s.take(n)...)
		br = s.lineBreak()
		breaks = s.blockBreaks(indent)
		if least == 0 && s.column == 0 && (s.atMarker('-') || s.atMarker('.')) {
			break
		}
		if s.column != indent || s.peek(0) == 0 {
			break
		}
		if folded && br == '\n' && leading && s.peek(0) != ' ' && s.peek(0) != '\t' {
			if len(breaks) == 0 {
				out = append(out, ' ')
			}
		} else if br != 0 {
			out = append(out, br)
		}
	}
	if chomp != '-' && br != 0 {
		out = append(out, br)
	}
	if chomp == '+' {
		out = append(out, breaks...)
	} else if len(breaks) > 0 {
		s.toNextToken()
	}
	t.text, t.end = out, s.line
	return t
}

func (s *scanner) blockHeader() (chomp rune, increment int) {
	increment = -1
	digit := func() {
		if ch := s.peek(0); ch >= '0' && ch <= '9' {
			if ch == '0' {
				s.fail("the indentation of a text block is 0")
			}
			increment = int(ch - '0')
			s.forward(1)
		}
	}
	sign := func() {
		if ch := s.peek(0); ch == '+' || ch == '-' {
			chomp = ch
			s.forward(1)
		}
	}
	sign()
	digit()
	if chomp == 0 {
		sign()
	}
	if ch := s.peek(0); ch != ' ' && !isEnd(ch) {
		s.fail("a text block header holds %q", ch)
	}
	return chomp, increment
}

func (s *scanner) blockIndentation() (breaks []rune, most int) {
	first := -1
	for ch := s.peek(0); ch == ' ' || isBreak(ch); ch = s.peek(0) {
		if ch != ' ' {
			if first < 0 {
				first = s.column
			}
			breaks = append(breaks, s.lineBreak())
			continue
		}
		s.forward(1)
		most = max(most, s.column)
	}
	if first > 0 && most > first {
		s.fail("a text block line is indented more than the first one")
	}
	return breaks, most
}

func (s *scanner) blockBreaks(indent int) (breaks []rune) {
	for {
		for s.column < indent && s.peek(0) == ' ' {
			s.forward(1)
		}
		if !isBreak(s.peek(0)) {
			return breaks
		}
		breaks = append(breaks, s.lineBreak())
	}
}

var escapes = map[rune]rune{
	'0': 0, 'a': 7, 'b': 8, 't': 9, '\t': 9, 'n': 10, 'v': 11, 'f': 12, 'r': 13, 'e': 0x1b, ' ': ' ', '"': '"', '/': '/', '\\': '\\',
	'N': 0x85, '_': 0xa0, 'L': 0x2028, 'P': 0x2029,
}

func (s *scanner) quoted() token {
	t := token{kind: tkScalar, line: s.line}
	quote := s.peek(0)
	double := quote == '"'
	var out []rune
	s.forward(1)
	for {
		out = s.quotedText(out, double)
		if s.peek(0) == quote {
			break
		}
		out = s.quotedSpaces(out)
	}
	s.forward(1)
	t.text, t.end = out, s.line
	return t
}

func (s *scanner) quotedText(out []rune, double bool) []rune {
	for {
		n := 0
		for ch := s.peek(n); !isBlankEnd(ch) && ch != '\'' && ch != '"' && ch != '\\'; ch = s.peek(n) {
			n++
		}
		out = append(out, s.take(n)...)
		ch := s.peek(0)
		switch {
		case !double && ch == '\'' && s.peek(1) == '\'':
			out = append(out, '\'')
			s.forward(2)
		case double && ch == '\'', !double && (ch == '"' || ch == '\\'):
			out = append(out, ch)
			s.forward(1)
		case double && ch == '\\':
			s.forward(1)
			out = s.escape(out)
		default:
			return out
		}
	}
}

func (s *scanner) escape(out []rune) []rune {
	ch := s.peek(0)
	if r, ok := escapes[ch]; ok && ch != 0 {
		s.forward(1)
		return append(out, r)
	}
	n := 0
	switch ch {
	case 'x':
		n = 2
	case 'u':
		n = 4
	case 'U':
		n = 8
	default:
		if isBreak(ch) {
			s.lineBreak()
			return s.quotedBreaks(out)
		}
		s.fail("unknown escape %q in a quoted text", ch)
	}
	s.forward(1)
	code := int64(0)
	for i := range n {
		d := hexDigit(s.peek(i))
		if d < 0 {
			s.fail("an escape in a quoted text needs %d hex digits", n)
		}
		code = code<<4 | int64(d)
	}
	s.forward(n)
	return append(out, rune(min(code, utf8.MaxRune+1)))
}

func (s *scanner) quotedSpaces(out []rune) []rune {
	n := 0
	for s.peek(n) == ' ' || s.peek(n) == '\t' {
		n++
	}
	blanks := s.take(n)
	ch := s.peek(0)
	if ch == 0 {
		s.fail("a quoted text is not closed")
	}
	if !isBreak(ch) {
		return append(out, blanks...)
	}
	br := s.lineBreak()
	before := len(out)
	if br != '\n' {
		out = append(out, br)
	}
	out = s.quotedBreaks(out)
	if len(out) == before {
		out = append(out, ' ')
	}
	return out
}

func (s *scanner) quotedBreaks(out []rune) []rune {
	for {
		if s.atMarker('-') || s.atMarker('.') {
			s.fail("a document marker inside a quoted text")
		}
		for s.peek(0) == ' ' || s.peek(0) == '\t' {
			s.forward(1)
		}
		br := s.lineBreak()
		if br == 0 {
			return out
		}
		out = append(out, br)
	}
}

func (s *scanner) plain() token {
	t := token{kind: tkScalar, plain: true, line: s.line, end: s.line}
	indent := s.indent + 1
	flow := len(s.flow) > 0
	var out, gap []rune
	for {
		if s.peek(0) == '#' {
			break
		}
		n := 0
		var ch rune
		for {
			ch = s.peek(n)
			if ch == ':' && !isBlankEnd(s.peek(n+1)) || ch == '?' && s.minor != 1 {
				n++
				continue
			}
			if isBlankEnd(ch) || !flow && ch == ':' || flow && strings.ContainsRune(",:?[]{}", ch) {
				break
			}
			n++
		}
		if n == 0 {
			break
		}
		s.allowKey = false
		out = append(append(out, gap...), s.take(n)...)
		t.end = s.line
		gap = s.plainSpaces()
		if len(gap) == 0 || s.peek(0) == '#' || !flow && s.column < indent {
			break
		}
	}
	t.text = out
	return t
}

func (s *scanner) plainSpaces() []rune {
	n := 0
	for s.peek(n) == ' ' {
		n++
	}
	blanks := s.take(n)
	if !isBreak(s.peek(0)) {
		return blanks
	}
	br := s.lineBreak()
	s.allowKey = true
	if s.atMarker('-') || s.atMarker('.') {
		return nil
	}
	var breaks []rune
	for ch := s.peek(0); ch == ' ' || isBreak(ch); ch = s.peek(0) {
		if ch == ' ' {
			s.forward(1)
			continue
		}
		breaks = append(breaks, s.lineBreak())
		if s.atMarker('-') || s.atMarker('.') {
			return nil
		}
	}
	switch {
	case br != '\n':
		return append([]rune{br}, breaks...)
	case len(breaks) == 0:
		return []rune{' '}
	}
	return breaks
}
