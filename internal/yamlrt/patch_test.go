package yamlrt

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

const patchLimit = 1 << 20

func patchSource(t *testing.T, text string) (*Source, Map) {
	t.Helper()
	s, p := ParseSource(text, NewTextHider(), nil)
	if p != nil {
		t.Fatalf("%v in\n%s", p, text)
	}
	v, ok := s.Values(patchLimit)
	if !ok {
		t.Fatal("too many values")
	}
	return s, v
}

func deepValue(v any) any {
	switch x := v.(type) {
	case Map:
		out := make(Map, len(x))
		for i, it := range x {
			out[i] = Item{it.Key, deepValue(it.Value)}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = deepValue(e)
		}
		return out
	}
	return v
}

func changed(v any, path []any, edit func(any) any) any {
	if len(path) == 0 {
		return edit(v)
	}
	switch k := path[0].(type) {
	case int:
		l := append([]any{}, v.([]any)...)
		l[k] = changed(l[k], path[1:], edit)
		return l
	case string:
		m := append(Map{}, v.(Map)...)
		for i := range m {
			if m[i].Key == k {
				m[i].Value = changed(m[i].Value, path[1:], edit)
				return m
			}
		}
		return append(m, Item{k, changed(nil, path[1:], edit)})
	}
	panic("path")
}

func setTo(v any) func(any) any { return func(any) any { return v } }

func without(key string) func(any) any {
	return func(v any) any {
		out := Map{}
		for _, it := range v.(Map) {
			if it.Key != key {
				out = append(out, it)
			}
		}
		return out
	}
}

func renamed(from, to string) func(any) any {
	return func(v any) any {
		m := append(Map{}, v.(Map)...)
		for i := range m {
			if m[i].Key == from {
				m[i].Key = to
			}
		}
		return m
	}
}

const patchFile = `# top
x-base: &base
  passHostHeader: true   # keep
  healthCheck: {path: /ok}
http:
  # about web
  routers:
    # the web route
    web:
      rule: "Host(` + "`w.com`" + `)"  # the name
      service: web
      # which doors
      entryPoints:
        - https   # tls
        - http
      tls: {certResolver: le, domains: [{main: w.com}]}
    # second
    api: &api
      rule: Host(` + "`{{ env \"API\" }}`" + `)
      service: web
    copy: *api
    more:
      <<: *api
      priority: 5
  services:
    web:
      loadBalancer:
        <<: *base
        servers:
          # first server
          - url: http://a:80 # main
            weight: 1
          - url: 'http://b:80'
# end
`

func TestPatchChangesOnlyItsLines(t *testing.T) {
	cases := []struct {
		name string
		path []any
		edit func(any) any
		want [][2]string
		kind PatchKind
	}{
		{"quoted text", []any{"http", "routers", "web", "rule"}, setTo("Host(`x: #`)"), [][2]string{{"\"Host(`w.com`)\"", "\"Host(`x: #`)\""}}, 0},
		{"list item", []any{"http", "routers", "web", "entryPoints", 0}, setTo("web"), [][2]string{{"- https   # tls", "- web   # tls"}}, 0},
		{"server", []any{"http", "services", "web", "loadBalancer", "servers", 0, "url"}, setTo("http://c"), [][2]string{{"url: http://a:80 # main", "url: http://c # main"}}, 0},
		{"rename", []any{"http", "routers"}, renamed("web", "site"), [][2]string{{"    web:\n      rule", "    site:\n      rule"}}, 0},
		{"template name", []any{"http", "routers"}, renamed("web", "{{ .a }}"), [][2]string{{"    web:\n      rule", "    '{{ .a }}':\n      rule"}}, 0},
		{"flow value", []any{"http", "routers", "web", "tls", "certResolver"}, setTo("dns"), [][2]string{{"certResolver: le, domains: [{main: w.com}]", "certResolver: dns, domains: [main: w.com]"}}, 0},
		{"over a merge", []any{"http", "routers", "more", "service"}, setTo("other"), [][2]string{{"      priority: 5\n", "      priority: 5\n      service: other\n"}}, 0},
		{"alias written out", []any{"http", "routers", "copy", "service"}, setTo("other"), [][2]string{{"    copy: *api\n", "    copy:\n      rule: Host(`{{ env \"API\" }}`)\n      service: other\n"}}, 0},
		{"alias removed", []any{"http", "routers"}, without("copy"), [][2]string{{"    copy: *api\n", ""}}, 0},
		{"entry with comment", []any{"http", "routers"}, without("web"), [][2]string{{patchFile[strings.Index(patchFile, "    # the web route"):strings.Index(patchFile, "    # second")], ""}}, 0},
		{"section", []any{"http"}, without("services"), [][2]string{{patchFile[strings.Index(patchFile, "  services:"):strings.Index(patchFile, "# end")], ""}}, 0},
		{"used anchor changed", []any{"http", "routers", "api", "service"}, setTo("other"), nil, AnchorUsed},
		{"used anchor removed", []any{"http", "routers"}, without("api"), nil, AnchorUsed},
		{"key of a merge", []any{"http", "routers", "more"}, without("rule"), nil, FromAnchor},
		{"line breaks", []any{"http", "routers", "web", "service"}, setTo("a\n    evil: &x {b: c}\n# d"), [][2]string{{"service: web\n      # which", "service: \"a\\n    evil: &x {b: c}\\n# d\"\n      # which"}}, 0},
		{"line break before a comment", []any{"http", "routers", "web", "entryPoints", 0}, setTo("a\nb"), [][2]string{{"- https   # tls", "- \"a\\nb\"   # tls"}}, 0},
		{"quotes in a template", []any{"http", "routers", "web", "service"}, setTo("x: {{ f 'a' }} 'b'"), [][2]string{{"service: web\n      # which", "service: 'x: {{ f 'a' }} ''b'''\n      # which"}}, 0},
		{"split template", []any{"http", "routers", "web", "service"}, setTo("{{ a\n    evil: x }}"), nil, Unsafe},
		{"marker text", []any{"http", "routers", "web", "service"}, setTo("__TM_TPL_00__ __TM_TEMPLATE_0__"), [][2]string{{"service: web\n      # which", "service: __TM_TPL_00__ __TM_TEMPLATE_0__\n      # which"}}, 0},
	}
	for _, end := range []string{"\n", "\r\n"} {
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				src := strings.ReplaceAll(patchFile, "\n", end)
				s, old := patchSource(t, src)
				got, p := s.Patch(old, changed(deepValue(old), c.path, c.edit).(Map), PatchOptions{Sections: 2, Limit: patchLimit})
				if c.kind != 0 {
					if p == nil || p.Kind != c.kind {
						t.Fatalf("problem %v, want %d\n%s", p, c.kind, got)
					}
					return
				}
				if p != nil {
					t.Fatal(p)
				}
				want := patchFile
				for _, r := range c.want {
					if strings.Count(want, r[0]) != 1 {
						t.Fatalf("%q is there %d times", r[0], strings.Count(want, r[0]))
					}
					want = strings.Replace(want, r[0], r[1], 1)
				}
				if got != strings.ReplaceAll(want, "\n", end) {
					t.Errorf("got\n%s\nwant\n%s", got, want)
				}
			})
		}
	}
}

