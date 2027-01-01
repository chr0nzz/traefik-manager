package readiness

import (
	"regexp"
	"slices"
	"strings"
)

type Reach struct {
	Hosts    []string
	Patterns []string
	Any      bool
	Part     bool
	Whole    bool
}

var plainHost = regexp.MustCompile(`^[a-z0-9._-]+$`)

var below = regexp.MustCompile(`^/[A-Za-z0-9._~-][A-Za-z0-9._~/-]*$`)

var oldTemplate = regexp.MustCompile(`\{\s*[A-Za-z]`)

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
		out = Reach{Hosts: joined(out.Hosts, more.Hosts), Patterns: append(out.Patterns, more.Patterns...), Any: out.Any || more.Any, Part: out.Part && more.Part, Whole: out.Whole && more.Whole}
	}
	return out
}

func (p *ruleRead) both() Reach {
	out := p.one()
	for p.next() == "&&" {
		p.at++
		more, tight := p.one(), out
		if !out.Plain() && (more.Plain() || out.Any) {
			tight = more
		}
		out = Reach{Hosts: joined(out.Hosts, more.Hosts), Patterns: tight.Patterns, Any: tight.Any, Part: out.Part || more.Part}
	}
	return out
}

func (p *ruleRead) one() Reach {
	word := p.next()
	p.at++
	switch word {
	case "!":
		return Reach{Hosts: p.one().Hosts, Any: true}
	case "(":
		out := p.either()
		if p.next() != ")" {
			p.bad = true
		}
		p.at++
		return out
	case "", ")", "&&", "||":
		p.bad = true
		return Reach{Any: true}
	}
	name, args, _ := strings.Cut(word, "(")
	var values []string
	for _, m := range quoted.FindAllStringSubmatch(strings.TrimSuffix(args, ")"), -1) {
		values = append(values, m[1]+m[2])
	}
	out := Reach{Any: len(values) == 0}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "host", "hostsni":
		for _, v := range values {
			switch v = CleanHost(v); {
			case plainHost.MatchString(v):
				out.Hosts = joined(out.Hosts, []string{v})
			case strings.Contains(v, "*"):
				out.Patterns = append(out.Patterns, wildcard(v))
			default:
				out.Any = true
			}
		}
		out.Whole = out.Plain()
		return out
	case "path", "pathprefix":
		return Reach{Any: true, Part: len(values) > 0 && !slices.ContainsFunc(values, func(v string) bool { return !below.MatchString(v) })}
	case "hostregexp", "hostsniregexp":
		for _, v := range values {
			if _, err := regexp.Compile(v); err != nil || oldTemplate.MatchString(v) {
				out.Any = true
			}
			out.Patterns = append(out.Patterns, v)
		}
		return out
	}
	return Reach{Any: true}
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
	if len(p.tokens) > 0 && !p.bad {
		if out := p.either(); !p.bad && p.at == len(p.tokens) {
			return out
		}
	}
	return Reach{Hosts: cleaned(HostsOf(rule)), Any: true}
}

func cleaned(list []string) (out []string) {
	for _, h := range list {
		if h = CleanHost(h); h != "" {
			out = joined(out, []string{h})
		}
	}
	return out
}

func (r Reach) Plain() bool { return !r.Any && len(r.Patterns) == 0 && len(r.Hosts) > 0 }

func (r Reach) May(host string) bool {
	return r.Any || slices.Contains(r.Hosts, host) || slices.ContainsFunc(r.Patterns, func(p string) bool {
		re, err := regexp.Compile("(?i)" + p)
		return err != nil || re.MatchString(host)
	})
}
