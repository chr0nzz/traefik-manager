package routes

import (
	"context"
	"fmt"
	"log"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agenterrors"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type rawBox struct {
	t   *testing.T
	dir string
	env *RawEnv
}

func newRawBox(t *testing.T, files ...string) *rawBox {
	t.Helper()
	dir := t.TempDir()
	b := &rawBox{t: t, dir: dir, env: &RawEnv{BackupDir: filepath.Join(dir, "backups"), T: i18n.Null}}
	clock := time.Unix(1700000000, 0)
	b.env.Now = func() time.Time {
		clock = clock.Add(time.Second)
		return clock
	}
	for i, text := range files {
		p := filepath.Join(dir, []string{"dynamic.yml", "b.yml", "c.yml"}[i])
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		b.env.Paths = append(b.env.Paths, p)
	}
	return b
}

func (b *rawBox) read(name string) string {
	b.t.Helper()
	raw, err := os.ReadFile(filepath.Join(b.dir, name))
	if err != nil {
		b.t.Fatal(err)
	}
	return string(raw)
}

func (b *rawBox) get(id string) string {
	b.t.Helper()
	r := RawGet(b.env, id)
	if r.Outcome != RawShown {
		b.t.Fatalf("view of %s: %d %s", id, r.Status, r.Reason())
	}
	return r.Body["raw"].(string)
}

func (b *rawBox) save(id, text string) *RawReply {
	return RawSave(b.env, id, RawSaveInput{Content: text, ApplyShared: true, ApplyRename: true}).Commit()
}

func (b *rawBox) mustSave(id, text string) {
	b.t.Helper()
	if r := b.save(id, text); r.Outcome != RawSaved {
		b.t.Fatalf("save of %s: %d %q %v", id, r.Status, r.Reason(), r.Body)
	}
}

func (b *rawBox) refused(id, text, code, reason string) {
	b.t.Helper()
	before := map[string]string{}
	for _, p := range b.env.Paths {
		raw, _ := os.ReadFile(p)
		before[p] = string(raw)
	}
	r := b.save(id, text)
	if r.Outcome != RawRefused || r.Code != code {
		b.t.Fatalf("outcome %d, code %q %q, want %q\n%v", r.Outcome, r.Code, r.Reason(), code, r.Body)
	}
	if reason != "" && !strings.Contains(r.Reason(), reason) {
		b.t.Fatalf("reason %q does not say %q", r.Reason(), reason)
	}
	for p, want := range before {
		if raw, _ := os.ReadFile(p); string(raw) != want {
			b.t.Fatalf("%s changed by a refused save", p)
		}
	}
	if _, err := os.Stat(b.env.BackupDir); err == nil {
		b.t.Fatal("a refused save made a backup")
	}
}