var oddTexts = []string{"a", "x: y", "# c", "- a", "&a", "*b", "{x}", "[y", "'q'", "\"d\"", "", " lead", "trail ", "true", "12", "1.5", "null", "~", "2024-01-01",
	"a\nb", "a\r\nb: c", "\u0085", "\u2028", "é 😀", "{{ .x }}", "p {{ env \"A\" }} s", "__TM_TPL_00__", "__TM_TEMPLATE_0__", "<<", "!!int 5", "%TAG", "---", "...", "? k", "@x", "`t`", "|", ">", "a #b", "a:", "=", "::1/128", ":x", "a:b,c", "?k", "tab\there", "\x07"}

type randomFile struct {
	r *rand.Rand
	b strings.Builder
	n int
}

func (f *randomFile) comment(pad string) {
	if f.r.Intn(5) == 0 {
		f.n++
		fmt.Fprintf(&f.b, "%s# c%d\n", pad, f.n)
	}
	if f.r.Intn(12) == 0 {
		f.b.WriteString("\n")
	}
}

func (f *randomFile) eol() string {
	if f.r.Intn(6) == 0 {
		f.n++
		return fmt.Sprintf("  # e%d\n", f.n)
	}
	return "\n"
}

func (f *randomFile) scalar() string {
	return []string{"a", "12", "true", "'q: x'", "\"d # e\"", "{{ env \"A\" }}", "'{{ .b }}'", "{a: 1, b: [x, 'y']}", "[1, 2]", "http://h:80/p", "Host(`x`) && Path(`/y`)", "~", "2024-01-01", "0x1F", ".5", "!!str 5"}[f.r.Intn(16)]
}

func (f *randomFile) value(indent, depth int) {
	pad := strings.Repeat(" ", indent)
	switch k := f.r.Intn(6); {
	case k < 2 && depth < 3:
		f.b.WriteString(f.eol())
		f.keys(indent+2, depth+1, "k", 1+f.r.Intn(4))
	case k == 2 && depth < 3:
		f.b.WriteString(f.eol())
		for i := 0; i < 1+f.r.Intn(3); i++ {
			f.comment(pad + "  ")
			if f.r.Intn(2) == 0 {
				fmt.Fprintf(&f.b, "%s  - %s%s", pad, f.scalar(), f.eol())
				continue
			}
			fmt.Fprintf(&f.b, "%s  - u: %s%s", pad, f.scalar(), f.eol())
			if f.r.Intn(2) == 0 {
				fmt.Fprintf(&f.b, "%s    w: %s%s", pad, f.scalar(), f.eol())
			}
		}
	case k == 3 && depth < 3:
		fmt.Fprintf(&f.b, " |\n%s  line # no comment\n%s  more: x\n", pad, pad)
	default:
		f.b.WriteString(" " + f.scalar() + f.eol())
	}
}

