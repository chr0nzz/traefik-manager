package configpaths

import (
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/settings"
)

const (
	maxEntries = 200000
	maxLevels  = 64
)

type walker struct {
	seen  int
	found []string
	pe    settings.PathEnv
}

func hasMagic(s string) bool { return strings.ContainsAny(s, "*?[") }

func split(p string) (dir, base string) {
	i := strings.LastIndexByte(p, '/') + 1
	dir, base = p[:i], p[i:]
	if strings.Trim(dir, "/") != "" {
		dir = strings.TrimRight(dir, "/")
	}
	return dir, base
}

func (w *walker) names(dir string) []string {
	if dir == "" {
		dir = "."
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	for w.seen < maxEntries {
		list, err := f.Readdirnames(1024)
		w.seen += len(list)
		out = append(out, list...)
		if err != nil {
			break
		}
	}
	sort.Strings(out)
	return out
}

func (w *walker) dirs(pattern string) []string {
	if !hasMagic(pattern) {
		return []string{pattern}
	}
	parent, base := split(pattern)
	parents := []string{parent}
	if parent != pattern && hasMagic(parent) {
		parents = w.dirs(parent)
	}
	var out []string
	for _, p := range parents {
		switch {
		case base == "**":
			w.below(p, nil, 0, func(d string) { out = append(out, d) })
		case hasMagic(base):
			match := shellPattern(base)
			for _, name := range w.names(p) {
				if (!strings.HasPrefix(name, ".") || strings.HasPrefix(base, ".")) && match.MatchString(name) && isDir(joined(p, name)) {
					out = append(out, joined(p, name))
				}
			}
		case isDir(joined(p, base)):
			out = append(out, joined(p, base))
		}
	}
	return out
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func joined(dir, name string) string {
	if dir == "" {
		return name
	}
	return join(dir, name)
}

func (w *walker) below(dir string, above []os.FileInfo, level int, visit func(string)) {
	at := dir
	if at == "" {
		at = "."
	}
	st, err := os.Stat(at)
	if err != nil || !st.IsDir() || level > maxLevels {
		return
	}
	for _, a := range above {
		if os.SameFile(a, st) {
			return
		}
	}
	visit(dir)
	above = append(above[:len(above):len(above)], st)
	for _, name := range w.names(dir) {
		if !strings.HasPrefix(name, ".") && w.seen < maxEntries {
			w.below(joined(dir, name), above, level+1, visit)
		}
	}
}

func (w *walker) files(dir string, above []os.FileInfo, level int) {
	w.below(dir, above, level, func(d string) {
		for _, name := range w.names(d) {
			if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml") {
				continue
			}
			if p := joined(d, name); !w.pe.IsOwnState(p) {
				w.found = append(w.found, p)
			}
		}
	})
}

func scan(dir string, pe settings.PathEnv) (found []string, whole bool) {
	w := &walker{pe: pe}
	if strings.Trim(dir, "/") != "" {
		dir = strings.TrimRight(dir, "/")
	}
	for _, d := range w.dirs(dir) {
		w.files(d, nil, 0)
	}
	sort.Strings(w.found)
	out := w.found[:0]
	for i, p := range w.found {
		if i == 0 || p != w.found[i-1] {
			out = append(out, p)
		}
	}
	return out, w.seen < maxEntries
}

func shellPattern(p string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString(`(?s)\A`)
	r := []rune(p)
	for i := 0; i < len(r); i++ {
		switch r[i] {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		case '[':
			j := i + 1
			if j < len(r) && r[j] == '!' {
				j++
			}
			if j < len(r) && r[j] == ']' {
				j++
			}
			for j < len(r) && r[j] != ']' {
				j++
			}
			if j >= len(r) {
				b.WriteString(`\[`)
				continue
			}
			b.WriteString(charClass(r[i+1 : j]))
			i = j
		default:
			b.WriteString(regexp.QuoteMeta(string(r[i])))
		}
	}
	b.WriteString(`\z`)
	re, err := regexp.Compile(b.String())
	if err != nil {
		return regexp.MustCompile(`\A` + regexp.QuoteMeta(p) + `\z`)
	}
	return re
}

func charClass(set []rune) string {
	not := len(set) > 0 && set[0] == '!'
	if not {
		set = set[1:]
	}
	var b strings.Builder
	for i := 0; i < len(set); i++ {
		if i+2 < len(set) && set[i+1] == '-' {
			if set[i] <= set[i+2] {
				b.WriteString(regexp.QuoteMeta(string(set[i])) + "-" + escaped(set[i+2]))
			}
			i += 2
			continue
		}
		b.WriteString(escaped(set[i]))
	}
	switch {
	case b.Len() == 0 && not:
		return "."
	case b.Len() == 0:
		return `[^\x00-\x{10ffff}]`
	case not:
		return "[^" + b.String() + "]"
	}
	return "[" + b.String() + "]"
}

func escaped(r rune) string {
	if strings.ContainsRune(`\]^-[&~|`, r) {
		return `\` + string(r)
	}
	return regexp.QuoteMeta(string(r))
}