func same(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

const commented = `# my routes, do not touch
x-defaults: &defaults
    entryPoints: [websecure]   # only TLS

http:   # web things
    routers:
        # the main site
        web:   # keep me
            <<: *defaults
            rule: "Host(` + "`w`" + `)"
            # priority: 10
            service: web

        # another one

        api: { rule: "Host(` + "`a`" + `)",   service: api }
          # trailing of api
    # about services
    services:
        web:
            loadBalancer:
                servers:
                - url:   'http://w'  # odd indent
        api: !!map {loadBalancer: {servers: [{url: 'http://a'}]}}

# end
tcp: {}
`

func TestUnchangedSaveKeepsEveryByte(t *testing.T) {
	for _, id := range []string{"web", "api"} {
		for name, text := range map[string]string{"plain": commented, "crlf": strings.ReplaceAll(commented, "\n", "\r\n"), "bom": "\ufeff" + commented,
			"no line end": strings.TrimSuffix(commented, "\n")} {
			b := newRawBox(t, text)
			b.mustSave(id, b.get(id))
			if got := b.read("dynamic.yml"); got != text {
				t.Fatalf("%s %s changed:\n%q", id, name, got)
			}
			if _, err := os.Stat(b.env.BackupDir); err == nil {
				t.Fatal("a save without a change made a backup")
			}
		}
	}
}

func TestViewShowsCommentsAndAliases(t *testing.T) {
	b := newRawBox(t, commented)
	same(t, b.get("web"), `http:
  routers:
    # the main site
    web:   # keep me
        <<: *defaults
        rule: "Host(`+"`w`"+`)"
        # priority: 10
        service: web
  services:
    web:
        loadBalancer:
            servers:
            - url:   'http://w'  # odd indent
`)
}

func TestEditChangesOnlyTheEntry(t *testing.T) {
	for _, crlf := range []bool{false, true} {
		text := commented
		if crlf {
			text = strings.ReplaceAll(text, "\n", "\r\n")
		}
		b := newRawBox(t, text)
		view := strings.Replace(b.get("web"), "Host(`w`)", "Host(`new`)", 1)
		view = strings.Replace(view, "# priority: 10", "priority: 20 # was 10", 1)
		b.mustSave("web", view)
		want := strings.Replace(strings.Replace(text, "Host(`w`)", "Host(`new`)", 1), "# priority: 10", "priority: 20 # was 10", 1)
		same(t, b.read("dynamic.yml"), want)
	}
}

func TestCommentsOfTheUserAreKept(t *testing.T) {
	b := newRawBox(t, "http:\n  routers:\n    web: {rule: a, service: s}\n  services:\n    s: {loadBalancer: {servers: []}}\n")
	b.mustSave("web", "# top\nhttp: # one\n  routers: # two\n    # head\n    web: # eol\n      rule: a # in\n      service: s\n      # tail\n\n    # floating\n  services:\n    s: {loadBalancer: {servers: []}}\n# last\n")
	same(t, b.read("dynamic.yml"), "http:\n  routers:\n    # top\n    # one\n    # two\n    # head\n    web: # eol\n      rule: a # in\n      service: s\n      # tail\n  services:\n    # floating\n    s: {loadBalancer: {servers: []}}\n      # last\n")
}

func TestDeleteAndRenameKeepOtherComments(t *testing.T) {
	b := newRawBox(t, commented)
	b.mustSave("api", "{}\n")
	want := strings.Replace(commented, "        api: { rule: \"Host(`a`)\",   service: api }\n          # trailing of api\n", "", 1)
	want = strings.Replace(want, "        api: !!map {loadBalancer: {servers: [{url: 'http://a'}]}}\n", "", 1)
	same(t, b.read("dynamic.yml"), want)

	b = newRawBox(t, commented)
	b.mustSave("web", strings.Replace(b.get("web"), "    web:   # keep me", "    site:   # keep me", 1))
	same(t, b.read("dynamic.yml"), strings.Replace(commented, "        web:   # keep me", "        site:   # keep me", 1))
}

func TestLastEntryTakesItsSectionAlong(t *testing.T) {
	b := newRawBox(t, "http: # h\n  routers: # r\n    # note\n\n    web: {rule: a, service: web}\n  services:\n    web: {loadBalancer: {servers: []}}\n  # rest\ntcp: {}\n")
	b.mustSave("web", "{}\n")
	same(t, b.read("dynamic.yml"), "# h\n  # r\n    # note\n\n  # rest\ntcp: {}\n")
	b = newRawBox(t, "# only\nhttp:\n  routers:\n    web: {rule: a, service: api@internal}\n")
	b.mustSave("web", "{}\n")
	same(t, b.read("dynamic.yml"), "# only\n{}\n")
	b.env.Paths = b.env.Paths[:1]
	b.mustSave("dynamic.yml::web", "http:\n  routers:\n    web: {rule: a, service: api@internal}\n")
	same(t, b.read("dynamic.yml"), "# only\nhttp:\n  routers:\n    web: {rule: a, service: api@internal}\n")
}

func TestNewSectionsTakeTheIndentOfTheFile(t *testing.T) {
	b := newRawBox(t, "# c\nhttp:\n    routers:\n        web: {rule: a, service: web}\n    middlewares: # none yet\n    services:\n        web: {loadBalancer: {servers: []}}\n# end")
	b.mustSave("web", "http:\n  routers:\n    web: {rule: a, service: web, middlewares: [m], tls: {options: o}}\n  middlewares:\n    m:\n      headers:\n        frameDeny: true\n  services:\n    web: {loadBalancer: {servers: [], serversTransport: t}}\n  serversTransports:\n    t: {serverName: x}\ntls:\n  options:\n    o: {sniStrict: true}\n")
	same(t, b.read("dynamic.yml"), "# c\nhttp:\n    routers:\n        web: {rule: a, service: web, middlewares: [m], tls: {options: o}}\n    middlewares: # none yet\n        m:\n          headers:\n            frameDeny: true\n    services:\n        web: {loadBalancer: {servers: [], serversTransport: t}}\n    serversTransports:\n        t: {serverName: x}\n# end\ntls:\n    options:\n        o: {sniStrict: true}\n")
}

func TestInlineSectionsAreWrittenOut(t *testing.T) {
	b := newRawBox(t, "x: &q 1\nhttp: {routers: {web: {rule: a, service: web}, api: {rule: b, service: web}}, services: {web: {loadBalancer: {servers: []}}}}\n")
	b.mustSave("web", strings.Replace(b.get("web"), "rule: a", "rule: z", 1))
	b = newRawBox(t, "x: &q 1\nhttp: {routers: {web: {rule: a, service: web}, api: {rule: b, service: web}}, services: {web: {loadBalancer: {servers: []}}}}\n")
	b.mustSave("web", "http:\n  routers:\n    web: {rule: z, service: web}\n")
	same(t, b.read("dynamic.yml"), "x: &q 1\nhttp:\n  routers:\n    web: {rule: z, service: web}\n    api: {rule: b, service: web}\n  services: {web: {loadBalancer: {servers: []}}}\n")
	b = newRawBox(t, "http: {routers: { # why\n  web: {rule: a, service: web}}}\n")
	b.refused("web", "http:\n  routers:\n    web: {rule: z, service: api@internal}\n", "raw_inline_comment", "line 1 of dynamic.yml")
}

func TestAnchorsStayShared(t *testing.T) {
	src := "http:\n  routers:\n    web: &r {rule: a, service: s}\n    api:\n      <<: *r\n      rule: b\n  services:\n    s: {loadBalancer: {servers: []}}\n"
	b := newRawBox(t, src)
	b.mustSave("web", b.get("web"))
	same(t, b.read("dynamic.yml"), src)
	b.refused("web", strings.Replace(b.get("web"), "service: s", "service: s, priority: 5", 1), "raw_anchor_used", "&r in web is also used on line 5 of dynamic.yml")
	b.refused("web", "{}\n", "raw_anchor_used", "line 5")
	b.mustSave("api", strings.Replace(b.get("api"), "rule: b", "rule: c", 1))
	same(t, b.read("dynamic.yml"), strings.Replace(src, "rule: b", "rule: c", 1))
}

func TestRoutesFromAnAnchorAreRefused(t *testing.T) {
	b := newRawBox(t, "x: &all\n  web: {rule: a, service: api@internal}\nhttp:\n  routers:\n    <<: *all\n    api: {rule: b, service: api@internal}\n")
	b.refused("web", "http:\n  routers:\n    web2: {rule: z, service: api@internal}\n", "raw_from_anchor", "web in dynamic.yml")
	if r := RawGet(b.env, "web"); r.Code != "raw_from_anchor" {
		t.Fatalf("view: %+v", r)
	}
	b = newRawBox(t, "x: &all\n  web: {rule: a, service: api@internal}\nhttp:\n  routers: *all\n")
	b.refused("web", "http:\n  routers:\n    web: {rule: z, service: api@internal}\n", "raw_from_anchor", "line 4")
}

func TestUnknownAliasInTheTextIsInvalid(t *testing.T) {
	b := newRawBox(t, commented)
	r := b.save("web", "http:\n  routers:\n    web: *nope\n")
	if r.Status != 400 || r.Code != "invalid_yaml" || !strings.Contains(r.Reason(), "line 3: unknown anchor 'nope'") {
		t.Fatalf("%d %s", r.Status, r.Reason())
	}
}

func TestAnchorsOfTwoFilesAreNotMixed(t *testing.T) {
	a := "x: &h {frameDeny: true}\nhttp:\n  routers:\n    web: {rule: a, service: api@internal, middlewares: [m]}\n"
	o := "x: &h {frameDeny: false}\nhttp:\n  middlewares:\n    m: {headers: *h}\n"
	b := newRawBox(t, a, o)
	b.refused("web", b.get("web"), "raw_anchor_differs", "&h")
	b = newRawBox(t, "x: &h {priority: 1}\ny: &h {priority: 2}\nhttp:\n  routers:\n    web:\n      <<: *h\n      rule: a\n      service: api@internal\n")
	b.refused("web", b.get("web"), "raw_anchor_differs", "&h")
}

func TestViewNeverHidesAComment(t *testing.T) {
	for _, src := range []string{
		"http:\n  routers:\n    # head\n    web: {rule: a, service: api@internal}\n",
		"http:\n  routers:\n    web: {rule: a, # head\n      service: api@internal}\n",
		"http:\n  middlewares:\n    # head\n    m: {headers: {}}\n  routers:\n    web: {rule: a, service: api@internal, middlewares: [m]}\n",
		"http:\n  services:\n    # head\n    s: {loadBalancer: {servers: []}}\n  routers:\n    web: {rule: a, service: s}\n",
	} {
		b := newRawBox(t, src)
		view := b.get("web")
		if !strings.Contains(view, "# head") {
			t.Fatalf("hidden comment:\n%s", view)
		}
		b.mustSave("web", view)
		same(t, b.read("dynamic.yml"), src)
	}
}

func TestTagsAreKeptAndCompared(t *testing.T) {
	src := "# c\nhttp:\n  routers:\n    web: {rule: a, service: api@internal, middlewares: [m]}\n  middlewares:\n    m: {plugin: {x: {v: !!str 5, w: !mine z}}}\n"
	b := newRawBox(t, src)
	b.mustSave("web", b.get("web"))
	same(t, b.read("dynamic.yml"), src)
	b.mustSave("web", strings.Replace(b.get("web"), "!!str 5", "5", 1))
	same(t, b.read("dynamic.yml"), strings.Replace(src, "!!str 5", "5", 1))
}

func TestTemplatesAndMarkersStayText(t *testing.T) {
	src := "# {{ .C }}\nhttp:\n  routers:\n    \"k-{{ .N }}\": {rule: \"{{ .R }}\", service: '__TM_USER_0__@x'}\n    __TM_TEMPLATE_0__: {rule: '__TM_TPL_', service: api@internal}\n"
	b := newRawBox(t, src)
	view := b.get("k-{{ .N }}")
	b.mustSave("k-{{ .N }}", strings.Replace(view, "{{ .R }}", "{{ .S }}{{ .T }}", 1))
	same(t, b.read("dynamic.yml"), strings.Replace(src, "{{ .R }}", "{{ .S }}{{ .T }}", 1))
}

func TestFilesThatCannotBeEdited(t *testing.T) {
	edit := "http:\n  routers:\n    web: {rule: z, service: api@internal}\n"
	ok := "http:\n  routers:\n    web: {rule: a, service: api@internal}\n"
	for name, c := range map[string]struct{ file, code, reason string }{
		"syntax":     {ok + "tcp: [\n", "raw_file_broken", "Line "},
		"twice":      {ok + "    web: {rule: b}\n", "raw_duplicate_key", "line 3 and on line 4"},
		"documents":  {ok + "---\na: 1\n", "raw_documents", "line 4"},
		"line break": {ok + "x: 'a\u2028b'\n", "raw_characters", "line 4"},
		"lone cr":    {ok + "x: a\rb\n", "raw_characters", "line 4"},
		"template":   {ok + "x: &q \"{{ a\n b }}\"\n", "raw_template_lines", "line 4"},
		"key form":   {"x: &q 1\nhttp:\n  routers:\n    ? web\n    : {rule: a, service: api@internal}\n", "raw_section_form", "routers on line 3"},
		"store":      {"http: {routers: {web: {}}}\nle: {Account: {}, Certificates: []}\n", "raw_file_store", ""},
		"deep":       {ok + "x: " + strings.Repeat("[", 120) + strings.Repeat("]", 120) + "\n", "raw_too_large", ""},
	} {
		t.Run(name, func(t *testing.T) {
			newRawBox(t, c.file).refused("dynamic.yml::web", edit, c.code, c.reason)
		})
	}
}

func TestTextThatWouldBeLostIsRefused(t *testing.T) {
	src := "# c\nhttp:\n  routers:\n    web: {rule: a, service: api@internal}\n"
	for text, code := range map[string]string{
		"x: &a {rule: b}\nhttp:\n  routers:\n    web: *a\n": "raw_extra_section",
		"tls:\n  certificates: [{certFile: /c}]\n":          "raw_extra_section",
		"experimental: 1\n":                                 "raw_extra_section",
		"http:\n  routers: [a]\n":                           "raw_text_section",
		"# why\n{}\n":                                       "raw_text_comment",
	} {
		newRawBox(t, src).refused("web", text, code, "")
		newRawBox(t, strings.TrimPrefix(src, "# c\n")).refused("web", text, code, "")
	}
}

func TestOnlyListedYAMLFiles(t *testing.T) {
	text := "http:\n  routers:\n    x: {rule: a, service: api@internal}\n"
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(body), 0o600)
		return p
	}
	store := `{"le": {"Account": {"Email": "a@example.com"}, "Certificates": []}}`
	acme, yml := write("acme.json", store), write("store.yml", store)
	named, script := write("named.yml", "{}\n"), write("evil.sh", "http: {}\n")
	dynamic := write("dynamic.yml", "http:\n  routers:\n    web: {rule: a, service: api@internal}\n")
	link := filepath.Join(dir, "link.yml")
	os.Symlink(acme, link)
	env := &RawEnv{Paths: []string{dynamic, acme, yml, named, script, link}, ActiveDir: dir, BackupDir: filepath.Join(dir, "backups"), T: i18n.Null,
		Store: func(p string) bool { return p == named }}
	for id, code := range map[string]string{"acme.json::x": "raw_file_type", "evil.sh::x": "raw_file_type", "store.yml::x": "raw_file_store", "named.yml::x": "raw_file_store",
		"link.yml::x": "raw_file_store", "new.yml::x": "raw_file_unlisted", "new::x": "raw_file_unlisted", "other.json::x": "raw_file_unlisted"} {
		r := RawSave(env, id, RawSaveInput{Content: text}).Commit()
		if r.Outcome != RawRefused || r.Code != code {
			t.Errorf("%s: %q %s", id, r.Code, r.Reason())
		}
		if g := RawGet(env, id); g.Outcome == RawShown {
			t.Errorf("%s shown", id)
		}
	}
	if raw, _ := os.ReadFile(acme); string(raw) != store {
		t.Fatal("store changed")
	}
	found, _ := os.ReadDir(dir)
	if len(found) != 6 {
		t.Fatalf("%d entries, want no new file or backup", len(found))
	}
}

