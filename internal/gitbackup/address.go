package gitbackup

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/reach"
)

type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

var schemes = []string{"https://", "http://", "ssh://", "git://"}

var defaultPorts = map[string]int{"https": 443, "http": 80, "ssh": 22, "git": 9418}

func ValidURL(raw string) bool {
	low := strings.ToLower(strings.TrimSpace(raw))
	for _, s := range schemes {
		if strings.HasPrefix(low, s) {
			return true
		}
	}
	return false
}

func wordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) }

func keepRunes(s, extra string) string {
	return strings.Map(func(r rune) rune {
		if wordRune(r) || strings.ContainsRune(extra, r) {
			return r
		}
		return -1
	}, s)
}

func SafeBranch(branch string) string {
	branch = keepRunes(strings.TrimSpace(branch), "./-")
	if branch == "" || strings.HasPrefix(branch, "-") {
		return "main"
	}
	return branch
}

func branchRef(branch string) string {
	return "refs/heads/" + strings.TrimPrefix(SafeBranch(branch), "refs/heads/")
}

func (rem Remote) ref() (string, bool) {
	if !rem.ExactBranch {
		return branchRef(rem.Branch), true
	}
	name := strings.TrimPrefix(strings.TrimSpace(rem.Branch), "refs/heads/")
	ok := name != "" && name != "@" && utf8.ValidString(name) && !strings.HasPrefix(name, "-") && !strings.HasSuffix(name, ".") &&
		!strings.Contains(name, "..") && !strings.Contains(name, "@{") && !strings.ContainsAny(name, "~^:?*[\\") && strings.IndexFunc(name, func(r rune) bool { return r <= ' ' || r == 0x7f }) < 0
	for _, part := range strings.Split(name, "/") {
		ok = ok && part != "" && !strings.HasPrefix(part, ".") && !strings.HasSuffix(part, ".lock")
	}
	return "refs/heads/" + name, ok
}

func AgentBranch(set, name, id string) string {
	branch := strings.TrimSpace(set)
	if branch == "" {
		var b strings.Builder
		gap := false
		for _, r := range pyurl.PyLower(strings.TrimSpace(name)) {
			if wordRune(r) || r == '.' || r == '-' {
				b.WriteRune(r)
				gap = false
				continue
			}
			if !gap {
				b.WriteByte('-')
			}
			gap = true
		}
		branch = strings.Trim(b.String(), "-")
	}
	if branch == "" {
		short := []rune(id)
		if len(short) > 8 {
			short = short[:8]
		}
		branch = "agent-" + string(short)
	}
	return SafeBranch(branch)
}

func SameRemote(a, b string) bool {
	norm := func(raw string) (pyurl.Split, string, bool) {
		raw = strings.TrimRight(strings.TrimSpace(raw), "/")
		if raw == "" {
			return pyurl.Split{}, "", false
		}
		u, err := pyurl.Parse(raw)
		if err != nil {
			return pyurl.Split{}, raw, true
		}
		at := strings.LastIndexByte(u.Netloc, '@')
		u.Netloc = u.Netloc[:at+1] + pyurl.PyLower(u.Netloc[at+1:])
		return u, raw, true
	}
	l, lraw, ok1 := norm(a)
	r, rraw, ok2 := norm(b)
	if !ok1 || !ok2 {
		return false
	}
	return lraw == rraw || (l.Netloc != "" && l == r)
}

func authority(raw string) (string, bool) {
	_, rest, ok := strings.Cut(raw, "://")
	if !ok {
		return "", false
	}
	a, _, _ := strings.Cut(rest, "/")
	return a, true
}

func spaceOrControl(r rune) bool { return r <= ' ' || r == 0x7f || unicode.IsSpace(r) }

func plainAuthority(raw string) bool {
	a, _ := authority(raw)
	return strings.Count(a, "@") <= 1 && !strings.ContainsAny(a, "#?\\") && strings.IndexFunc(a, spaceOrControl) < 0
}

var bracketed = regexp.MustCompile(`^\[[0-9A-Fa-f:.]+\](?::[0-9]+)?$`)

