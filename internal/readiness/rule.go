package readiness

import (
	"regexp"
	"slices"
	"strings"
)

type Reach struct {
	Hosts    []string
	Fixed    bool
	Whole    bool
	Patterns []string
	Known    bool
}

var ruleToken = regexp.MustCompile("^\\s*(&&|\\|\\||!|\\(|\\)|[A-Za-z]+\\s*\\((?:`[^`]*`|\"(?:[^\"\\\\]|\\\\.)*\"|[^)`\"])*\\))")

type ruleRead struct {
	tokens []string
	at     int
	bad    bool
}

func (p *ruleRead) next() string {
	if p.at < len(p.tokens) {
		return p.tokens[p.at]
	}
	return ""
}

func (p *ruleRead) either() Reach {
	out := p.both()
	for p.next() == "||" {
		p.at++
		more := p.both()
		out = Reach{Hosts: joined(out.Hosts, more.Hosts), Fixed: out.Fixed && more.Fixed, Whole: out.Whole && more.Whole, Patterns: append(out.Patterns, more.Patterns...)}
	}
	return out
}

func (p *ruleRead) both() Reach {
	out := p.one()
	for p.next() == "&&" {
		p.at++
		more := p.one()
		out = Reach{Hosts: joined(out.Hosts, more.Hosts), Fixed: out.Fixed || more.Fixed, Patterns: append(out.Patterns, more.Patterns...)}
	}
	return out
}

func (p *ruleRead) one() Reach {
	word := p.next()
	p.at++
	switch word {
	case "!":
		p.one()
		return Reach{}
	case "(":
		out := p.either()
		if p.next() != ")" {
			p.bad = true
		}
		p.at++
		return out
	case "", ")", "&&", "||":
		p.bad = true
		return Reach{}
	}
	name, args, _ := strings.Cut(word, "(")
	var values []string
	for _, m := range quoted.FindAllStringSubmatch(strings.TrimSuffix(args, ")"), -1) {
		values = append(values, m[1]+m[2])
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "host", "hostheader", "hostsni":
		out := Reach{Fixed: len(values) > 0, Whole: len(values) > 0}
		for _, v := range values {
			v = CleanHost(v)
			if v == "" || strings.Contains(v, "*") {
				out.Fixed, out.Whole = false, false
				out.Patterns = append(out.Patterns, wildcard(v))
				continue
			}
			out.Hosts = append(out.Hosts, v)
		}
		return out
	case "hostregexp", "hostsniregexp":
		return Reach{Patterns: values}
	}
	return Reach{}
}

func wildcard(host string) string {
	if host == "" || host == "*" {
		return ".*"
	}
	return "^" + strings.ReplaceAll(regexp.QuoteMeta(host), `\*`, `.+`) + "$"
}

func joined(a, b []string) []string {
	out := slices.Clone(a)
	for _, x := range b {
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

func CleanHost(name string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
}

func ReachOf(rule string) Reach {
	p := &ruleRead{}
	for rest := rule; strings.TrimSpace(rest) != ""; {
		m := ruleToken.FindStringSubmatchIndex(rest)
		if m == nil || len(p.tokens) > 500 {
			p.bad = true
			break
		}
		p.tokens = append(p.tokens, strings.TrimSpace(rest[m[2]:m[3]]))
		rest = rest[m[1]:]
	}
	if len(p.tokens) == 0 {
		return Reach{}
	}
	if !p.bad {
		if out := p.either(); !p.bad && p.at == len(p.tokens) {
			out.Known = true
			return out
		}
	}
	return Reach{Hosts: cleaned(HostsOf(rule))}
}

func cleaned(list []string) (out []string) {
	for _, h := range list {
		if h = CleanHost(h); h != "" {
			out = joined(out, []string{h})
		}
	}
	return out
}

func (r Reach) May(host string) bool {
	if slices.Contains(r.Hosts, host) {
		return true
	}
	if r.Fixed {
		return false
	}
	if !r.Known || len(r.Patterns) == 0 || host == "" {
		return true
	}
	return slices.ContainsFunc(r.Patterns, func(p string) bool {
		re, err := regexp.Compile("(?i)" + p)
		return err != nil || re.MatchString(host)
	})
}
