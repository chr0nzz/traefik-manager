package i18n

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const (
	DefaultTag = "en"
	SourceTag  = "en-CA"
	domain     = "messages"
)

type Catalogs struct {
	dir  string
	tags []string

	mu     sync.Mutex
	trans  map[string]*Translations
	client map[string]*ClientCatalog

	template func() template
}

func ToTag(identifier string) string { return strings.ReplaceAll(identifier, "_", "-") }
func ToIdentifier(tag string) string { return strings.ReplaceAll(tag, "-", "_") }
func CatalogIdentifier(tag string) string {
	if tag == DefaultTag {
		return ToIdentifier(SourceTag)
	}
	return ToIdentifier(tag)
}

func Load(localeDir string) *Catalogs {
	c := &Catalogs{dir: localeDir, trans: map[string]*Translations{}, client: map[string]*ClientCatalog{},
		template: sync.OnceValue(func() template { return readTemplate(filepath.Join(localeDir, domain+".pot")) })}
	c.tags = []string{DefaultTag}
	for _, name := range enabledIdentifiers(localeDir) {
		if !c.hasPO(name) || !validIdentifier(name) {
			continue
		}
		tag := ToTag(name)
		if !contains(c.tags, tag) {
			c.tags = append(c.tags, tag)
		}
	}
	return c
}

var identifierRe = regexp.MustCompile(`^[A-Za-z]{2,3}(_[A-Za-z0-9]+)*$`)

func validIdentifier(name string) bool { return identifierRe.MatchString(name) }

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func enabledIdentifiers(dir string) []string {
	f, err := os.Open(filepath.Join(dir, "LINGUAS"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var names []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		for _, name := range strings.Fields(line) {
			if !contains(names, name) {
				names = append(names, name)
			}
		}
	}
	return names
}

func (c *Catalogs) poPath(identifier string) string {
	return filepath.Join(c.dir, identifier, "LC_MESSAGES", domain+".po")
}

func (c *Catalogs) hasPO(identifier string) bool {
	st, err := os.Stat(c.poPath(identifier))
	return err == nil && st.Mode().IsRegular()
}

func (c *Catalogs) Tags() []string { return append([]string(nil), c.tags...) }

func (c *Catalogs) Normalize(value string) string {
	wanted := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(value), "_", "-"))
	if wanted == "" {
		return ""
	}
	for _, t := range c.tags {
		if strings.ToLower(t) == wanted {
			return t
		}
	}
	if wanted == strings.ToLower(SourceTag) {
		return c.Normalize(DefaultTag)
	}
	return ""
}

type Request struct {
	URLLocale      string
	LangArg        string
	HasLangArg     bool
	APIKey         bool
	Saved          string
	AcceptLanguage string
}

func (c *Catalogs) Resolve(r Request) string {
	if t := c.Normalize(r.URLLocale); t != "" {
		return t
	}
	if r.HasLangArg {
		if t := c.Normalize(r.LangArg); t != "" {
			return t
		}
	}
	if r.APIKey {
		return DefaultTag
	}
	if t := c.Normalize(r.Saved); t != "" {
		return t
	}
	if t := c.acceptLanguage(r.AcceptLanguage); t != "" {
		return t
	}
	return DefaultTag
}

func (c *Catalogs) acceptLanguage(header string) string {
	for _, item := range ParseAccept(header) {
		if t := c.Normalize(item.Value); t != "" {
			return t
		}
		primary := strings.ToLower(strings.SplitN(strings.ReplaceAll(item.Value, "_", "-"), "-", 2)[0])
		var matches []string
		for _, t := range c.tags {
			if strings.ToLower(strings.SplitN(t, "-", 2)[0]) == primary {
				matches = append(matches, t)
			}
		}
		if len(matches) == 1 {
			return matches[0]
		}
		if contains(matches, primary) {
			return primary
		}
	}
	return ""
}

type AcceptItem struct {
	Value   string
	Quality float64
}

var qValueRe = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

func ParseAccept(value string) []AcceptItem {
	var out []AcceptItem
	for _, item := range ParseListHeader(value) {
		v, opts, extra := parseOptions(item)
		q := 1.0
		if raw, ok := opts["q"]; ok {
			raw = strings.TrimSpace(raw)
			if !qValueRe.MatchString(raw) {
				continue
			}
			f, err := strconv.ParseFloat(raw, 64)
			if err != nil || f < 0 || f > 1 {
				continue
			}
			q = f
		}
		if extra {
			v += ";"
		}
		out = append(out, AcceptItem{v, q})
	}
	sort.SliceStable(out, func(i, j int) bool {
		si, sj := out[i].Value != "*", out[j].Value != "*"
		if si != sj {
			return si
		}
		return out[i].Quality > out[j].Quality
	})
	return out
}

func ParseListHeader(value string) []string {
	var items []string
	var item strings.Builder
	escape, quote := false, false
	for _, ch := range value {
		if escape {
			escape = false
			item.WriteRune(ch)
			continue
		}
		if quote {
			if ch == '\\' {
				escape = true
			} else if ch == '"' {
				quote = false
			}
			item.WriteRune(ch)
			continue
		}
		if ch == ',' {
			items = append(items, item.String())
			item.Reset()
			continue
		}
		if ch == '"' {
			quote = true
		}
		item.WriteRune(ch)
	}
	if quote {
		return nil
	}
	items = append(items, item.String())
	var out []string
	for _, it := range items {
		it = strings.TrimSpace(it)
		if it == "" {
			continue
		}
		out = append(out, unquoteHeader(it))
	}
	return out
}

func unquoteHeader(v string) string {
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = v[1 : len(v)-1]
		return strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(v)
	}
	return v
}

var paramKeyRe = regexp.MustCompile(`^([\w!#$%&'*+\-.^` + "`" + `|~]+)=`)

func parseOptions(item string) (string, map[string]string, bool) {
	value, rest, _ := strings.Cut(item, ";")
	value = strings.TrimSpace(value)
	rest = strings.TrimSpace(rest)
	opts := map[string]string{}
	if value == "" || rest == "" {
		return value, opts, false
	}
	extra := false
	for rest != "" {
		m := paramKeyRe.FindStringSubmatchIndex(rest)
		if m == nil {
			_, after, found := strings.Cut(rest, ";")
			if !found {
				break
			}
			rest = strings.TrimSpace(after)
			continue
		}
		key := strings.ToLower(rest[m[2]:m[3]])
		rest = rest[m[1]:]
		var val string
		if strings.HasPrefix(rest, `"`) {
			end := -1
			for i := 1; i < len(rest); i++ {
				if rest[i] == '\\' {
					i++
					continue
				}
				if rest[i] == '"' {
					end = i
					break
				}
			}
			if end < 0 {
				break
			}
			val = unquoteHeader(rest[:end+1])
			rest = rest[end+1:]
		} else {
			i := strings.IndexByte(rest, ';')
			if i < 0 {
				i = len(rest)
			}
			val = strings.TrimSpace(rest[:i])
			rest = rest[i:]
		}
		if key == "q" {
			if _, dup := opts["q"]; !dup {
				opts["q"] = val
			}
		} else {
			extra = true
		}
		_, after, found := strings.Cut(rest, ";")
		if !found {
			break
		}
		rest = strings.TrimSpace(after)
	}
	return value, opts, extra
}

func expand(identifier string) []string {
	out := []string{identifier}
	if lang, _, ok := strings.Cut(identifier, "_"); ok {
		out = append(out, lang)
	}
	return out
}

func (c *Catalogs) Gettext(tag, msgid string) string { return c.For(tag).Gettext(msgid) }
