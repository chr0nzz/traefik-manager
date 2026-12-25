package policy

import (
	_ "embed"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

//go:embed policy.txt
var table string

const (
	Public      = "public"
	Login       = "login"
	CSRF        = "csrf"
	SessionOnly = "session_only"
	LimitPrefix = "limit:"

	FlagPasswordChangeExempt = "pwchange-exempt"
	FlagInlineCSRF           = "inline-csrf"
	FlagInlineAuth           = "inline-auth"
	FlagInlineAPIKey         = "inline-apikey"
)

type Policy struct {
	Method   string
	Rule     string
	Endpoint string
	Checks   []string
	Flags    []string
}

func (p *Policy) Has(check string) bool {
	for _, c := range p.Checks {
		if c == check {
			return true
		}
	}
	return false
}

func (p *Policy) Flag(flag string) bool {
	for _, f := range p.Flags {
		if f == flag {
			return true
		}
	}
	return false
}

func (p *Policy) Limits() []string {
	var out []string
	for _, c := range p.Checks {
		if strings.HasPrefix(c, LimitPrefix) {
			out = append(out, strings.TrimPrefix(c, LimitPrefix))
		}
	}
	return out
}

type kind int

const (
	kindStatic kind = iota
	kindInt
	kindString
	kindPath
)

type part struct {
	kind kind
	text string
	name string
}

type rule struct {
	text     string
	parts    []part
	policies map[string]*Policy
}

type Table struct {
	all   []*Policy
	rules []*rule
}

var std *Table

func init() {
	t, err := Parse(table)
	if err != nil {
		panic(err)
	}
	std = t
}

func Default() *Table { return std }

func Parse(text string) (*Table, error) {
	t := &Table{}
	byRule := map[string]*rule{}
	for n, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 5 {
			return nil, fmt.Errorf("policy line %d: want 5 fields, got %d", n+1, len(f))
		}
		p := &Policy{Method: f[0], Rule: f[1], Endpoint: f[2], Checks: strings.Split(f[3], ",")}
		if f[4] != "-" {
			p.Flags = strings.Split(f[4], ",")
		}
		if p.Has(Public) == p.Has(Login) {
			return nil, fmt.Errorf("policy line %d: needs exactly one of public and login", n+1)
		}
		for _, c := range p.Checks {
			switch {
			case c == Public, c == Login, c == CSRF, c == SessionOnly, strings.HasPrefix(c, LimitPrefix) && len(c) > len(LimitPrefix):
			default:
				return nil, fmt.Errorf("policy line %d: unknown check %q", n+1, c)
			}
		}
		r := byRule[p.Rule]
		if r == nil {
			parts, err := parseRule(p.Rule)
			if err != nil {
				return nil, fmt.Errorf("policy line %d: %w", n+1, err)
			}
			r = &rule{text: p.Rule, parts: parts, policies: map[string]*Policy{}}
			byRule[p.Rule] = r
			t.rules = append(t.rules, r)
		}
		if r.policies[p.Method] != nil {
			return nil, fmt.Errorf("policy line %d: duplicate %s %s", n+1, p.Method, p.Rule)
		}
		r.policies[p.Method] = p
		t.all = append(t.all, p)
	}
	return t, nil
}

func parseRule(s string) ([]part, error) {
	if !strings.HasPrefix(s, "/") {
		return nil, fmt.Errorf("rule %q does not start with /", s)
	}
	if s == "/" {
		return nil, nil
	}
	var parts []part
	for _, seg := range strings.Split(s[1:], "/") {
		if strings.HasPrefix(seg, "<") && strings.HasSuffix(seg, ">") {
			inner := seg[1 : len(seg)-1]
			conv, name, ok := strings.Cut(inner, ":")
			if !ok {
				conv, name = "string", inner
			}
			var k kind
			switch conv {
			case "string":
				k = kindString
			case "int":
				k = kindInt
			case "path":
				k = kindPath
			default:
				return nil, fmt.Errorf("rule %q: unsupported converter %q", s, conv)
			}
			parts = append(parts, part{kind: k, name: name})
			continue
		}
		if strings.ContainsAny(seg, "<>") {
			return nil, fmt.Errorf("rule %q: converter inside a segment", s)
		}
		parts = append(parts, part{kind: kindStatic, text: seg})
	}
	return parts, nil
}

func (t *Table) All() []*Policy { return t.all }

