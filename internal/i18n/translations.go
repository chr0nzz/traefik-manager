package i18n

import (
	"errors"
	"os"
	"regexp"
	"strings"
)

type Translations struct {
	cat    *catalog
	plural func(n int64) (int64, error)
}

var Null = &Translations{}

func (c *Catalogs) For(tag string) *Translations {
	tag = c.Normalize(tag)
	if tag == "" || tag == DefaultTag {
		return Null
	}
	id := CatalogIdentifier(tag)
	c.mu.Lock()
	if t, ok := c.trans[id]; ok {
		c.mu.Unlock()
		return t
	}
	c.mu.Unlock()
	t := c.load(id)
	c.mu.Lock()
	c.trans[id] = t
	c.mu.Unlock()
	return t
}

func (c *Catalogs) load(identifier string) *Translations {
	for _, cand := range expand(identifier) {
		if !c.hasPO(cand) {
			continue
		}
		f, err := os.Open(c.poPath(cand))
		if err != nil {
			return Null
		}
		cat, err := parseCatalog(f)
		f.Close()
		if err != nil {
			return Null
		}
		t := &Translations{cat: cat, plural: pluralFunc(cat.header)}
		c.dropUntranslatedPlurals(cat)
		return t
	}
	return Null
}

func (c *Catalogs) dropUntranslatedPlurals(cat *catalog) {
	sources := c.template().plurals
	for key, forms := range cat.plural {
		src, ok := sources[key]
		if !ok {
			continue
		}
		same := true
		for i, v := range forms {
			if v != src[min(i, 1)] {
				same = false
				break
			}
		}
		if same {
			delete(cat.plural, key)
		}
	}
}

var pluralHeader = regexp.MustCompile(`(?im)^plural-forms:(.*)$`)

func pluralFunc(header string) func(int64) (int64, error) {
	expr := "(n != 1)"
	if m := pluralHeader.FindStringSubmatch(header); m != nil {
		for _, part := range strings.Split(m[1], ";") {
			k, v, ok := strings.Cut(part, "=")
			if ok && strings.TrimSpace(strings.ToLower(k)) == "plural" {
				expr = strings.TrimSpace(v)
			}
		}
	}
	ev, err := compilePlural(expr)
	if err != nil {
		return func(n int64) (int64, error) { return 0, err }
	}
	return ev
}

func (t *Translations) Gettext(msgid string) string {
	if t.cat != nil {
		if s, ok := t.cat.singular[msgid]; ok {
			return named(s)
		}
	}
	return named(msgid)
}

func (t *Translations) PGettext(ctx, msgid string) string {
	if t.cat != nil {
		if s, ok := t.cat.singular[ctxKey(ctx, msgid)]; ok {
			return s
		}
	}
	return msgid
}

func (t *Translations) ngettext(key, singular, pluralID string, n int64) (string, error) {
	if t.cat != nil {
		if forms, ok := t.cat.plural[key]; ok {
			idx, err := t.plural(n)
			if err != nil {
				return "", err
			}
			if s, ok := forms[int(idx)]; ok {
				return s, nil
			}
		}
	}
	if n == 1 {
		return singular, nil
	}
	return pluralID, nil
}

func (t *Translations) NGettext(singular, pluralID string, n int64) (string, error) {
	return t.ngettext(singular, singular, pluralID, n)
}

func (t *Translations) NPGettext(ctx, singular, pluralID string, n int64) (string, error) {
	return t.ngettext(ctxKey(ctx, singular), singular, pluralID, n)
}

var errPlural = errors.New("plural forms expression error")

type pluralParser struct {
	toks []string
	pos  int
}

var pluralTok = regexp.MustCompile(`\s*(\d+|n|&&|\|\||==|!=|<=|>=|[<>!?:%*/+\-()])`)