func askpassTarget(raw string) (string, string, bool) {
	scheme, rest, ok := strings.Cut(strings.TrimSpace(raw), "://")
	if !ok || scheme == "" {
		return "", "", false
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	host := rest[strings.LastIndexByte(rest, '@')+1:]
	if host == "" || strings.ContainsAny(host, "'\"\\$`*?") || strings.IndexFunc(host, unicode.IsSpace) >= 0 {
		return "", "", false
	}
	if strings.ContainsAny(host, "[]") && !bracketed.MatchString(host) {
		return "", "", false
	}
	return strings.ToLower(scheme), strings.ToLower(host), true
}

type route struct {
	config []string
	env    []string
}

type target struct {
	scheme, host string
	port         int
}

func parseTarget(raw string) (target, bool) {
	u, err := pyurl.Parse(raw)
	if err != nil {
		return target{}, false
	}
	host, ok := u.Hostname()
	port, set, err := u.Port()
	if !ok || err != nil || !plainAuthority(raw) || strings.Contains(host, "%") {
		return target{}, false
	}
	def, known := defaultPorts[u.Scheme]
	if !known {
		return target{}, false
	}
	if !set || port == 0 {
		port = def
	}
	return target{u.Scheme, host, port}, true
}

func (r *Runner) resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a}, nil
	}
	if !asciiHost(host) {
		return nil, errors.New("host name is not plain ASCII")
	}
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	return r.resolver().LookupNetIP(ctx, "ip", host)
}

func asciiHost(host string) bool {
	for i := 0; i < len(host); i++ {
		if host[i] >= 0x80 || host[i] <= ' ' || host[i] == 0x7f || host[i] == '%' {
			return false
		}
	}
	return host != ""
}

func shown(a netip.Addr) string {
	if a.Is6() {
		return "[" + a.String() + "]"
	}
	return a.String()
}

func (r *Runner) pin(ctx context.Context, raw, sshBase string) ([]string, bool) {
	t, ok := parseTarget(raw)
	if !ok {
		return nil, false
	}
	found, err := r.resolve(ctx, t.host)
	if err != nil || len(found) == 0 {
		return nil, false
	}
	var addrs []netip.Addr
	seen := map[netip.Addr]bool{}
	for _, a := range found {
		if reach.Blocked(a) {
			return nil, false
		}
		a = a.WithZone("").Unmap()
		if !seen[a] {
			seen[a] = true
			addrs = append(addrs, a)
		}
	}
	_, err = netip.ParseAddr(t.host)
	literal := err == nil
	switch {
	case t.scheme == "ssh" && literal:
		return []string{"core.sshCommand=" + sshBase + " -o HostName=" + t.host}, true
	case literal:
		return nil, true
	case t.scheme == "ssh":
		alias := t.host
		if t.port != 22 {
			alias = "[" + t.host + "]:" + strconv.Itoa(t.port)
		}
		return []string{"core.sshCommand=" + sshBase + " -o HostName=" + addrs[0].String() + " -o HostKeyAlias=" + shellQuote(alias)}, true
	case t.scheme == "git":
		start := strings.Index(raw, "://") + 3
		prefix := raw
		if end := strings.IndexByte(raw[start:], '/'); end >= 0 {
			prefix = raw[:start+end]
		}
		return []string{"url.git://" + shown(addrs[0]) + ":" + strconv.Itoa(t.port) + ".insteadOf=" + prefix}, true
	}
	list := make([]string, len(addrs))
	for i, a := range addrs {
		list[i] = shown(a)
	}
	return []string{"http.curloptResolve=" + t.host + ":" + strconv.Itoa(t.port) + ":" + strings.Join(list, ",")}, true
}

var shellPlain = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

func shellQuote(s string) string {
	if shellPlain.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

func (r *Runner) sshBase(ctx context.Context, repo *clone) string {
	if v, _ := r.getenv("GIT_SSH_COMMAND"); v != "" {
		return v
	}
	if v, _ := r.getenv("GIT_SSH"); v != "" {
		return shellQuote(v)
	}
	if v, set, _ := r.configGet(ctx, repo, nil, "--get", "core.sshCommand"); set && v != "" {
		return v
	}
	return "ssh"
}

func (r *Runner) direct(ctx context.Context, raw string, repo *clone) (route, bool) {
	base := "ssh"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw)), "ssh://") {
		base = r.sshBase(ctx, repo)
	}
	pin, ok := r.pin(ctx, raw, base)
	return route{config: pin}, ok
}

func (r *Runner) route(ctx context.Context, raw string, repo *clone) (route, bool) {
	if rt, ok := r.direct(ctx, raw, repo); ok {
		return rt, true
	}
	if !r.unresolvable(ctx, raw) {
		return route{}, false
	}
	proxy := r.proxyFor(ctx, raw, repo)
	if proxy == "" {
		return route{}, false
	}
	env, ok := r.proxyEnv(proxy)
	if !ok || !r.proxyApplied(ctx, raw, repo, env, proxy) {
		return route{}, false
	}
	return route{env: env}, true
}

func (r *Runner) Allowed(ctx context.Context, name, raw string) bool {
	repo := r.openToRead(name)
	defer repo.close()
	_, ok := r.route(ctx, raw, repo)
	return ok
}

