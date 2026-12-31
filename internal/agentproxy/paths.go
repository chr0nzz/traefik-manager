package agentproxy

import (
	"path"
	"strings"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/pyurl"
)

const decodeRounds = 8

const (
	unreserved  = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._-~"
	pathChars   = unreserved + "!$&'()*+,;=:@/"
	queryChars  = pathChars + "?"
	quoteChars  = unreserved + "!#$&'()*+,/:;=?@[]"
	hexDigits   = "0123456789ABCDEF"
	configPlace = "/api/"
)

func hexValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

func escapeAt(s string, i int) (byte, bool) {
	if i+2 >= len(s) || s[i] != '%' {
		return 0, false
	}
	hi, lo := hexValue(s[i+1]), hexValue(s[i+2])
	if hi < 0 || lo < 0 {
		return 0, false
	}
	return byte(hi<<4 | lo), true
}

func unquote(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if ch, ok := escapeAt(s, i); ok {
			b.WriteByte(ch)
			i += 3
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return strings.ToValidUTF8(b.String(), "\uFFFD")
}

func encode(s, allowed string) string {
	escapes, percents := 0, strings.Count(s, "%")
	var norm strings.Builder
	for i := 0; i < len(s); {
		if _, ok := escapeAt(s, i); ok {
			norm.WriteString(strings.ToUpper(s[i : i+3]))
			escapes++
			i += 3
			continue
		}
		norm.WriteByte(s[i])
		i++
	}
	keepPercent := escapes == percents
	var b strings.Builder
	for _, ch := range []byte(norm.String()) {
		if (keepPercent && ch == '%') || strings.IndexByte(allowed, ch) >= 0 {
			b.WriteByte(ch)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexDigits[ch>>4])
		b.WriteByte(hexDigits[ch&15])
	}
	return b.String()
}

func removeDots(p string) string {
	var out []string
	for _, seg := range strings.Split(p, "/") {
		switch {
		case seg == ".":
		case seg != "..":
			out = append(out, seg)
		case len(out) > 0:
			out = out[:len(out)-1]
		}
	}
	if strings.HasPrefix(p, "/") && (len(out) == 0 || out[0] != "") {
		out = append([]string{""}, out...)
	}
	if strings.HasSuffix(p, "/.") || strings.HasSuffix(p, "/..") {
		out = append(out, "")
	}
	return strings.Join(out, "/")
}

func alnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func brokenEscape(s string) bool {
	for i := 0; i+2 < len(s); i++ {
		if _, ok := escapeAt(s, i); s[i] == '%' && !ok && alnum(s[i+1]) && alnum(s[i+2]) {
			return true
		}
	}
	return false
}

func requote(s string) string {
	broken := brokenEscape(s)
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if ch, ok := escapeAt(s, i); ok && !broken {
			if strings.IndexByte(unreserved, ch) >= 0 {
				b.WriteByte(ch)
			} else {
				b.WriteString(s[i : i+3])
			}
			i += 2
			continue
		}
		if s[i] == '%' && !broken || strings.IndexByte(quoteChars, s[i]) >= 0 {
			b.WriteByte(s[i])
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexDigits[s[i]>>4])
		b.WriteByte(hexDigits[s[i]&15])
	}
	return b.String()
}

type Target struct {
	URL  string
	base string
	sent string
}

func Prepare(base, agentPath, query string) (Target, bool) {
	scheme, after, ok := strings.Cut(base, "://")
	if !ok || (scheme != "http" && scheme != "https") || !utf8.ValidString(agentPath) {
		return Target{}, false
	}
	host, prefix := after, ""
	if i := strings.IndexByte(after, '/'); i >= 0 {
		host, prefix = after[:i], after[i:]
	}
	rest := prefix + "/" + strings.TrimLeft(agentPath, "/")
	rest, _, _ = strings.Cut(rest, "#")
	p, q, _ := strings.Cut(rest, "?")
	p = encode(removeDots(p), pathChars)
	if p == "" {
		p = "/"
	}
	q = encode(q, queryChars)
	sent, _, _ := strings.Cut(requote(p), "?")
	if query != "" {
		if q != "" {
			q += "&"
		}
		q += query
	}
	full := p
	if q != "" {
		full += "?" + q
	}
	return Target{URL: scheme + "://" + host + requote(full), base: prefix, sent: sent}, true
}

