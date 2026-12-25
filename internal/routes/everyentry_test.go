package routes

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type entryRun struct {
	t        *testing.T
	path     string
	text     string
	src      *yamlrt.Source
	disabled yamlrt.Map
}

func (e *entryRun) env(only bool) *EditEnv {
	raw := &RawEnv{Paths: []string{e.path}, Realpath: pypath.Realpath, BackupDir: filepath.Dir(e.path), T: i18n.Null}
	return &EditEnv{Raw: raw, Disabled: e.disabled, Ledger: yamlrt.Map{}, onlyText: only}
}

func valuesIn(text string) (yamlrt.Map, bool) {
	s, p := yamlrt.ParseSource(text, yamlrt.NewTextHider(), nil)
	if p != nil {
		return nil, false
	}
	v, ok := s.Values(1 << 20)
	v = normalSections(v)
	for i := range v {
		if block, isMap := v[i].Value.(yamlrt.Map); isMap {
			for j := range block {
				if !truthy(FromPlain(block[j].Value)) {
					block[j].Value = yamlrt.Map{}
				}
			}
		}
	}
	return tidySections(yamlrt.Map{}, v), ok
}

func (e *entryRun) untouched(what, got string, names map[string]bool) {
	e.t.Helper()
	inside := map[int]bool{}
	for _, proto := range protos {
		for _, kind := range []string{"routers", "services", "serversTransports", "middlewares"} {
			c := e.src.Section(proto, kind)
			for _, entry := range c.Entries {
				if names[entry.Name] {
					for l := entry.Head; l < entry.End; l++ {
						inside[l] = true
					}
				}
			}
			if c.Key != nil {
				inside[c.Line] = inside[c.Line] || len(c.Entries) <= len(names)
			}
		}
		if c := e.src.Section(proto); c.Key != nil {
			inside[c.Line] = inside[c.Line] || !strings.Contains(got, proto+":")
		}
	}
	now, i := strings.Split(got, "\n"), 0
	for n, l := range strings.Split(e.text, "\n") {
		if inside[n+1] {
			continue
		}
		for i < len(now) && now[i] != l {
			i++
		}
		if i == len(now) {
			if l == "" || strings.Contains(l, "{") && strings.Contains(l, "}") {
				return
			}
			e.t.Fatalf("%s: line %d %q is gone\n%s\nnow\n%s", what, n+1, l, e.text, got)
		}
		i++
	}
}

func written1(res *EditResult) (string, bool) {
	if res == nil || len(res.writes) != 1 {
		return "", false
	}
	return string(res.writes[0].data), true
}