var (
	plainHost   = regexp.MustCompile(`^[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.?$`)
	numericPart = regexp.MustCompile(`^(?:0[xX][0-9a-fA-F]*|0[0-7]*|[1-9][0-9]*)$`)
)

func numericHost(host string) bool {
	parts := strings.Split(strings.TrimSuffix(host, "."), ".")
	if len(parts) > 4 {
		return false
	}
	for _, p := range parts {
		if !numericPart.MatchString(p) {
			return false
		}
	}
	return true
}

func (r *Runner) unresolvable(ctx context.Context, raw string) bool {
	t, ok := parseTarget(raw)
	if !ok || (t.scheme != "http" && t.scheme != "https") {
		return false
	}
	a, _ := authority(raw)
	rawHost, _, _ := strings.Cut(a[strings.LastIndexByte(a, '@')+1:], ":")
	if !plainHost.MatchString(rawHost) || strings.ToLower(rawHost) != t.host || numericHost(t.host) {
		return false
	}
	_, err := r.resolve(ctx, t.host)
	var dns *net.DNSError
	return errors.As(err, &dns) && dns.IsNotFound
}

var remoteResolving = map[string]bool{"http": true, "https": true, "socks4a": true, "socks5h": true}

func (r *Runner) lastSet(names ...string) (string, bool) {
	value, found := "", false
	for _, n := range names {
		if v, ok := r.getenv(n); ok {
			value, found = v, true
		}
	}
	return value, found
}

func (r *Runner) bypassed(host string) bool {
	list, set := r.getenv("no_proxy")
	if !set {
		list, _ = r.getenv("NO_PROXY")
	}
	if list == "*" {
		return true
	}
	host = strings.ToLower(host)
	for _, name := range strings.Split(list, ",") {
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		name = strings.ToLower(strings.TrimLeft(name, "."))
		if host == name || strings.HasSuffix(host, "."+name) {
			return true
		}
	}
	return false
}

func (r *Runner) proxyFor(ctx context.Context, raw string, repo *clone) string {
	t, ok := parseTarget(raw)
	if !ok || (t.scheme != "http" && t.scheme != "https") {
		return ""
	}
	value, set, ok := r.configGet(ctx, repo, nil, "--get-urlmatch", "http.proxy", strings.TrimSpace(raw))
	if !ok {
		return ""
	}
	if !set {
		var found bool
		if t.scheme == "https" {
			value, found = r.lastSet("HTTPS_PROXY", "https_proxy")
		} else {
			value, found = r.lastSet("http_proxy")
		}
		if !found {
			value, _ = r.lastSet("ALL_PROXY", "all_proxy")
		}
		if r.bypassed(t.host) {
			return ""
		}
	}
	value = strings.TrimSpace(value)
	scheme, _, ok := strings.Cut(value, "://")
	if !ok || !remoteResolving[scheme] || strings.IndexFunc(value, spaceOrControl) >= 0 {
		return ""
	}
	return value
}

func (r *Runner) proxyEnv(proxy string) ([]string, bool) {
	n := 0
	if v, _ := r.getenv("GIT_CONFIG_COUNT"); v != "" {
		parsed, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || parsed < 0 {
			return nil, false
		}
		n = parsed
	}
	env := []string{"no_proxy=", "NO_PROXY="}
	for i, key := range []string{"http.proxy", "remote.origin.proxy"} {
		at := strconv.Itoa(n + i)
		env = append(env, "GIT_CONFIG_KEY_"+at+"="+key, "GIT_CONFIG_VALUE_"+at+"="+proxy)
	}
	return append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(n+2)), true
}

func (r *Runner) proxyApplied(ctx context.Context, raw string, repo *clone, env []string, proxy string) bool {
	remote, set, ok := r.configGet(ctx, repo, env, "--get", "remote.origin.proxy")
	if !ok || !set || remote != proxy {
		return false
	}
	matched, set, ok := r.configGet(ctx, repo, env, "--get-urlmatch", "http.proxy", strings.TrimSpace(raw))
	return ok && set && matched == proxy
}

func (r *Runner) configGet(ctx context.Context, repo *clone, env []string, args ...string) (string, bool, bool) {
	res := r.git(ctx, call{repo: repo, plain: true, env: env, args: append([]string{"config"}, args...), timeout: lookupTimeout})
	switch {
	case res.code == 0:
		return strings.TrimSpace(string(res.out)), true, true
	case res.code == 1 && strings.TrimSpace(res.err) == "":
		return "", false, true
	}
	return "", false, false
}
