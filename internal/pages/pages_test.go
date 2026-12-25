package pages

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/pagecorpus"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

var marker = regexp.MustCompile(`(?i)__TM_TEMPLATE_[0-9a-f]+_\d+__`)

var templateNames = map[string]bool{"index/hostile": true, "index/hostile-file": true}

func handlers(d pagecorpus.Deps) map[string]gate.Handler {
	return (&API{Pages: &Pages{Random: d.Random, AssetVersion: d.AssetVersion},
		Routes: &routesapi.API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Notify: d.Notify, Now: d.Now}}).Handlers()
}

func TestPagesLikeV1(t *testing.T) {
	corpus, js := pagecorpus.Load(t), pagecorpus.NewScripts(t)
	pages, langs, renamed := 0, map[string]bool{}, 0
	for _, c := range corpus.Cases {
		if c.Endpoint != "index" && c.Endpoint != "static_manifest" {
			continue
		}
		if marker.MatchString(c.Page) {
			if !templateNames[c.Request] {
				t.Errorf("%s: v1 shows its marker here", c.Request)
			}
			renamed++
			showsRealNames(t, corpus, c)
			continue
		}
		if c.Runs != nil {
			pages++
			langs[c.Request[:strings.Index(c.Request, "/")]] = true
		}
		pagecorpus.RunCase(t, corpus, js, c, handlers)
	}
	if pages < 80 || len(langs) < len(corpus.Languages) {
		t.Errorf("%d pages, %v", pages, langs)
	}
	if renamed != len(templateNames) {
		t.Errorf("%d pages where v1 shows its marker instead of a name, want %d", renamed, len(templateNames))
	}
}

func showsRealNames(t *testing.T, corpus *pagecorpus.Corpus, c pagecorpus.Case) {
	t.Helper()
	viewtest.RunCases(t, corpus.Meta, []viewtest.Case{c.Case}, func(d viewtest.Deps) map[string]gate.Handler {
		return handlers(pagecorpus.Deps{Deps: d, Case: c, AssetVersion: corpus.AssetVersion})
	}, func(int) viewtest.SamePage {
		return func(id string, res *http.Response, body []byte) {
			res.Header.Del("Content-Length")
			page := string(body)
			if marker.MatchString(page) || !strings.Contains(page, "{{ 7*7 }}") {
				t.Errorf("%s: the name with a template is not shown as it is in the file", id)
			}
			if strings.Contains(page, "<img src=x") {
				t.Errorf("%s: a name became a tag", id)
			}
		}
	})
}

type fromV1 struct {
	t *testing.T
	d pagecorpus.Deps
	p *Pages
}

func (fromV1) Prepare(*gate.Call) bool         { return true }
func (fromV1) Limits(*gate.Call) []*gate.Limit { return nil }

func (h fromV1) Serve(c *gate.Call) gate.Reply {
	for _, s := range *h.d.Case.Sent {
		h.d.Reach.Getter.(reach.Sender).Send(context.Background(), &reach.Request{Method: s.Method, URL: s.URL, Header: s.Headers,
			Timeout: time.Duration(s.Timeout * float64(time.Second))})
	}
	s := h.d.Settings.Load()
	page := indexFrom(readV1(h.t, h.d.Case.Request, h.d.Case.Page))
	page.Common = h.p.Common(c, s)
	page.Flashes = c.TakeFlashes()
	return h.p.Reply(c, page)
}

func indexFrom(p *v1Page) Index {
	var page Index
	var apps string
	m := p.text[strings.Index(p.text, "JSON.parse(")+len("JSON.parse("):]
	if err := json.Unmarshal([]byte(m[:strings.Index(m, ");\n")]), &apps); err != nil {
		p.t.Fatal(err)
	}
	dec := json.NewDecoder(strings.NewReader(apps))
	dec.UseNumber()
	if err := dec.Decode(&page.Apps); err != nil {
		p.t.Fatal(err)
	}
	p.script("window.TM_UI_PREFS", &page.UIPrefs)
	p.script("window.TM_LOG_LINE_STEPS", &page.LogLineSteps)
	p.script("window._hostCsEnabled", &page.CrowdSecEnabled)
	p.script("const availableDomains", &page.Domains)
	p.script("const availableCertResolvers", &page.CertResolvers)
	p.script("const MULTI_CONFIG", &page.MultiConfig)
	p.script("const CONFIG_DIR_SET", &page.ConfigDirSet)
	p.script("const CONFIG_PATHS_LIST", &page.ConfigFiles)
	p.script("let _allMiddlewares", &page.Middlewares)
	page.AuthEnabled = p.byID("sideNavLogoutBtn") != nil
	page.NoAuth = p.byID("noAuthBanner") != nil
	return page
}

func TestIndexPagesFromTheirData(t *testing.T) {
	corpus, js := pagecorpus.Load(t), pagecorpus.NewScripts(t)
	ran := 0
	for _, c := range corpus.Cases {
		if c.Endpoint != "index" || c.Runs == nil || c.Method == http.MethodHead {
			continue
		}
		ran++
		pagecorpus.RunCase(t, corpus, js, c, func(d pagecorpus.Deps) map[string]gate.Handler {
			return map[string]gate.Handler{"index": fromV1{t, d, &Pages{Random: d.Random, AssetVersion: d.AssetVersion}}}
		})
	}
	if ran < 120 {
		t.Fatalf("only %d pages", ran)
	}
}