func TestEveryEntryEditedAsText(t *testing.T) {
	seen := map[string]bool{}
	count, refused, compared := map[string]int{}, map[string]int{}, 0
	dir := t.TempDir()
	for _, v := range loadVectors(t) {
		for _, f := range v.Files {
			text := f[1]
			if seen[text] {
				continue
			}
			seen[text] = true
			src, p := yamlrt.ParseSource(text, yamlrt.NewTextHider(), nil)
			if p != nil {
				continue
			}
			e := &entryRun{t: t, path: filepath.Join(dir, "dynamic.yml"), text: text, src: src, disabled: yamlrt.Map{}}
			if err := os.WriteFile(e.path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			was, _ := valuesIn(text)
			for _, proto := range protos {
				routers, _ := section(was, proto, "routers")
				for _, it := range routers {
					router, isMap := it.Value.(yamlrt.Map)
					if !isMap {
						continue
					}
					svc := svcKey(mapGet(router, "service", it.Key))
					names := map[string]bool{it.Key: true, svc: true, svc + "-transport": true, it.Key + "-transport": true}
					edits := map[string]func(only bool) (*EditResult, error){
						"off": func(only bool) (*EditResult, error) { return Toggle(e.env(only), it.Key, false) },
						"delete": func(only bool) (*EditResult, error) {
							return Delete(e.env(only), DeleteInput{RouterID: it.Key, Protocol: proto})
						},
					}
					if proto == "http" && nameForbidden.FindString(it.Key) == "" {
						form := url.Values{"serviceName": {it.Key}, "originalId": {it.Key}, "isEdit": {"true"}, "protocol": {proto}, "targetIp": {"10.9.9.9"}, "targetPort": {"81"},
							"httpRule": {"Host(`edited.test`)"}, "entryPoints": {"web"}, "certResolver": {"none"}}
						edits["save"] = func(only bool) (*EditResult, error) {
							return Save(e.env(only), SaveInput{Form: form, Settings: saveSettings()})
						}
					}
					for name, edit := range edits {
						what := fmt.Sprintf("%s: %s %s", v.Name, name, it.Key)
						res, err := edit(true)
						if err != nil {
							t.Fatalf("%s: %v", what, err)
						}
						plain, perr := edit(false)
						count[name]++
						if res.Status != 200 {
							refused[fmt.Sprint(res.Body["code"])]++
							if perr == nil && plain.Status == 200 {
								t.Errorf("%s: %v\n%s", what, res.Body["message"], text)
							}
							continue
						}
						got, ok := written1(res)
						if !ok {
							continue
						}
						e.untouched(what, got, names)
						now, ok := valuesIn(got)
						if !ok {
							t.Fatalf("%s: unreadable\n%s", what, got)
						}
						if want, ok := written1(plain); ok && perr == nil && plain.Status == 200 {
							wv, _ := valuesIn(want)
							if !yamlrt.SameValue(now, wv) {
								t.Fatalf("%s: values differ from v1's way\n%s\nas text\n%s\nlike v1\n%s", what, text, got, want)
							}
							compared++
						}
						services, _ := section(was, proto, "services")
						if old, has := services.Get(svc); name == "off" && !(has && !truthy(FromPlain(old))) {
							e.backOn(what, it.Key, proto, svc, got, res, was)
						}
					}
				}
			}
		}
	}
	t.Logf("%v edits, %d compared with v1's bytes, refused %v", count, compared, refused)
	if count["off"] < 1000 || compared < 2000 {
		t.Errorf("too few edits: %v, %d", count, compared)
	}
}

func section(m yamlrt.Map, path ...string) (yamlrt.Map, bool) {
	for _, k := range path {
		v, _ := m.Get(k)
		next, ok := v.(yamlrt.Map)
		if !ok {
			return nil, false
		}
		m = next
	}
	return m, true
}

func (e *entryRun) backOn(what, name, proto, svc, off string, res *EditResult, was yamlrt.Map) {
	e.t.Helper()
	os.WriteFile(e.path, []byte(off), 0o600)
	defer os.WriteFile(e.path, []byte(e.text), 0o600)
	on := &entryRun{t: e.t, path: e.path, text: off, disabled: res.DisabledAfter}
	back, err := Toggle(on.env(false), name, true)
	if err != nil || back.Status != 200 {
		e.t.Fatalf("%s: back on: %v %+v", what, err, back)
	}
	got, ok := written1(back)
	if !ok {
		e.t.Fatalf("%s: back on wrote nothing", what)
	}
	now, _ := valuesIn(got)
	if !yamlrt.SameValue(now, was) {
		e.t.Fatalf("%s: off and on changed values\nwas\n%s\nnow\n%s", what, e.text, got)
	}
	src, p := yamlrt.ParseSource(got, yamlrt.NewTextHider(), nil)
	if p != nil {
		e.t.Fatal(p)
	}
	for _, path := range [][]string{{proto, "routers", name}, {proto, "services", svc}} {
		a, there := e.src.PathLines(path...)
		b, _ := src.PathLines(path...)
		if there && strings.Contains(strings.Join(a, "\n"), "{{") && strings.Join(a, "\n") != strings.Join(b, "\n") {
			e.t.Fatalf("%s: %v written in another way\n%s\n%s", what, path, strings.Join(a, "\n"), strings.Join(b, "\n"))
		}
	}
}