func compilePlural(expr string) (func(int64) (int64, error), error) {
	expr = strings.TrimSpace(expr)
	if len(expr) > 1000 {
		return nil, errPlural
	}
	var toks []string
	rest := expr
	for strings.TrimSpace(rest) != "" {
		m := pluralTok.FindStringSubmatchIndex(rest)
		if m == nil || m[0] != 0 {
			return nil, errPlural
		}
		toks = append(toks, rest[m[2]:m[3]])
		rest = rest[m[1]:]
	}
	p := &pluralParser{toks: toks}
	node, err := p.ternary()
	if err != nil || p.pos != len(toks) {
		return nil, errPlural
	}
	return func(n int64) (int64, error) { return node(n) }, nil
}

type pnode func(n int64) (int64, error)

func (p *pluralParser) peek() string {
	if p.pos < len(p.toks) {
		return p.toks[p.pos]
	}
	return ""
}

func (p *pluralParser) ternary() (pnode, error) {
	cond, err := p.binary(0)
	if err != nil {
		return nil, err
	}
	if p.peek() != "?" {
		return cond, nil
	}
	p.pos++
	a, err := p.ternary()
	if err != nil {
		return nil, err
	}
	if p.peek() != ":" {
		return nil, errPlural
	}
	p.pos++
	b, err := p.ternary()
	if err != nil {
		return nil, err
	}
	return func(n int64) (int64, error) {
		c, err := cond(n)
		if err != nil {
			return 0, err
		}
		if c != 0 {
			return a(n)
		}
		return b(n)
	}, nil
}

var precedence = []map[string]bool{
	{"||": true},
	{"&&": true},
	{"==": true, "!=": true},
	{"<": true, ">": true, "<=": true, ">=": true},
	{"+": true, "-": true},
	{"*": true, "/": true, "%": true},
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

func (p *pluralParser) binary(level int) (pnode, error) {
	if level == len(precedence) {
		return p.unary()
	}
	left, err := p.binary(level + 1)
	if err != nil {
		return nil, err
	}
	for precedence[level][p.peek()] {
		op := p.peek()
		p.pos++
		right, err := p.binary(level + 1)
		if err != nil {
			return nil, err
		}
		l, r := left, right
		left = func(n int64) (int64, error) {
			a, err := l(n)
			if err != nil {
				return 0, err
			}
			if op == "||" && a != 0 {
				return 1, nil
			}
			if op == "&&" && a == 0 {
				return 0, nil
			}
			b, err := r(n)
			if err != nil {
				return 0, err
			}
			switch op {
			case "||", "&&":
				return b2i(b != 0), nil
			case "==":
				return b2i(a == b), nil
			case "!=":
				return b2i(a != b), nil
			case "<":
				return b2i(a < b), nil
			case ">":
				return b2i(a > b), nil
			case "<=":
				return b2i(a <= b), nil
			case ">=":
				return b2i(a >= b), nil
			case "+":
				return a + b, nil
			case "-":
				return a - b, nil
			case "*":
				return a * b, nil
			case "/", "%":
				if b == 0 {
					return 0, errPlural
				}
				q, m := a/b, a%b
				if m != 0 && (m < 0) != (b < 0) {
					q--
					m += b
				}
				if op == "/" {
					return q, nil
				}
				return m, nil
			}
			return 0, errPlural
		}
	}
	return left, nil
}

func (p *pluralParser) unary() (pnode, error) {
	switch t := p.peek(); t {
	case "!":
		p.pos++
		inner, err := p.unary()
		if err != nil {
			return nil, err
		}
		return func(n int64) (int64, error) {
			v, err := inner(n)
			return b2i(v == 0), err
		}, nil
	case "(":
		p.pos++
		inner, err := p.ternary()
		if err != nil || p.peek() != ")" {
			return nil, errPlural
		}
		p.pos++
		return inner, nil
	case "n":
		p.pos++
		return func(n int64) (int64, error) { return n, nil }, nil
	case "":
		return nil, errPlural
	default:
		var v int64
		for _, ch := range t {
			if ch < '0' || ch > '9' {
				return nil, errPlural
			}
			v = v*10 + int64(ch-'0')
		}
		p.pos++
		return func(int64) (int64, error) { return v, nil }, nil
	}
}