func TestSharedServiceSurvivesASaveWithoutIt(t *testing.T) {
	svc := "  services:\n    s: {loadBalancer: {servers: [{url: 'http://s'}]}}\n"
	gone := "http:\n  routers:\n    web: {rule: a, service: api@internal}\n"
	for _, note := range []string{"", "# c\n"} {
		base := "http:\n  routers:\n    web: {rule: a, service: s@file} " + note
		if note == "" {
			base = strings.TrimSuffix(base, " ") + "\n"
		}
		for name, c := range map[string]struct {
			more, other string
			disabled    yamlrt.Map
			stays       bool
		}{
			"alone":            {},
			"route":            {more: "    api: {rule: b, service: s}\n", stays: true},
			"route by name":    {more: "    s: {rule: b}\n", stays: true},
			"other file":       {other: "http:\n  routers:\n    api: {rule: b, service: s@file}\n", stays: true},
			"other protocol":   {other: "tcp:\n  routers:\n    api: {rule: b, service: s}\n"},
			"other provider":   {other: "http:\n  middlewares:\n    e: {errors: {service: s@docker}}\n"},
			"weighted":         {other: "http:\n  services:\n    w: {weighted: {services: [{name: s}]}}\n", stays: true},
			"mirror":           {other: "http:\n  services:\n    w: {mirroring: {service: q, mirrors: [{name: s}]}}\n", stays: true},
			"failover":         {other: "http:\n  services:\n    w: {failover: {service: q, fallback: s}}\n", stays: true},
			"error page":       {other: "http:\n  middlewares:\n    e: {errors: {service: s}}\n", stays: true},
			"unreadable other": {other: "http: [\n", stays: true},
			"disabled route": {disabled: yamlrt.Map{{Key: "old", Value: yamlrt.Map{{Key: "router", Value: yamlrt.Map{{Key: "service", Value: "s"}}}}}},
				stays: true},
		} {
			t.Run(name+note, func(t *testing.T) {
				files := []string{base + c.more + svc}
				if c.other != "" {
					files = append(files, c.other)
				}
				b := newRawBox(t, files...)
				b.env.Disabled = c.disabled
				b.mustSave("web", gone)
				if got := strings.Contains(b.read("dynamic.yml"), "http://s"); got != c.stays {
					t.Fatalf("service there %v, want %v\n%s", got, c.stays, b.read("dynamic.yml"))
				}
			})
		}
	}
}

