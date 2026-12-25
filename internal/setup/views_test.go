package setup

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
	"github.com/chr0nzz/traefik-manager/internal/pages"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

var (
	langRe   = regexp.MustCompile(`<html lang="([^"]*)" dir="([^"]*)"`)
	bannerRe = regexp.MustCompile(`(?s)<div (?:id="globalError" )?class="banner banner-(\w+)[^"]*"[^>]*>(.*?)</div>`)
	inputRe  = regexp.MustCompile(`<input type="(?:hidden|text)"[^>]* name="(\w+)"[^>]*? value="([^"]*)"`)
	fieldRe  = regexp.MustCompile(`<input type="password"[^>]* name="(\w+)"`)
	formRe   = regexp.MustCompile(`<form[^>]* action="([^"]*)"`)
	tagRe    = regexp.MustCompile(`<[^>]*>`)
)

func summary(page string) string {
	var out [][]string
	add := func(re *regexp.Regexp, row func(m []string) []string) {
		for _, m := range re.FindAllStringSubmatch(page, -1) {
			out = append(out, row(m))
		}
	}
	add(langRe, func(m []string) []string { return []string{"lang", m[1], m[2]} })
	add(bannerRe, func(m []string) []string {
		return []string{"banner", m[1], strings.Join(strings.Fields(html.UnescapeString(tagRe.ReplaceAllString(m[2], " "))), " ")}
	})
	add(inputRe, func(m []string) []string { return []string{"input", m[1], html.UnescapeString(m[2])} })
	add(fieldRe, func(m []string) []string { return []string{"field", m[1]} })
	add(formRe, func(m []string) []string { return []string{"form", html.UnescapeString(m[1])} })
	b, _ := json.Marshal(out)
	return string(b)
}

type extra struct {
	Docker json.RawMessage `json:"docker"`
	Git    *string         `json:"git"`
	Asked  *struct {
		URL      string `json:"url"`
		Username string `json:"username"`
		Token    string `json:"token"`
	} `json:"git_asked"`
}

func extras(t *testing.T, path string) []extra {
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Cases []extra `json:"cases"`
	}
	if err := json.NewDecoder(zr).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v.Cases
}

type scriptedGit struct {
	t        *testing.T
	id       string
	want     extra
	resolver reach.Resolver
	asked    bool
}

func (g *scriptedGit) Test(ctx context.Context, rem gitbackup.Remote) error {
	if !gitbackup.ValidURL(rem.URL) {
		return &gitbackup.Failure{Reason: gitbackup.BadScheme}
	}
	host := rem.URL[strings.Index(rem.URL, "://")+3:]
	host = host[strings.LastIndex(strings.SplitN(host, "/", 2)[0], "@")+1:]
	addrs, err := g.resolver.LookupNetIP(ctx, "ip", strings.SplitN(host, "/", 2)[0])
	if err != nil || refusedAddress(addrs) {
		return &gitbackup.Failure{Reason: gitbackup.BadAddress}
	}
	g.asked = true
	if rem.Token == "" {
		rem.Username = ""
	}
	if w := g.want.Asked; w == nil || w.URL != rem.URL || w.Username != rem.Username || w.Token != rem.Token {
		g.t.Errorf("%s: git asked %+v, v1 %+v", g.id, rem, w)
	}
	if g.want.Git == nil {
		return nil
	}
	return &gitbackup.Failure{Step: gitbackup.StepPush, Detail: gitbackup.Redact(*g.want.Git, rem.Token, rem.URL)}
}

func refusedAddress(addrs []netip.Addr) bool {
	for _, a := range addrs {
		if reach.Blocked(a) {
			return true
		}
	}
	return len(addrs) == 0
}

func hashOnce(t *testing.T) {
	real, made := hashPassword, map[string]string{}
	hashPassword = func(password string) (string, error) {
		if h, ok := made[password]; ok {
			return h, nil
		}
		h, err := real(password)
		made[password] = h
		return h, err
	}
	t.Cleanup(func() { hashPassword = real })
}

func TestViewsMatchV1(t *testing.T) {
	hashOnce(t)
	path := filepath.Join("testdata", "views.json.gz")
	m, cases := viewtest.Load(t, path)
	more := extras(t, path)
	kinds, differ := map[int]int{}, 0
	for _, c := range cases {
		kinds[c.Status]++
		if c.Differs {
			differ++
		}
	}
	if len(cases) < 5000 || kinds[200] == 0 || kinds[302] == 0 || kinds[403] == 0 || kinds[404] == 0 || kinds[429] == 0 || kinds[503] == 0 || differ == 0 {
		t.Fatalf("%d cases, %v, %d differ", len(cases), kinds, differ)
	}
	shared, i := &pages.Pages{}, -1
	var git *scriptedGit
	viewtest.RunCases(t, m, cases, func(d viewtest.Deps) map[string]gate.Handler {
		if i >= 0 && !cases[i].Differs && git.asked != (more[i].Asked != nil) {
			t.Errorf("%s: git asked %v", git.id, git.asked)
		}
		i++
		docker := &fakeDocker{}
		if string(more[i].Docker) == `"refused"` {
			docker.status = http.StatusForbidden
		} else {
			docker.list = containers(t, more[i].Docker)
		}
		git = &scriptedGit{t: t, id: cases[i].Setting + "/" + cases[i].Caller + "/" + cases[i].Request, want: more[i], resolver: d.Reach.Resolver}
		return newAPI(d, shared, "1", docker, git).Handlers()
	}, func(i int) viewtest.SamePage {
		if !strings.HasPrefix(cases[i].RespBody, `[["lang"`) {
			return nil
		}
		return func(id string, res *http.Response, body []byte) {
			var rows any
			if err := json.Unmarshal([]byte(cases[i].RespBody), &rows); err != nil {
				t.Fatal(err)
			}
			want, _ := json.Marshal(rows)
			if got := summary(string(body)); got != string(want) {
				t.Errorf("%s: page\n got %s\nwant %s", id, got, want)
			}
		}
	})
}