func (f *randomFile) keys(indent, depth int, prefix string, n int) {
	pad := strings.Repeat(" ", indent)
	for i := 0; i < n; i++ {
		f.comment(pad)
		fmt.Fprintf(&f.b, "%s%s%d:", pad, prefix, i)
		f.value(indent, depth)
	}
}

func (f *randomFile) edit(v any, depth int) any {
	fresh := func() any {
		text := oddTexts[f.r.Intn(len(oddTexts))]
		switch f.r.Intn(6) {
		case 0:
			return Map{{Key: text + "k", Value: text}, {Key: "l", Value: []any{text, int64(3), Map{{Key: "m", Value: text}}}}}
		case 1:
			return []any{text, "b"}
		case 2:
			return []any{true, int64(4), 2.5, nil, Map{}, []any{}}[f.r.Intn(6)]
		}
		return text
	}
	switch x := v.(type) {
	case Map:
		if len(x) == 0 || depth > 0 && f.r.Intn(4) == 0 {
			return fresh()
		}
		i := f.r.Intn(len(x))
		out := append(Map{}, x...)
		switch f.r.Intn(6) {
		case 0:
			return append(out[:i], out[i+1:]...)
		case 1:
			return append(out, Item{Key: "new" + oddTexts[f.r.Intn(len(oddTexts))], Value: fresh()})
		case 2:
			out[i].Key = "ren" + oddTexts[f.r.Intn(len(oddTexts))]
			return out
		}
		out[i].Value = f.edit(out[i].Value, depth+1)
		return out
	case []any:
		if len(x) == 0 {
			return fresh()
		}
		i := f.r.Intn(len(x))
		out := append([]any{}, x...)
		switch f.r.Intn(4) {
		case 0:
			return append(out[:i], out[i+1:]...)
		case 1:
			return append(out[:i], append([]any{fresh()}, out[i:]...)...)
		}
		out[i] = f.edit(out[i], depth+1)
		return out
	}
	return fresh()
}

func inOrder(lines, all []string) string {
	i := 0
	for _, l := range lines {
		for i < len(all) && all[i] != l {
			i++
		}
		if i == len(all) {
			return l
		}
		i++
	}
	return ""
}

func TestPatchRandomEdits(t *testing.T) {
	refused := 0
	const runs = 30000
	for seed := range int64(runs) {
		f := &randomFile{r: rand.New(rand.NewSource(seed))}
		for i, scope := range []string{"http", "tcp"} {
			f.comment("")
			f.b.WriteString(scope + ":" + f.eol())
			for _, kind := range []string{"routers", "services"}[i:] {
				f.comment("  ")
				f.b.WriteString("  " + kind + ":" + f.eol())
				f.keys(4, 0, kind[:1], 1+f.r.Intn(4))
			}
		}
		src := f.b.String()
		s, old := patchSource(t, src)
		c := s.Section("http", "routers")
		e := c.Entries[f.r.Intn(len(c.Entries))]
		was := deepValue(old)
		now := changed(deepValue(old), []any{"http", "routers", e.Name}, func(v any) any { return f.edit(v, 0) }).(Map)
		got, p := s.Patch(old, now, PatchOptions{Sections: 2, Limit: patchLimit})
		if !SameValue(old, was) {
			t.Fatalf("seed %d: the old values changed", seed)
		}
		if p != nil {
			refused++
			if refused < 6 {
				t.Logf("seed %d: %v\n%s\nnow %v", seed, p, src, now)
			}
			continue
		}
		if _, back := patchSource(t, got); !SameValue(back, now) {
			t.Fatalf("seed %d: values differ\n%s\n%s", seed, src, got)
		}
		lines := strings.Split(src, "\n")
		rest := append(append([]string{}, lines[:e.Head-1]...), lines[e.End-1:]...)
		if l := inOrder(rest, strings.Split(got, "\n")); l != "" {
			t.Fatalf("seed %d: line %q of another entry is gone\n%s\n%s", seed, l, src, got)
		}
	}
	t.Logf("%d of %d refused", refused, runs)
	if refused > 0 {
		t.Errorf("%d of %d edits refused", refused, runs)
	}
}

func TestPatchGivesNothingBackWhenSomethingIsLost(t *testing.T) {
	src := "a: &x 1 # one\nb: 2\n# two\n"
	for text, fine := range map[string]bool{src: true, "a: &x 1\nb: 2\n# two\n": false, "a: 1 # one\nb: 2\n# two\n": false, "a: &x 1 # one\nb: 3\n# two\n": false, "a: &x 1 # one\nb: [\n# two\n": false} {
		s, now := patchSource(t, src)
		p := &patcher{s: s, opt: PatchOptions{Limit: patchLimit}, lost: map[string]bool{}}
		got := func() (ok bool) {
			defer func() {
				if _, refused := recover().(*PatchProblem); refused {
					ok = false
				}
			}()
			return p.verified(text, now) == text
		}()
		if got != fine {
			t.Errorf("%q: accepted %v", text, got)
		}
	}
}