func matchParts(parts []part, segs []string, vars map[string]string) bool {
	if len(parts) == 0 {
		return len(segs) == 0
	}
	p := parts[0]
	if p.kind == kindPath {
		for end := len(segs); end >= 1; end-- {
			value := strings.Join(segs[:end], "/")
			if value == "" || value[0] == '/' || strings.Contains(value, "\n") {
				continue
			}
			if matchParts(parts[1:], segs[end:], vars) {
				vars[p.name] = value
				return true
			}
		}
		return false
	}
	if len(segs) == 0 {
		return false
	}
	s := segs[0]
	switch p.kind {
	case kindStatic:
		if s != p.text {
			return false
		}
	case kindString:
		if s == "" {
			return false
		}
	case kindInt:
		if s == "" {
			return false
		}
		for _, r := range s {
			if !unicode.IsDigit(r) {
				return false
			}
		}
	}
	if !matchParts(parts[1:], segs[1:], vars) {
		return false
	}
	if p.kind != kindStatic {
		vars[p.name] = s
	}
	return true
}

type Match struct {
	Rule   string
	Policy *Policy
	Vars   map[string]string
}

type candidate struct {
	r    *rule
	vars map[string]string
}

func (t *Table) candidates(path string) []candidate {
	var segs []string
	if path != "/" {
		segs = strings.Split(path[1:], "/")
	}
	var out []candidate
	for _, r := range t.rules {
		vars := map[string]string{}
		if matchParts(r.parts, segs, vars) {
			out = append(out, candidate{r, vars})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return less(out[i].r.parts, out[j].r.parts) })
	return out
}

func less(a, b []part) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i].kind != b[i].kind {
			return a[i].kind < b[i].kind
		}
	}
	return len(a) < len(b)
}

func Normalize(path string) string {
	if path == "" {
		return ""
	}
	return "/" + strings.TrimLeft(path, "/")
}

func (t *Table) Lookup(method, path string) (Match, bool) {
	path = Normalize(path)
	if path == "" {
		return Match{}, false
	}
	cands := t.candidates(path)
	if m, ok := find(cands, method); ok {
		return m, true
	}
	if len(cands) > 0 {
		return Match{Rule: cands[0].r.text}, true
	}
	if merged := MergeSlashes(path); merged != path {
		if mc := t.candidates(merged); len(mc) > 0 {
			return Match{Rule: mc[0].r.text}, true
		}
	}
	return Match{}, false
}

func find(cands []candidate, method string) (Match, bool) {
	if method == "HEAD" {
		method = "GET"
	}
	for _, c := range cands {
		if p := c.r.policies[method]; p != nil {
			return Match{Rule: c.r.text, Policy: p, Vars: c.vars}, true
		}
	}
	return Match{}, false
}

type Outcome int

const (
	NotFound Outcome = iota
	Found
	Redirect
	WrongMethod
	Options
)

type Resolution struct {
	Outcome Outcome
	Path    string
	Allow   []string
	Exempt  bool
}

func (t *Table) Resolve(method, path string) Resolution {
	path = Normalize(path)
	if path == "" {
		return Resolution{}
	}
	merged := MergeSlashes(path)
	direct, other := t.candidates(path), []candidate(nil)
	if merged != path {
		other = t.candidates(merged)
	}
	if method == "OPTIONS" {
		switch {
		case len(direct) > 0:
			return Resolution{Outcome: Options, Path: path, Allow: allowed(direct, other), Exempt: exempt(direct[0])}
		case len(other) > 0:
			return Resolution{Outcome: Redirect, Path: merged}
		}
		return Resolution{Path: path}
	}
	if _, ok := find(direct, method); ok {
		return Resolution{Outcome: Found, Path: path}
	}
	if _, ok := find(other, method); ok {
		return Resolution{Outcome: Redirect, Path: merged}
	}
	if len(direct)+len(other) > 0 {
		return Resolution{Outcome: WrongMethod, Path: path, Allow: allowed(direct, other)}
	}
	return Resolution{Path: path}
}

func allowed(lists ...[]candidate) []string {
	set := map[string]bool{"OPTIONS": true}
	for _, l := range lists {
		for _, c := range l {
			for m := range c.r.policies {
				set[m] = true
				if m == "GET" {
					set["HEAD"] = true
				}
			}
		}
	}
	out := make([]string, 0, len(set))
	for m := range set {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

func exempt(c candidate) bool {
	for _, p := range c.r.policies {
		if p.Flag(FlagPasswordChangeExempt) {
			return true
		}
	}
	return false
}

var multiSlash = regexp.MustCompile(`/{2,}`)

func MergeSlashes(path string) string { return multiSlash.ReplaceAllString(path, "/") }

func (t *Table) Methods(rulePath string) []string {
	for _, r := range t.rules {
		if r.text == rulePath {
			out := make([]string, 0, len(r.policies))
			for m := range r.policies {
				out = append(out, m)
			}
			sort.Strings(out)
			return out
		}
	}
	return nil
}