func TestTakenRouteNameIsRefused(t *testing.T) {
	for _, note := range []string{"", " # c"} {
		one := "http:\n  routers:\n    web: {rule: a, service: api@internal}" + note + "\n    api: {rule: b, service: api@internal}\n    \"{{ .N }}\": {rule: c, service: api@internal}\n"
		two := "http:\n  routers:\n    far: {rule: d, service: api@internal}\n    web: {rule: e, service: api@internal}\ntcp:\n  routers:\n    db: {rule: f, service: t}\n  services:\n    t: {loadBalancer: {servers: []}}\n"
		text := func(name string) string {
			return "http:\n  routers:\n    " + name + ": {rule: z, service: api@internal}\n"
		}
		for name, file := range map[string]string{"api": "dynamic.yml", "far": "b.yml", "\"{{ .N }}\"": "dynamic.yml"} {
			b := newRawBox(t, one, two)
			b.refused("dynamic.yml::web", text(name), "raw_route_taken", strings.Trim(name, "\"")+" already exists in "+file)
			b.refused("dynamic.yml::web", text("web")+strings.TrimPrefix(text(name), "http:\n  routers:\n"), "raw_route_taken", file)
		}
		b := newRawBox(t, one, two)
		b.refused("dynamic.yml::web", "tcp:\n  routers:\n    db: {rule: z, service: t@docker}\n", "raw_route_taken", "b.yml")
		b.mustSave("dynamic.yml::web", text("web"))
		b.mustSave("dynamic.yml::web", text("db"))
		if got := b.read("dynamic.yml"); !strings.Contains(got, "db: {rule: z") || strings.Contains(got, "web:") {
			t.Fatal(got)
		}
		same(t, b.read("b.yml"), two)

		b = newRawBox(t, one, "http: [\n")
		b.refused("dynamic.yml::web", text("new"), "raw_name_unchecked", "b.yml")
		b.mustSave("dynamic.yml::web", text("web"))
	}
	b := newRawBox(t, "http:\n  routers:\n    web: {rule: a, service: api@internal}\ntcp:\n  routers:\n    web: {rule: t, service: t@docker}\n")
	b.refused("web", "tcp:\n  routers:\n    web: {rule: z, service: t@docker}\n", "raw_route_taken", "web already exists in dynamic.yml")
	b = newRawBox(t, "http:\n  routers:\n    web: {rule: a, service: api@internal}\n", "{}\n")
	b.refused("b.yml::web", "http:\n  routers:\n    web: {rule: z, service: api@internal}\n", "raw_route_taken", "dynamic.yml")
}

