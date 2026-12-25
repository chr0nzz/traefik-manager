package secreturl

import (
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

var SecretURLKinds = []string{"discord", "slack", "ntfy", "generic", "unifiedpush"}

var URLKinds = []string{"discord", "slack", "ntfy", "generic", "gotify", "unifiedpush"}

func In(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func OrEmpty(v any) string {
	if !settings.Truthy(v) {
		return ""
	}
	return settings.PyStr(v)
}

func host(netloc string) string {
	return netloc[strings.LastIndex(netloc, "@")+1:]
}

func MaskChannelURL(kind any, url any) any {
	if !settings.Truthy(url) {
		return url
	}
	u, isStr := url.(string)
	if !isStr {
		return "***"
	}
	p, err := pyurl.Parse(u)
	if err != nil || pyurl.OpenLogin(u) {
		return "***"
	}
	if k, ok := kind.(string); ok && In(SecretURLKinds, k) {
		if p.Scheme == "" || p.Netloc == "" {
			return "***"
		}
		return p.Scheme + "://" + host(p.Netloc) + "/***"
	}
	if p.Netloc == "" && strings.Contains(u, "@") {
		return "***"
	}
	m := p
	if strings.Contains(p.Netloc, "@") {
		m.Netloc = "***@" + host(p.Netloc)
	}
	if p.Query != "" {
		m.Query = "***"
	}
	if p.Fragment != "" {
		m.Fragment = "***"
	}
	if m == p {
		return u
	}
	return pyurl.Unsplit(m)
}

func MaskCredentials(v any) string { return pyurl.MaskLogin(OrEmpty(v)) }

func Kept(incoming string, stored any, masked any) (string, bool) {
	incoming = settings.PyStrip(incoming)
	if !strings.Contains(incoming, "***") {
		return incoming, false
	}
	if m, ok := masked.(string); ok && m == incoming {
		return settings.PyStrip(OrEmpty(stored)), false
	}
	return incoming, true
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < 32 || r == 127 {
			return true
		}
	}
	return false
}

func Same(av, bv any) bool {
	a, b := settings.PyStrip(OrEmpty(av)), settings.PyStrip(OrEmpty(bv))
	if hasControl(a + b) {
		return a == b
	}
	l, err := pyurl.Parse(a)
	if err != nil {
		return a == b
	}
	r, err := pyurl.Parse(b)
	if err != nil {
		return a == b
	}
	return l.Scheme == r.Scheme && pyurl.PyLower(l.Netloc) == pyurl.PyLower(r.Netloc) &&
		strings.TrimRight(l.Path, "/") == strings.TrimRight(r.Path, "/") && l.Query == r.Query && l.Fragment == r.Fragment
}

func SameGitRemote(a, b string) bool {
	a = strings.TrimRight(settings.PyStrip(a), "/")
	b = strings.TrimRight(settings.PyStrip(b), "/")
	return a != "" && b != "" && pyurl.PyLower(a) == pyurl.PyLower(b)
}

func SecretMoved(sent bool, storedSecret any, newDest, oldDest any) bool {
	return !sent && settings.Truthy(storedSecret) && settings.PyStrip(OrEmpty(newDest)) != "" && !Same(newDest, oldDest)
}

func SameAPIOrigin(a, b string) bool {
	a, b = settings.PyStrip(a), settings.PyStrip(b)
	if a != "" && a == b {
		return true
	}
	left, err := pyurl.Parse(a)
	if err != nil {
		return false
	}
	right, err := pyurl.Parse(b)
	if err != nil {
		return false
	}
	lp, lHas, err := left.Port()
	if err != nil {
		return false
	}
	rp, rHas, err := right.Port()
	if err != nil {
		return false
	}
	lh, lok := left.Hostname()
	rh, rok := right.Hostname()
	if left.Scheme == "" || !lok || right.Scheme == "" || !rok {
		return false
	}
	defaults := map[string]int{"http": 80, "https": 443}
	port := func(scheme string, p int, has bool) (int, bool) {
		if has && p != 0 {
			return p, true
		}
		d, ok := defaults[strings.ToLower(scheme)]
		return d, ok
	}
	l, lset := port(left.Scheme, lp, lHas)
	r, rset := port(right.Scheme, rp, rHas)
	return strings.EqualFold(left.Scheme, right.Scheme) && pyurl.PyLower(lh) == pyurl.PyLower(rh) && lset == rset && l == r &&
		strings.TrimRight(left.Path, "/") == strings.TrimRight(right.Path, "/")
}
