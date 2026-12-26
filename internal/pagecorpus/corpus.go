package pagecorpus

import (
	"compress/gzip"
	"encoding/json"
	"html"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

type Container struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels"`
}

type Case struct {
	viewtest.Case
	Endpoint string      `json:"endpoint"`
	Docker   []Container `json:"docker"`
	Runs     []int       `json:"page"`
	Page     string      `json:"-"`
	Theme    string      `json:"-"`
}

type Corpus struct {
	Meta         viewtest.Meta
	AssetVersion string
	Languages    []string
	Cases        []Case
}

func Load(t *testing.T) *Corpus {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "pagecorpus", "testdata", "pages.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Meta  json.RawMessage `json:"meta"`
		Pool  []string        `json:"pool"`
		Cases []Case          `json:"cases"`
	}
	if err := json.NewDecoder(zr).Decode(&v); err != nil {
		t.Fatal(err)
	}
	var more struct {
		AssetVersion string   `json:"asset_version"`
		Languages    []string `json:"languages"`
	}
	c := &Corpus{Cases: v.Cases}
	for _, into := range []any{&c.Meta, &more} {
		if err := json.Unmarshal(v.Meta, into); err != nil {
			t.Fatal(err)
		}
	}
	c.AssetVersion, c.Languages = more.AssetVersion, more.Languages
	unpack(t, v.Pool, c.Cases)
	return c
}

func unpack(t *testing.T, pool []string, cases []Case) {
	t.Helper()
	var lines []string
	used := 0
	for i := range cases {
		from := len(lines)
		runs := cases[i].Runs
		for at := 0; at+1 < len(runs); at += 2 {
			back, n := runs[at], runs[at+1]
			if back == 0 {
				lines = append(lines, pool[used:used+n]...)
				used += n
				continue
			}
			start := len(lines) - back
			lines = append(lines, lines[start:start+n]...)
		}
		if m := themeOfV1.FindStringSubmatch(strings.Join(lines[from:], "\n")); m != nil {
			cases[i].Theme = m[1]
		}
		cases[i].Page = withoutLook(withAccent(t, withDecided(t, strings.Join(lines[from:], "\n"))), oldTheme)
	}
	if used != len(pool) {
		t.Fatalf("%d of %d stored lines are used", used, len(pool))
	}
}

const (
	yamlOrigins = "    <div id=\"routeYamlOrigins\" "
	yamlRefusal = `    <div id="routeYamlRefusal" role="alert" class="px-6 py-2 text-xs" style="display:none;flex-shrink:0;border-bottom:1px solid var(--border);background:rgba(239,68,68,0.08);color:var(--text);"></div>`
	dotOfV1     = "${dotId ? ` id=\"${dotId}\"` : ''}"
	dotEscaped  = "${dotId ? ` id=\"${_esc(dotId)}\"` : ''}"
	mwData      = `<button type="button" data-mw='`
	mwDelete    = `onclick='deleteMw(`
	oidcResult  = `<div id="oidcTestResult" `
	oidcAllow   = `                                    <div class="sc-set" data-health="warn">
                                        <div class="sc-set-l">
                                            <div class="sc-set-n"><label for="oidcAllowHttp" class="cursor-pointer">Allow unencrypted provider addresses</label></div>
                                            <div class="sc-set-d">Off by default. Only needed when the provider URL uses https, but the provider itself names http addresses. The client secret is then sent unencrypted.</div>
                                        </div>
                                        <div class="sc-set-v">
                                            <input type="checkbox" id="oidcAllowHttp" class="rounded" style="accent-color:var(--yellow)">
                                        </div>
                                    </div>`
	tcpTimeout   = `<input type="text" name="tcpDialTimeout" `
	threeColumns = `<div class="grid grid-cols-3 gap-3">`
	threeOrOne   = `<div class="grid grid-cols-1 sm:grid-cols-3 gap-3">`
	domainLabel  = `<label id="agentDomainLabel">`
	loginTheme   = "applyTheme(localStorage.getItem(THEME_KEY) || "
	signInNews   = `if (typeof BroadcastChannel === 'function') {
    const news = new BroadcastChannel('tm-sign-in:' + document.querySelector('meta[name="tm-base-path"]').content.replace(/\/$/, ''));
    news.postMessage({ refused: true });
    news.close();
}`
)