func TestNamedServiceStaysWithoutItsSection(t *testing.T) {
	for _, note := range []string{"", " # c"} {
		for name, c := range map[string]struct {
			old, text string
			stays     bool
		}{
			"still named":     {"service: s", "web: {rule: z, service: s}", true},
			"with provider":   {"service: s", "web: {rule: z, service: s@file}", true},
			"template":        {"service: '{{ .S }}'", "web: {rule: z, service: '{{ .S }}'}", true},
			"other template":  {"service: '{{ .S }}'", "web: {rule: '{{ .S }}', service: api@internal}", false},
			"no longer named": {"service: s", "web: {rule: z, service: api@internal}", false},
			"deleted":         {"service: s", "", false},
		} {
			key := strings.TrimPrefix(c.old, "service: ")
			b := newRawBox(t, "http:\n  routers:\n    web: {rule: a, "+c.old+"}"+note+"\n  services:\n    "+key+": {loadBalancer: {servers: [{url: 'http://s'}]}}\n    other: {loadBalancer: {servers: []}}\n")
			text := "{}\n"
			if c.text != "" {
				text = "http:\n  routers:\n    " + c.text + "\n"
			}
			b.mustSave("web", text)
			got := b.read("dynamic.yml")
			if strings.Contains(got, "http://s") != c.stays || !strings.Contains(got, "other:") {
				t.Errorf("%s%s: want the service there %v\n%s", name, note, c.stays, got)
			}
		}
	}
}

func TestSameNameInAnotherProtocolStays(t *testing.T) {
	for _, note := range []string{"", "# c"} {
		b := newRawBox(t, "http:\n  routers:\n    web: {rule: a, service: api@internal} "+note+"\ntcp:\n  routers:\n    web: {rule: t, service: t}\n  services:\n    t: {loadBalancer: {servers: []}}\n")
		b.mustSave("web", "http:\n  routers:\n    web: {rule: z, service: api@internal}\n")
		if got := b.read("dynamic.yml"); !strings.Contains(got, "rule: t") || !strings.Contains(got, "t: {loadBalancer") || !strings.Contains(got, "rule: z") {
			t.Fatalf("the TCP route is gone:\n%s", got)
		}
	}
}

func TestServiceWithProviderSuffixIsNotRenamed(t *testing.T) {
	b := newRawBox(t, "http:\n  routers:\n    web: {rule: a, service: s@file}\n  services:\n    s: {loadBalancer: {servers: []}}\n")
	b.mustSave("web", b.get("web"))
	if got := b.read("dynamic.yml"); strings.Contains(got, "s@file:") || !strings.Contains(got, "\n    s:") {
		t.Fatal(got)
	}
}

func TestSharedDefinitionWithComments(t *testing.T) {
	other := "# b\nhttp:\n  middlewares:\n    # why\n    m: {headers: {frameDeny: true}} # yes\n    n: {headers: {}}\n"
	b := newRawBox(t, "http:\n  routers:\n    web: {rule: a, service: api@internal, middlewares: [m]}\n", other)
	view := b.get("web")
	b.mustSave("web", view)
	same(t, b.read("b.yml"), other)
	edited := strings.Replace(view, "# yes", "# no", 1)
	res := RawSave(b.env, "web", RawSaveInput{Content: edited})
	if res.Writes() || res.Reply.Code != "raw_shared_confirm" {
		t.Fatalf("a changed comment in another file was dropped without a word: %+v", res.Reply)
	}
	b.mustSave("web", edited)
	same(t, b.read("b.yml"), strings.Replace(other, "# yes", "# no", 1))
}

func TestMissingReferenceNamesTheUnreadableFile(t *testing.T) {
	b := newRawBox(t, "http:\n  routers:\n    web: {rule: a, service: api@internal}\n", "http: [\n")
	b.refused("web", "http:\n  routers:\n    web: {rule: a, service: api@internal, middlewares: [m]}\n", "raw_reference_unknown", "b.yml")
}

func TestLinkIsFollowed(t *testing.T) {
	src := "# c\nhttp:\n  routers:\n    web: {rule: a, service: api@internal}\n"
	b := newRawBox(t, src)
	real := filepath.Join(b.dir, "real.yml")
	os.Rename(b.env.Paths[0], real)
	os.Chmod(real, 0o600)
	os.Symlink("real.yml", b.env.Paths[0])
	b.mustSave("web", strings.TrimPrefix(strings.Replace(src, "rule: a", "rule: z", 1), "# c\n"))
	same(t, b.read("real.yml"), strings.Replace(src, "rule: a", "rule: z", 1))
	if st, _ := os.Lstat(b.env.Paths[0]); st.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link was replaced")
	}
	if st, _ := os.Stat(real); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", st.Mode().Perm())
	}
}

func TestLinkToAnotherKindOfFileIsRefused(t *testing.T) {
	src := "# c\nhttp:\n  routers:\n    web: {rule: a, service: api@internal}\n"
	b := newRawBox(t, src)
	real := filepath.Join(b.dir, "real.conf")
	os.Rename(b.env.Paths[0], real)
	os.Symlink(real, b.env.Paths[0])
	b.refused("web", "http:\n  routers:\n    web: {rule: z, service: api@internal}\n", "raw_file_type", "dynamic.yml")
	same(t, b.read("real.conf"), src)
}

func TestAnchorEditsAreSeen(t *testing.T) {
	src := "x: &d {priority: 1}\ny: &e {priority: 1}\nhttp:\n  routers:\n    web:\n      <<: *d\n      rule: a\n      service: api@internal\n"
	b := newRawBox(t, src)
	b.mustSave("web", strings.Replace(b.get("web"), "*d", "*e", 1))
	want := strings.Replace(src, "<<: *d", "<<: *e", 1)
	same(t, b.read("dynamic.yml"), want)
	b.mustSave("web", strings.Replace(b.get("web"), "rule: a", "rule: &r a", 1))
	same(t, b.read("dynamic.yml"), strings.Replace(want, "rule: a", "rule: &r a", 1))
}

