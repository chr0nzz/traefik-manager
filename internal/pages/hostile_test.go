package pages

import (
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/localetest"
	"github.com/chr0nzz/traefik-manager/internal/pagecorpus"
	"golang.org/x/net/html"
)

const plain = "zq9plain"

var hostile = []string{
	`a'b"c<img src=x onerror=alert(1)>&amp;` + "`${1}`" + `{{ 7*7 }}\` + "\u2028é😀" + `</script><!--`,
	`</script><script>alert(3)</script>`,
	`x' onclick='alert(4)`,
	`x" onclick="alert(5)`,
	`');alert(6);//`,
	"`${alert(7)}`",
	`javascript:alert(8)`,
	"</textarea></title></style><script>alert(9)</script>",
}

func fullIndex(common Common, v string) Index {
	common.CSRFToken, common.DefaultTheme, common.AssetVersion, common.LanguageSetting = v, v, v, v
	return Index{Common: common,
		Flashes:       []gate.Flash{{Category: v, Message: v}, {Category: "success", Message: v}, {Category: "error", Message: v}},
		Apps:          []any{map[string]any{"name": v, "rule": v, v: []any{v, map[string]any{"x": v}}}},
		Middlewares:   []Middleware{{ConfigFile: v, Name: v, Type: "tcp", YAML: v}, {Name: v, Type: "http", YAML: v}},
		Domains:       []string{v, v},
		CertResolvers: []string{v},
		ConfigFiles:   []ConfigFile{{Label: v, Path: v}},
		MultiConfig:   true, ConfigDirSet: true, AuthEnabled: true, NoAuth: true, CrowdSecEnabled: true,
		LogLineSteps: []int64{50, -7}, UIPrefs: map[string]any{v: v},
	}
}

func signedOutPages(common Common, v string) map[string]Page {
	common.CSRFToken, common.DefaultTheme, common.AssetVersion = v, v, v
	in := NewSignIn(common, v)
	in.Flashes = []gate.Flash{{Category: v, Message: v}, {Category: "error", Message: v}}
	in.Next, in.OIDCDisplayName = v, v
	in.LocalAuthEnabled, in.TempPasswordHint, in.OIDCEnabled = true, true, true
	setup := NewSetup(common, v)
	setup.Domains, setup.DetectedTabs = []string{v, v}, []string{v}
	setup.CertResolver, setup.TraefikAPIURL = v, v
	setup.DetectedDomain, setup.DetectedService, setup.DetectedEntryPoint = v, v, v
	setup.URLLanguage = v
	reset := NewReset(common, v)
	reset.OTPRequired = true
	return map[string]Page{"sign in": in, "setup": setup, "reset": reset, "code": NewCode(common, v), "forced": NewForceChange(common, v)}
}

func shape(t *testing.T, page string) []string {
	t.Helper()
	var out []string
	z := html.NewTokenizer(strings.NewReader(page))
	for {
		if z.Next() == html.ErrorToken {
			return out
		}
		tok := z.Token()
		if tok.Type == html.TextToken {
			continue
		}
		s := tok.Type.String() + " " + tok.Data
		for _, a := range tok.Attr {
			s += " " + a.Key
			if a.Key == "href" || a.Key == "src" || a.Key == "action" {
				if strings.HasPrefix(strings.ToLower(strings.TrimSpace(a.Val)), "javascript:") {
					t.Errorf("a script as an address: %s=%s", a.Key, a.Val)
				}
			}
		}
		out = append(out, s)
	}
}

func TestHostileValuesStayValues(t *testing.T) {
	js, cats := pagecorpus.NewScripts(t), i18n.Load(localetest.Dir(t))
	p := &Pages{}
	render := func(page Page) string {
		body, err := p.Render(cats, page)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	all := func(v string) map[string]Page {
		common := p.common(cats, place{tag: "fr", basePath: "/tm", scriptRoot: "/tm/fr", path: "/", query: "a=" + v})
		out := signedOutPages(common, v)
		out["index"] = fullIndex(common, v)
		return out
	}
	known := all(plain)
	for _, v := range hostile {
		for name, page := range all(v) {
			want, got := render(known[name]), render(page)
			a, b := shape(t, want), shape(t, got)
			if len(a) != len(b) {
				t.Errorf("%s with %q: %d tags instead of %d", name, v, len(b), len(a))
			}
			for i := range min(len(a), len(b)) {
				if a[i] != b[i] {
					t.Errorf("%s with %q: tag %s, with a plain value %s", name, v, b[i], a[i])
					break
				}
			}
			diffs := js.Compare(want, got, 1000)
			if len(diffs) < 3 {
				t.Errorf("%s with %q: only %d places hold the value", name, v, len(diffs))
			}
			for _, d := range diffs {
				if inCode := strings.Contains(d, "attribute on") || (strings.Contains(d, ", <script>: ") && !strings.Contains(d, ">: attribute ")); inCode &&
					!strings.Contains(d, `v1 has string`) && !strings.Contains(d, "JSON string") && !strings.Contains(d, "property") {
					t.Errorf("%s with %q: code changes: %s", name, v, d)
				}
			}
		}
	}
}

func TestHostilePathsInTheBasePathStayInTheAddress(t *testing.T) {
	cats := i18n.Load(localetest.Dir(t))
	p := &Pages{}
	for _, v := range []string{`/t'"<m>`, `/x" onload="alert(1)`, "/</script><script>alert(1)</script>"} {
		common := p.common(cats, place{tag: "en", basePath: v, scriptRoot: v, path: "/"})
		for name, page := range map[string]Page{"index": Index{Common: common}, "sign in": NewSignIn(common, "")} {
			common.BasePath, common.scriptRoot = "/tm", "/tm"
			body, err := p.Render(cats, page)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(body), "alert(1)<") || strings.Contains(string(body), v) {
				t.Errorf("%s: the base path %s is in the page as it is", name, v)
			}
		}
	}
}
