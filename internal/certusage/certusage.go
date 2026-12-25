package certusage

import (
	"regexp"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"golang.org/x/net/idna"
)

const (
	fileResolver = "file"

	noRouters = "the router list is incomplete, so nothing is called unused"
	noConfig  = "a config file could not be read, so nothing is called unused"
	hasRegexp = "a router matches hosts by regular expression, so its certificates cannot be worked out"
	catchAll  = "a catch-all router can be served any certificate, so nothing is called unused"
	noStatic  = "the static config is not readable, so resolvers cannot be checked"
	noDomain  = "this certificate names no domain"
)

type Input struct {
	Certs     []any
	Apps      []any
	Configs   []any
	Resolvers []string
	Known     bool
	RoutersOK bool
	ConfigsOK bool
	Exclude   []string
	Now       time.Time
	T         *i18n.Translations
}

const (
	space = `[\t-\r\x1c-\x1f ]`
	value = "(?:`[^`]*`|\"(?:[^\"\\\\]|\\\\.)*\")"
)

var (
	hostRule   = regexp.MustCompile(`(?i)(!?)` + space + `*\b(?:Host|HostSNI)\(` + space + `*((?:` + value + space + `*,?` + space + `*)+)\)`)
	hostValue  = regexp.MustCompile("`([^`]*)`|\"((?:[^\"\\\\]|\\\\.)*)\"")
	regexpRule = regexp.MustCompile(`(?i)\b(?:HostRegexp|HostSNIRegexp)` + space + `*\(`)
)

