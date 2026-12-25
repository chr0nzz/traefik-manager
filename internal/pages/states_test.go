package pages

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/localetest"
	"github.com/chr0nzz/traefik-manager/internal/pagecorpus"
	"golang.org/x/net/html"
)

type v1Page struct {
	t    *testing.T
	id   string
	text string
	root *html.Node
}

func readV1(t *testing.T, id, page string) *v1Page {
	t.Helper()
	root, err := html.Parse(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	return &v1Page{t, id, page, root}
}

func attr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

func (p *v1Page) find(match func(*html.Node) bool) *html.Node {
	for n := range p.root.Descendants() {
		if n.Type == html.ElementNode && match(n) {
			return n
		}
	}
	return nil
}

func (p *v1Page) byID(id string) *html.Node {
	return p.find(func(n *html.Node) bool { return attr(n, "id") == id })
}

func (p *v1Page) input(name string) string {
	if n := p.find(func(n *html.Node) bool { return n.Data == "input" && attr(n, "name") == name }); n != nil {
		return attr(n, "value")
	}
	return ""
}

func content(n *html.Node) string {
	var b strings.Builder
	for d := range n.Descendants() {
		if d.Type == html.TextNode {
			b.WriteString(d.Data)
		}
	}
	return b.String()
}

func (p *v1Page) banner(class string) string {
	n := p.find(func(n *html.Node) bool { return attr(n, "class") == class })
	if n == nil {
		return ""
	}
	return strings.TrimSpace(content(n))
}

func (p *v1Page) script(name string, into any) {
	p.t.Helper()
	m := regexp.MustCompile(`(?m)` + regexp.QuoteMeta(name) + ` *= (.*);(?:</script>)?$`).FindStringSubmatch(p.text)
	if m == nil {
		p.t.Fatalf("%s: no %s in the page of v1", p.id, name)
	}
	if err := json.Unmarshal([]byte(m[1]), into); err != nil {
		p.t.Fatalf("%s: %s: %v", p.id, name, err)
	}
}

func (p *v1Page) theme() string {
	m := regexp.MustCompile(`(?:TM_DEFAULT_THEME = |getItem\((?:'tm-theme'|THEME_KEY)\) \|\| )'([^']*)'`).FindStringSubmatch(p.text)
	if m == nil {
		p.t.Fatalf("%s: no theme in the page of v1", p.id)
	}
	return m[1]
}

func flashesOf(t *testing.T, c pagecorpus.Case) []gate.Flash {
	var s struct {
		Flashes []map[string][2]string `json:"_flashes"`
	}
	if err := json.Unmarshal(c.Session, &s); err != nil {
		t.Fatal(err)
	}
	var out []gate.Flash
	for _, f := range s.Flashes {
		out = append(out, gate.Flash{Category: f[" t"][0], Message: f[" t"][1]})
	}
	return out
}

func signedOutPage(sample *i18n.Catalogs, c pagecorpus.Case, p *v1Page, common Common) (Page, string) {
	common.CSRFToken = p.input("csrf_token")
	common.DefaultTheme = p.theme()
	message := p.banner("banner banner-error")
	switch {
	case strings.Contains(p.text, "/login/otp"):
		return NewCode(common, message), "code"
	case strings.Contains(p.text, "TEMP_PW_MODE ="):
		page := NewSetup(common, "")
		page.Error = content(p.byID("globalErrorMsg"))
		page.TraefikAPIURL = attr(p.byID("s_apiurl"), "value")
		page.Domains = []string{attr(p.byID("s_domains"), "value")}
		page.CertResolver = attr(p.byID("s_resolver"), "value")
		page.DetectedDomain = attr(p.byID("s_self_domain"), "value")
		page.DetectedService = attr(p.byID("s_self_service"), "value")
		page.DetectedEntryPoint = attr(p.byID("s_self_entrypoint"), "value")
		p.script("TEMP_PW_MODE", &page.TempPasswordMode)
		p.script("DETECTED_TABS", &page.DetectedTabs)
		return page, "setup"
	case p.byID("current") != nil:
		page := NewReset(common, message)
		page.OTPRequired = p.byID("code") != nil
		return page, "reset"
	case strings.Contains(p.text, "/force-change-password"):
		return NewForceChange(common, message), "forced change"
	}
	page := NewSignIn(common, "")
	page.LocalAuthEnabled = p.byID("password") != nil
	page.Next = p.input("next")
	page.Flashes = flashesOf(p.t, c)
	banners := p.banners()
	for _, b := range banners[len(page.Flashes):] {
		if attr(b, "class") == "banner banner-info" {
			page.TempPasswordHint = true
			continue
		}
		page.Error = strings.TrimSpace(content(b))
	}
	if n := p.find(func(n *html.Node) bool {
		return n.Data == "a" && strings.HasSuffix(attr(n, "href"), "/auth/oidc/login")
	}); n != nil {
		page.OIDCEnabled = true
		before, after, _ := strings.Cut(sample.For(common.HTMLLang).Gettext("Sign in with %(oidc_display_name)s"), "%(oidc_display_name)s")
		page.OIDCDisplayName = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(content(n)), strings.TrimSpace(before)), strings.TrimSpace(after)))
	}
	return page, "sign in"
}

func (p *v1Page) banners() []*html.Node {
	var out []*html.Node
	for n := range p.root.Descendants() {
		if strings.HasPrefix(attr(n, "class"), "banner banner-") {
			out = append(out, n)
		}
	}
	return out
}

func placeOf(corpus *pagecorpus.Corpus, cats *i18n.Catalogs, c pagecorpus.Case, p *v1Page) place {
	env := corpus.Meta.Settings[c.Setting].Env
	raw, query, _ := strings.Cut(c.Path, "?")
	at := place{basePath: gate.BasePath(env["BASE_PATH"]), query: query}
	at.path, _ = url.PathUnescape(raw)
	at.path = strings.TrimPrefix(at.path, at.basePath)
	at.scriptRoot = at.basePath
	if first, rest, _ := strings.Cut(strings.TrimPrefix(at.path, "/"), "/"); cats.Normalize(first) == first && first != "" {
		at.inURL, at.path = first, "/"+rest
		at.scriptRoot += "/" + first
	}
	at.tag = attr(p.find(func(n *html.Node) bool { return n.Data == "html" }), "lang")
	return at
}

func TestSignInAndSetupPagesFromTheirData(t *testing.T) {
	corpus, js, cats := pagecorpus.Load(t), pagecorpus.NewScripts(t), i18n.Load(localetest.Dir(t))
	pages := &Pages{AssetVersion: corpus.AssetVersion}
	kinds, langs := map[string]int{}, map[string]bool{}
	for _, c := range corpus.Cases {
		if c.Runs == nil || c.Endpoint == "index" {
			continue
		}
		id := c.Setting + "/" + c.Request
		p := readV1(t, id, c.Page)
		page, kind := signedOutPage(cats, c, p, pages.common(cats, placeOf(corpus, cats, c, p)))
		kinds[kind]++
		langs[page.language()] = true
		body, err := pages.Render(cats, page)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		for _, d := range js.Compare(c.Page, string(body), 5) {
			t.Errorf("%s (%s): %s", id, kind, d)
		}
	}
	for kind, least := range map[string]int{"sign in": 150, "code": 30, "setup": 100, "reset": 60, "forced change": 40} {
		if kinds[kind] < least {
			t.Errorf("only %d pages for %s", kinds[kind], kind)
		}
	}
	if len(langs) != len(corpus.Languages) {
		t.Errorf("%d of %d languages", len(langs), len(corpus.Languages))
	}
	t.Log(kinds)
}