func TestRenamedRouteKeepsItsService(t *testing.T) {
	for _, note := range []string{"", " # c"} {
		b := newRawBox(t, "http:\n  routers:\n    web: {rule: a, service: s}"+note+"\n  services:\n    s: {loadBalancer: {servers: []}}\n")
		b.mustSave("web", "http:\n  routers:\n    web2: {rule: a, service: s}\n")
		if got := b.read("dynamic.yml"); !strings.Contains(got, "    s:") || !strings.Contains(got, "web2") || strings.Contains(got, "web:") {
			t.Fatal(got)
		}
	}
}

func TestFileThatIsAListIsRefused(t *testing.T) {
	newRawBox(t, "# c\n- &a x\n- *a\n").refused("dynamic.yml::web", "http:\n  routers:\n    web: {rule: a, service: api@internal}\n", "raw_not_a_map", "dynamic.yml")
}

func TestStoreWithCommentsIsRefused(t *testing.T) {
	src := "# c\nle:\n  Account: {}\n  Certificates: &c []\n"
	b := newRawBox(t, src)
	b.refused("dynamic.yml::web", "http:\n  routers:\n    web: {rule: a, service: api@internal}\n", "raw_file_store", "dynamic.yml")
	if r := RawGet(b.env, "dynamic.yml::web"); r.Code != "raw_file_store" {
		t.Fatalf("%+v", r)
	}
}

func TestInlineCommentIsNotHiddenInTheView(t *testing.T) {
	b := newRawBox(t, "http: {routers: { # why\n  web: {rule: a, service: api@internal}}}\n")
	if r := RawGet(b.env, "web"); r.Code != "raw_inline_comment" {
		t.Fatalf("%+v %v", r, r.Body)
	}
}

func TestInlineCommentOfTheUserIsKept(t *testing.T) {
	b := newRawBox(t, "http:\n  routers:\n    web: {rule: a, service: api@internal}\n")
	for _, text := range []string{"http:\n  routers:\n    web: {rule: a, # why\n      service: api@internal}\n", "http:\n  routers:\n    web: { # why else\n      rule: b, service: api@internal}\n"} {
		b.mustSave("web", text)
		same(t, b.read("dynamic.yml"), text)
	}
}

func TestDeletedTailLeavesNoStrayLineEnd(t *testing.T) {
	b := newRawBox(t, "http:\r\n  routers:\r\n    api: {rule: a, service: api@internal} # c\r\n    web: {rule: a, service: api@internal}")
	b.mustSave("web", "{}\n")
	same(t, b.read("dynamic.yml"), "http:\r\n  routers:\r\n    api: {rule: a, service: api@internal} # c")
}

func TestLargeTextIsRefused(t *testing.T) {
	b := newRawBox(t, "http:\n  routers:\n    web: {rule: a, service: api@internal}\n")
	b.refused("web", "http:\n  routers:\n    web: {service: api@internal, rule: "+strings.Repeat("a", MaxFileBytes)+"}\n", "raw_text_large", "")
	b.refused("web", "http:\n  routers:\n    web: &q {service: api@internal, rule: "+strings.Repeat("[", 150)+strings.Repeat("]", 150)+"}\n", "raw_text_large", "")
}

func TestLostCommentStopsTheWrite(t *testing.T) {
	src := "# c\nhttp:\n  routers:\n    web: {rule: a, service: api@internal}\n"
	b := newRawBox(t, src)
	r := newTextRun(b.env.forEditor().fresh())
	f := r.load(b.env.Paths[0])
	for text, lost := range map[string]bool{src: false, strings.TrimPrefix(src, "# c\n"): true, src + "# c\n": true, strings.Replace(src, "rule: a", "rule: b", 1): true} {
		e := &textEdit{r: r, f: f, src: f.src}
		e.reparse(text)
		ref, _ := caught(e.verify)
		if (ref != nil) != lost || lost && ref.code != "raw_unsafe" {
			t.Errorf("%q: %+v", text, ref)
		}
	}
}

func TestLinkToTMsOwnFileIsRefused(t *testing.T) {
	b := newRawBox(t, "http: {}\n")
	own := filepath.Join(b.dir, "manager.yml")
	os.WriteFile(own, []byte("secret: 1\n"), 0o600)
	os.Remove(b.env.Paths[0])
	os.Symlink(own, b.env.Paths[0])
	b.env.OwnState = func(p string) bool { return p == own }
	b.refused("dynamic.yml::web", "http:\n  routers:\n    web: {rule: a, service: api@internal}\n", "raw_file_type", "dynamic.yml")
	same(t, b.read("manager.yml"), "secret: 1\n")
}

func TestFileChangedBeforeTheWriteIsKept(t *testing.T) {
	for _, note := range []string{"", "# c\n"} {
		b := newRawBox(t, note+"http:\n  routers:\n    web: {rule: a, service: api@internal}\n")
		res := RawSave(b.env, "web", RawSaveInput{Content: "http:\n  routers:\n    web: {rule: z, service: api@internal}\n"})
		os.WriteFile(b.env.Paths[0], []byte("other: 1\n"), 0o644)
		if r := res.Commit(); r.Code != "raw_file_changed" || r.Outcome != RawRefused {
			t.Fatalf("%+v", r)
		}
		same(t, b.read("dynamic.yml"), "other: 1\n")
	}
}