func ascii(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func HostPatterns(rule string) ([]string, bool) {
	hosts := []string{}
	for _, m := range hostRule.FindAllStringSubmatch(rule, -1) {
		if m[1] == "!" {
			continue
		}
		for _, v := range hostValue.FindAllStringSubmatch(m[2], -1) {
			text := v[1]
			if text == "" {
				text = v[2]
			}
			if text = settings.PyStrip(strings.ReplaceAll(text, `\"`, `"`)); text != "" {
				hosts = append(hosts, text)
			}
		}
	}
	return hosts, regexpRule.MatchString(rule)
}

func get(v any, key string) any {
	switch m := v.(type) {
	case map[string]any:
		return m[key]
	case *routes.Dict:
		x, _ := m.Get(key)
		return x
	}
	return nil
}

func isMap(v any) bool {
	switch v.(type) {
	case map[string]any, *routes.Dict:
		return true
	}
	return false
}

func truthy(v any) bool {
	switch m := v.(type) {
	case map[string]any:
		return len(m) > 0
	case *routes.Dict:
		return m.Len() > 0
	}
	return settings.Truthy(v)
}

func text(v any) string {
	if !truthy(v) {
		return ""
	}
	switch v.(type) {
	case string, bool, int64, float64:
		return settings.PyStr(v)
	}
	return routes.ShownText(v)
}

func list(v any) []any {
	if !truthy(v) {
		return nil
	}
	switch x := v.(type) {
	case []any:
		return x
	case string:
		return []any{x}
	}
	return nil
}

var domainLabels = idna.New(idna.MapForLookup(), idna.Transitional(true), idna.StrictDomainName(false))

func normalize(v any) string {
	s := text(v)
	s = strings.ToLower(strings.ReplaceAll(strings.TrimRight(settings.PyStrip(s), "."), "\u0130", "i\u0307"))
	if ascii(s) {
		return s
	}
	labels := strings.Split(s, ".")
	for i, label := range labels {
		if ascii(label) {
			continue
		}
		plain, err := domainLabels.ToASCII(label)
		if err != nil || len(plain) > 63 {
			return s
		}
		labels[i] = plain
	}
	return strings.Join(labels, ".")
}

type names struct {
	set  map[string]bool
	list []string
}

func (n *names) add(vals ...any) {
	for _, v := range vals {
		s := normalize(v)
		if s != "" && !n.set[s] {
			if n.set == nil {
				n.set = map[string]bool{}
			}
			n.set[s] = true
			n.list = append(n.list, s)
		}
	}
}

func (n *names) addDomain(domain any) {
	sans := list(get(domain, "sans"))
	n.add(append([]any{get(domain, "main")}, sans...)...)
}

func covers(certDomain, host string) bool {
	if certDomain == "" || host == "" {
		return false
	}
	if certDomain == host {
		return true
	}
	if i := strings.IndexByte(host, '.'); i >= 0 {
		return certDomain == "*"+host[i:]
	}
	return certDomain == "*"
}

func patternCovers(served, covered string) bool {
	if served == "" || covered == "" {
		return false
	}
	if served == "*" || served == covered {
		return true
	}
	if suffix, ok := strings.CutPrefix(served, "**."); ok {
		bare := strings.TrimPrefix(covered, "*.")
		return suffix != "" && (bare == suffix || strings.HasSuffix(bare, "."+suffix))
	}
	if suffix, ok := strings.CutPrefix(served, "*."); ok {
		return covers(covered, served) ||
			(suffix != "" && strings.Count(covered, ".") == strings.Count(suffix, ".")+1 && strings.HasSuffix(covered, "."+suffix))
	}
	return covers(covered, served)
}

func terminatesTLS(app any) bool {
	tls := get(app, "tls")
	return truthy(tls) && !(isMap(tls) && truthy(get(tls, "passthrough")))
}

type served struct {
	hosts, requested names
	opaque, catch    bool
}

func servedNames(apps []any) *served {
	out := &served{}
	for _, app := range apps {
		if !isMap(app) {
			continue
		}
		rule := text(get(app, "rule"))
		patterns, opaque := HostPatterns(rule)
		tls := terminatesTLS(app)
		out.opaque = out.opaque || (opaque && tls)
		for _, p := range patterns {
			clean := normalize(p)
			if clean == "*" {
				out.catch = out.catch || tls
				continue
			}
			out.hosts.add(clean)
		}
		domains := list(get(app, "tlsDomains"))
		for _, d := range domains {
			if !isMap(d) {
				continue
			}
			out.requested.addDomain(d)
		}
	}
	return out
}

func (s *served) addGenerated(configs []any) {
	for _, c := range configs {
		stores := get(get(c, "tls"), "stores")
		var vals []any
		switch m := stores.(type) {
		case map[string]any:
			for _, v := range m {
				vals = append(vals, v)
			}
		case *routes.Dict:
			for _, k := range m.Keys {
				vals = append(vals, m.M[k])
			}
		}
		for _, store := range vals {
			if domain := get(get(store, "defaultGeneratedCert"), "domain"); isMap(domain) {
				s.requested.addDomain(domain)
			}
		}
	}
}

func expired(v any, now time.Time) bool {
	s, _ := v.(string)
	when, err := time.Parse("2006-01-02T15:04:05Z", s)
	return err == nil && when.Before(now)
}

func (in *Input) keep() []any {
	if len(in.Exclude) == 0 {
		return in.Apps
	}
	skip := map[string]bool{}
	for _, id := range in.Exclude {
		skip[id] = true
	}
	kept := make([]any, 0, len(in.Apps))
	for _, app := range in.Apps {
		if isMap(app) {
			if skip[routes.ShownText(get(app, "id"))] {
				continue
			}
		}
		kept = append(kept, app)
	}
	return kept
}

func (in *Input) Analyze() map[string]any {
	apps := in.keep()
	s := servedNames(apps)
	s.addGenerated(in.Configs)
	block := ""
	switch {
	case !in.RoutersOK:
		block = noRouters
	case !in.ConfigsOK:
		block = noConfig
	case s.opaque:
		block = hasRegexp
	case s.catch:
		block = catchAll
	}
	shown := func(id string) string {
		if id == "" {
			return ""
		}
		return in.T.Gettext(id)
	}
	known := map[string]bool{}
	for _, r := range in.Resolvers {
		known[settings.PyStrip(r)] = true
	}
	rows := make([]any, 0, len(in.Certs))
	for _, cert := range in.Certs {
		if !isMap(cert) {
			continue
		}
		row := in.row(cert, s, block, shown)
		if resolver, _ := row["resolver"].(string); resolver != "" && resolver != fileResolver {
			if in.Known {
				row["orphaned"] = !known[resolver]
			} else {
				row["resolver_why"] = shown(noStatic)
			}
		}
		rows = append(rows, row)
	}
	return map[string]any{"certs": rows, "unused_known": block == "", "why": shown(block), "resolvers_known": in.Known}
}

func orEmpty(cert any, key string) any {
	switch m := cert.(type) {
	case map[string]any:
		if v, ok := m[key]; ok {
			return v
		}
	case *routes.Dict:
		if v, ok := m.Get(key); ok {
			return v
		}
	}
	return ""
}

func (in *Input) row(cert any, s *served, block string, shown func(string) string) map[string]any {
	var domains names
	domains.addDomain(cert)
	row := map[string]any{"main": orEmpty(cert, "main"), "resolver": orEmpty(cert, "resolver"), "source": orEmpty(cert, "source"),
		"expired": expired(get(cert, "not_after"), in.Now), "unused": false, "orphaned": false, "why": ""}
	switch {
	case block != "":
		row["why"] = shown(block)
	case len(domains.list) == 0:
		row["why"] = shown(noDomain)
	default:
		row["unused"] = !s.uses(domains.list)
	}
	return row
}

func (s *served) uses(domains []string) bool {
	for _, d := range domains {
		if s.requested.set[d] {
			return true
		}
	}
	again := make([]string, len(domains))
	for i, d := range domains {
		again[i] = normalize(d)
	}
	for _, host := range s.hosts.list {
		host = normalize(host)
		for _, d := range again {
			if patternCovers(host, d) {
				return true
			}
		}
	}
	return false
}