var domainsOfV1 = map[string]string{
	"Domeins": "Domeinen", "域名s": "域名", "Доменs": "Домены", "Doménas": "Domény", "Domænes": "Domæner", "도메인s": "도메인", "دامنهs": "دامنه‌ها",
}

func withDecided(t *testing.T, page string) string {
	t.Helper()
	if !strings.Contains(page, yamlOrigins) {
		return signInTellsThePage(t, page)
	}
	var out []string
	kind, refusals, dots, boxes, timeouts, inResult := "", 0, 0, 0, 0, false
	for _, line := range strings.Split(page, "\n") {
		if _, rest, ok := strings.Cut(line, mwData); ok {
			data, _, _ := strings.Cut(rest, "'")
			var mw struct {
				Type *string `json:"type"`
			}
			if err := json.Unmarshal([]byte(html.UnescapeString(data)), &mw); err != nil {
				t.Fatalf("a middleware of a v1 page cannot be read: %v", err)
			}
			kind = "http"
			if mw.Type != nil && *mw.Type != "" {
				kind = *mw.Type
			}
		}
		if at := strings.Index(line, mwDelete); at >= 0 {
			end := strings.Index(line[at:], ")'")
			line = line[:at+end] + `,"` + kind + `"` + line[at+end:]
		}
		if strings.Contains(line, dotOfV1) {
			line = strings.Replace(line, dotOfV1, dotEscaped, 1)
			dots++
		}
		if before, rest, ok := strings.Cut(line, domainLabel); ok {
			label, after, _ := strings.Cut(rest, "<")
			if plural, ok := domainsOfV1[label]; ok {
				line = before + domainLabel + plural + "<" + after
			}
		}
		if last := len(out) - 1; strings.Contains(line, tcpTimeout) && strings.Contains(out[last], threeColumns) {
			out[last] = strings.Replace(out[last], threeColumns, threeOrOne, 1)
			timeouts++
		}
		out = append(out, line)
		if strings.HasPrefix(line, yamlOrigins) {
			out = append(out, yamlRefusal)
			refusals++
		}
		if inResult {
			out = append(out, oidcAllow)
			boxes++
		}
		inResult = strings.Contains(line, oidcResult)
	}
	if refusals != 1 || dots != 1 || boxes != 1 || timeouts != 1 {
		t.Fatalf("a v1 page has %d places for the refusal, %d for the server dot, %d for the OIDC box and %d for the TCP timeouts, want 1 of each", refusals, dots, boxes, timeouts)
	}
	return strings.Join(bannerBesideTheSidebar(t, out), "\n")
}

func signInTellsThePage(t *testing.T, page string) string {
	t.Helper()
	if !strings.Contains(page, `<input type="hidden" name="next" `) && !strings.Contains(page, `/auth/oidc/login" class="btn-secondary"`) {
		return page
	}
	before, rest, found := strings.Cut(page, "\n"+loginTheme)
	line, after, _ := strings.Cut(rest, "\n")
	if !found || strings.Contains(after, loginTheme) {
		t.Fatal("a sign-in page of v1 has no single place for the message to the page that asked")
	}
	return before + "\n" + loginTheme + line + "\n" + signInNews + "\n" + after
}

func bannerBesideTheSidebar(t *testing.T, page []string) []string {
	t.Helper()
	from := slices.IndexFunc(page, func(l string) bool { return strings.HasPrefix(l, `<div id="staticSetupBanner"`) })
	to := slices.IndexFunc(page, func(l string) bool { return strings.HasPrefix(l, `    <div id="storageBanner"`) })
	if from < 0 || to < from+13 {
		t.Fatalf("a v1 page has its banners in lines %d and %d", from, to)
	}
	moved := slices.Concat([]string{`    <div id="staticSetupBanner" style="display:none;margin-bottom:16px">`}, page[from+2:from+11], []string{"    </div>"})
	return slices.Concat(page[:from], page[from+13:to+1], moved, page[to+1:])
}