func TestFailedSecondWriteIsUndone(t *testing.T) {
	b := newRawBox(t, "http:\n  routers:\n    web: {rule: a, service: api@internal, middlewares: [m]}\n", "http:\n  middlewares:\n    m: {headers: {}}\n")
	var logged strings.Builder
	b.env.Warn = log.New(&logged, "", 0)
	res := RawSave(b.env, "web", RawSaveInput{ApplyShared: true,
		Content: "http:\n  routers:\n    web: {rule: z, service: api@internal, middlewares: [m]}\n  middlewares:\n    m: {headers: {frameDeny: true}}\n"})
	if !res.Writes() {
		t.Fatalf("%+v", res.Reply)
	}
	n := 0
	restore := putFile
	putFile = func(p *fileio.Place, data []byte, opt fileio.Options) error {
		if n++; n == 2 {
			return &os.PathError{Op: "write", Path: p.Real, Err: os.ErrPermission}
		}
		return restore(p, data, opt)
	}
	defer func() { putFile = restore }()
	r := res.Commit()
	if r.Code != "raw_write_failed" || r.Reason() != "dynamic.yml could not be written, so nothing was saved: permission denied" {
		t.Fatalf("%+v %s", r, r.Reason())
	}
	if text := fmt.Sprint(r.Body, r.Params); strings.Contains(text, b.dir) {
		t.Fatalf("path in the answer: %s", text)
	}
	if !strings.Contains(logged.String(), filepath.Join(b.dir, "dynamic.yml")) {
		t.Fatalf("path not logged: %q", logged.String())
	}
	same(t, b.read("b.yml"), "http:\n  middlewares:\n    m: {headers: {}}\n")
	same(t, b.read("dynamic.yml"), "http:\n  routers:\n    web: {rule: a, service: api@internal, middlewares: [m]}\n")
}

func TestFailedBackupHidesItsFolder(t *testing.T) {
	for _, note := range []string{"", "# c\n"} {
		b := newRawBox(t, note+"http:\n  routers:\n    web: {rule: a, service: api@internal}\n")
		var logged strings.Builder
		b.env.Warn = log.New(&logged, "", 0)
		res := RawSave(b.env, "web", RawSaveInput{Content: "http:\n  routers:\n    web: {rule: z, service: api@internal}\n"})
		os.WriteFile(b.env.BackupDir, nil, 0o600)
		r := res.Commit()
		if r.Code != "raw_write_failed" || strings.Contains(fmt.Sprint(r.Body, r.Params), b.dir) || !strings.Contains(r.Reason(), "not a directory") {
			t.Fatalf("%+v %s", r, r.Reason())
		}
		if !strings.Contains(logged.String(), b.env.BackupDir) {
			t.Fatalf("not logged: %q", logged.String())
		}
	}
}

func TestFoldersThatCannotBeWritten(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root")
	}
	edit := "http:\n  routers:\n    web: {rule: z, service: api@internal}\n"
	b := newRawBox(t, "http:\n  routers:\n    web: {rule: a, service: api@internal}\n")
	b.env.BackupDir = filepath.Join(t.TempDir(), "b")
	os.Chmod(b.env.Paths[0], 0o444)
	os.Chmod(b.dir, 0o555)
	defer os.Chmod(b.dir, 0o755)
	b.refused("web", edit, "raw_read_only", "dynamic.yml")
	os.Chmod(b.env.Paths[0], 0o644)
	b.mustSave("web", edit)
	b = newRawBox(t, "http:\n  routers:\n    web: {rule: a, service: api@internal}\n")
	b.env.BackupDir = filepath.Join(b.env.Paths[0], "b")
	b.refused("web", edit, "raw_backup_folder", "")
}

func TestEveryAnswerHasAnOutcomeAndAReason(t *testing.T) {
	b := newRawBox(t, commented)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b.env.Ctx = ctx
	if r := RawGet(b.env, "web"); r.Code != "raw_stopped" {
		t.Fatalf("%+v", r)
	}
	b.env.Ctx = nil
	if r := RawGet(b.env, "nope"); r.Outcome != RawNotFound || r.Reason() != "Route not found" {
		t.Fatalf("%+v", r)
	}
	if r := b.save("nope", "{}\n"); r.Outcome != RawNotFound {
		t.Fatalf("%+v", r)
	}
	for _, text := range []string{"", "- a\n", "a: [\n", "http:\n  routers:\n    web: {service: gone}\n", "x: {{{}\n", "http:\n  routers:\n    web: {rule: [a], service: {b: c}}\n",
		"http:\n  routers:\n    web: {rule: a, service: web, middlewares: [{a: b}]}\n"} {
		r := newRawBox(t, commented).save("web", text)
		if r.Outcome != RawRefused || !agenterrors.Known(r.Code) || r.Reason() == "" || strings.Contains(r.Reason(), "%(") {
			t.Errorf("%q: %+v %q", text, r, r.Reason())
		}
	}
}