func strip(p string) string {
	return strings.Map(func(r rune) rune {
		if r <= 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, p)
}

func readings(p string) [][]string {
	cleaned := strip(p)
	var out [][]string
	for _, text := range []string{p, cleaned, strings.ReplaceAll(cleaned, "\\", "/")} {
		var parts, bare []string
		for _, seg := range strings.Split(pyurl.PyLower(text), "/") {
			if seg == "" {
				continue
			}
			parts = append(parts, seg)
			name, _, _ := strings.Cut(seg, ";")
			bare = append(bare, name)
		}
		for _, segments := range [][]string{parts, bare} {
			var plain []string
			for _, seg := range segments {
				if seg != "" && seg != "." {
					plain = append(plain, seg)
				}
			}
			out = append(out, plain, strings.Split(strings.Trim(path.Clean("/"+strings.Join(segments, "/")), "/"), "/"))
		}
	}
	return out
}

func follows(segments []string, want ...string) bool {
	for i := 0; i+len(want) <= len(segments); i++ {
		same := true
		for j, w := range want {
			if segments[i+j] != w {
				same = false
				break
			}
		}
		if same {
			return true
		}
	}
	return false
}

func names(want ...string) func(string) bool {
	return func(p string) bool {
		for _, segments := range readings(p) {
			if follows(segments, want...) {
				return true
			}
		}
		return false
	}
}

func bakBaseName(name string) string {
	base := strings.TrimSuffix(name, ".bak")
	if i := strings.LastIndexByte(base, '.'); i >= 0 && utf8.RuneCountInString(base[i:]) == 16 {
		return base[:i]
	}
	return base
}

func namesCertChange(p string) bool {
	for _, segments := range readings(p) {
		if follows(segments, "api", "traefik", "certs", "delete") {
			return true
		}
		for i := 0; i+2 < len(segments); i++ {
			if segments[i] != "api" || segments[i+1] != "restore" {
				continue
			}
			base := bakBaseName(segments[i+2])
			if !strings.HasSuffix(base, ".yml") && !strings.HasSuffix(base, ".yaml") && !strings.HasSuffix(base, ".toml") {
				return true
			}
		}
	}
	return false
}

func dotSegment(p string) bool {
	for _, text := range []string{p, strip(p)} {
		for _, seg := range strings.FieldsFunc(text, func(r rune) bool { return r == '/' || r == '\\' }) {
			name, _, _ := strings.Cut(seg, ";")
			if name == "." || name == ".." {
				return true
			}
		}
	}
	return false
}

func (t Target) matches(check func(string) bool) bool {
	sent := t.sent
	for range decodeRounds {
		first := sent
		if i := strings.IndexAny(sent, "?#"); i >= 0 {
			first = sent[:i]
		}
		if check(sent) || check(first) {
			return true
		}
		decoded := unquote(sent)
		if decoded == sent {
			return false
		}
		sent = decoded
	}
	return true
}

func (t Target) RawRoute() (id string, ok bool) {
	sent := t.sent
	for range decodeRounds {
		decoded := unquote(sent)
		path, _ := strings.CutPrefix(decoded, strings.TrimRight(t.base, "/"))
		if rest, found := strings.CutPrefix(strings.TrimLeft(path, "/"), "api/routes/"); found {
			if id, found := strings.CutSuffix(rest, "/raw"); found {
				return id, true
			}
		}
		if decoded == sent {
			break
		}
		sent = decoded
	}
	return "", false
}

func (t Target) LeavesAPI(agentPath string) bool {
	text, settled := agentPath, false
	for range decodeRounds {
		if dotSegment(text) {
			return true
		}
		decoded := unquote(text)
		if decoded == text {
			settled = true
			break
		}
		text = decoded
	}
	if !settled || !strings.HasPrefix(t.sent, strings.TrimRight(t.base, "/")+configPlace) {
		return true
	}
	return t.matches(dotSegment)
}

func (t Target) AgentKeys() bool      { return t.matches(names("api", "keys")) }
func (t Target) Restart() bool        { return t.matches(names("api", "static", "restart")) }
func (t Target) ConfigFiles() bool    { return t.matches(names("api", "configs")) }
func (t Target) AccessLog() bool      { return t.matches(names("api", "traefik", "logs")) }
func (t Target) PostQuantumLog() bool { return t.matches(names("api", "logs", "pq")) }
func (t Target) CertChange() bool     { return t.matches(namesCertChange) }

var configAreas = [][]string{{"api", "configs"}, {"api", "routes"}, {"api", "middlewares"}, {"api", "services"}, {"api", "tls-options"},
	{"api", "static"}, {"api", "restore"}, {"api", "backup"}}

func (t Target) ChangesConfig() bool {
	for _, area := range configAreas {
		if t.matches(names(area...)) {
			return true
		}
	}
	return false
}