func randomFile(rnd *rand.Rand) (string, []string) {
	pick := func(l ...string) string { return l[rnd.Intn(len(l))] }
	step := 1 + rnd.Intn(4)
	in := func(n int) string { return strings.Repeat(" ", n*step) }
	var b strings.Builder
	n := 0
	note := func(depth int) {
		for rnd.Intn(3) == 0 {
			n++
			switch rnd.Intn(4) {
			case 0:
				b.WriteString("\n")
			case 1:
				b.WriteString("  \n")
			case 2:
				fmt.Fprintf(&b, "%s# n%d 'it\n", in(depth), n)
			default:
				fmt.Fprintf(&b, "%s# n%d \"x: {{ .Y }}\n", strings.Repeat(" ", rnd.Intn(9)), n)
			}
		}
	}
	eol := func() string {
		if rnd.Intn(4) == 0 {
			n++
			return fmt.Sprintf("%s# e%d", strings.Repeat(" ", 1+rnd.Intn(4)), n)
		}
		return ""
	}
	note(0)
	anchors := rnd.Intn(2) == 0
	if anchors {
		b.WriteString("x-d: &d {entryPoints: [web], v: 'a # b'}" + eol() + "\n")
	}
	note(0)
	b.WriteString("http:" + eol() + "\n")
	note(1)
	b.WriteString(in(1) + "routers:" + eol() + "\n")
	var names []string
	for i := range 1 + rnd.Intn(4) {
		name := fmt.Sprintf("r%d", i)
		names = append(names, name)
		note(2)
		key := pick(name, "'"+name+"'", "\""+name+"\"")
		svc := fmt.Sprintf("s%d", rnd.Intn(3))
		if rnd.Intn(3) == 0 {
			fmt.Fprintf(&b, "%s%s: {rule: \"a # b\", service: %s}%s\n", in(2), key, svc, eol())
			continue
		}
		fmt.Fprintf(&b, "%s%s:%s\n", in(2), key, eol())
		note(3)
		if anchors && rnd.Intn(2) == 0 {
			fmt.Fprintf(&b, "%s<<: *d%s\n", in(3), eol())
		}
		switch rnd.Intn(5) {
		case 0:
			fmt.Fprintf(&b, "%srule: |-%s\n%sHost(`a`)\n\n%s# text, no comment\n", in(3), eol(), in(4), in(4))
		case 1:
			fmt.Fprintf(&b, "%srule: 'Host(`a`)\n\n%s# still text'%s\n", in(3), in(4), eol())
		case 2:
			fmt.Fprintf(&b, "%srule: Host(`a`)\n%s&& Path(`/{{ .P }}`)%s\n", in(3), in(4), eol())
		case 3:
			fmt.Fprintf(&b, "%srule: >\n%sfolded\n%stext\n\n", in(3), in(4), in(4))
		default:
			fmt.Fprintf(&b, "%srule: \"Host(\\\"a\\\") # {{ .Q }}\"%s\n", in(3), eol())
		}
		note(3)
		fmt.Fprintf(&b, "%sservice: %s%s\n", in(3), svc, eol())
		note(rnd.Intn(4))
	}
	note(1)
	b.WriteString(in(1) + "services:" + eol() + "\n")
	for i := range 3 {
		note(2)
		fmt.Fprintf(&b, "%ss%d:\n%sloadBalancer:%s\n%sservers:\n%s- url: http://s%d%s\n", in(2), i, in(3), eol(), in(4), in(4), i, eol())
	}
	note(0)
	if rnd.Intn(2) == 0 {
		b.WriteString("tls: {}" + eol() + "\n")
		note(0)
	}
	text := b.String()
	if rnd.Intn(5) == 0 {
		text = strings.TrimSuffix(text, "\n")
	}
	if rnd.Intn(5) == 0 {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	return text, names
}

func TestRandomCommentedFiles(t *testing.T) {
	rounds := 600
	if testing.Short() {
		rounds = 100
	}
	for seed := range rounds {
		rnd := rand.New(rand.NewSource(int64(seed)))
		text, names := randomFile(rnd)
		name := names[rnd.Intn(len(names))]
		b := newRawBox(t, text)
		if _, p := yamlrt.ParseSource(text, yamlrt.NewTextHider(), nil); p != nil {
			t.Fatalf("seed %d: %v\n%s", seed, p, text)
		}
		view := b.get(name)
		r := RawSave(b.env, name, RawSaveInput{Content: view})
		if got := r.Commit(); got.Outcome != RawSaved {
			t.Fatalf("seed %d: unchanged save: %s\n%s\n---\n%s", seed, got.Reason(), text, view)
		}
		if got := b.read("dynamic.yml"); got != text && strings.Contains(text, "#") {
			t.Fatalf("seed %d: unchanged save of %s changed the file\n%q\n%q", seed, name, text, got)
		}
		line := "service: "
		edited := strings.Replace(view, line, "priority: 7\x00", 1)
		edited = strings.Replace(edited, "priority: 7\x00", line, 1)
		i := strings.Index(edited, line)
		head := edited[strings.LastIndex(edited[:i], "\n")+1 : i]
		if strings.TrimSpace(head) != "" {
			edited = strings.Replace(edited, "service: ", "priority: 7, service: ", 1)
		} else {
			edited = edited[:i] + "priority: 7 # new\n" + head + edited[i:]
		}
		before := b.read("dynamic.yml")
		if r := b.save(name, edited); r.Outcome != RawSaved {
			t.Fatalf("seed %d: %s\n%s\n---\n%s", seed, r.Reason(), before, edited)
		}
		after := b.read("dynamic.yml")
		var left []string
		for _, l := range strings.Split(after, "\n") {
			if strings.TrimSpace(strings.TrimSuffix(l, "\r")) == "priority: 7 # new" {
				continue
			}
			left = append(left, strings.Replace(l, "priority: 7, ", "", 1))
		}
		direct := newTextRun(b.env.forEditor().fresh())
		direct.env.found = &foundTarget{}
		os.WriteFile(b.env.Paths[0], []byte(before), 0o644)
		inFile := direct.getText(name).Body["raw"] == view
		os.WriteFile(b.env.Paths[0], []byte(after), 0o644)
		if !inFile {
			for _, c := range commentsOf(t, before) {
				if !strings.Contains(after, c.Text) {
					t.Fatalf("seed %d: %s lost\n%s\n---\n%s", seed, c.Text, before, after)
				}
			}
		} else if got := strings.Join(left, "\n"); got != before && squeezed(got) != squeezed(before) {
			t.Fatalf("seed %d: edit of %s changed more\n%s\n---\n%s", seed, name, before, after)
		}
		again := b.get(name)
		if squeezed(again) != squeezed(edited) {
			t.Fatalf("seed %d: read back\n%s\n---\n%s", seed, edited, again)
		}
		if r := b.save(name, "{}\n"); r.Outcome != RawSaved {
			t.Fatalf("seed %d: delete %s: %s\n%s", seed, name, r.Reason(), after)
		}
		if r := RawGet(b.env, name); r.Outcome != RawNotFound {
			t.Fatalf("seed %d: %s still there", seed, name)
		}
		for _, other := range names {
			if other != name {
				b.get(other)
			}
		}
	}
}

func commentsOf(t *testing.T, text string) []yamlrt.Comment {
	t.Helper()
	src, p := yamlrt.ParseSource(text, yamlrt.NewTextHider(), nil)
	if p != nil {
		t.Fatal(p)
	}
	return src.Comments
}

func squeezed(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}
