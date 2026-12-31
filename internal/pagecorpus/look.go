package pagecorpus

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	blueOfV1   = regexp.MustCompile(`rgba\(\s*36\s*,\s*161\s*,\s*222\s*,\s*([\d.]+)\s*\)`)
	themeOfV1  = regexp.MustCompile(`(?:TM_DEFAULT_THEME = |getItem\((?:'tm-theme'|THEME_KEY)\) \|\| )'([^']*)'`)
	staysBlue  = regexp.MustCompile(`--tm-accent:\s*var\(--blue\)`)
	infoBanner = regexp.MustCompile(`(?s)id="staticSetupBanner".*?</p>`)

	oldTheme = []*regexp.Regexp{
		regexp.MustCompile(`(?s) *<button[^>]*onclick="cycleTheme\(\)".*?</button>\n?`),
		regexp.MustCompile(`(?s) *var t = localStorage\.getItem\('tm-theme'\) \|\| window\.TM_DEFAULT_THEME;.*?'data-tm-pref', t\);\n\n?`),
		regexp.MustCompile(`(?s) *\(function\(\) \{\n *var t = localStorage\.getItem\('tm-theme'\).*?\}\)\(\);\n`),
		regexp.MustCompile(`(?s) *\.theme-toggle \{.*?html:not\(\[data-tm-pref\]\)[^\n]*\n`),
		regexp.MustCompile(`(?s)const THEME_KEY = 'tm-theme';.*?applyTheme\(localStorage\.getItem\(THEME_KEY\)[^\n]*\n`),
		regexp.MustCompile(`let setupTheme = [^\n]*\n`),
		regexp.MustCompile(` *localStorage\.setItem\(THEME_KEY, pref\);\n`),
	}
	newLook = []*regexp.Regexp{
		regexp.MustCompile(` *<script src="[^"]*/static/js/(look|customize|nav|tip)\.js[^"]*"></script>\n?`),
		regexp.MustCompile(`(?s) *<button[^>]*id="customizeBtn".*?</button>\n?`),
		regexp.MustCompile(`(?s)<aside id="customizePanel".*?</aside>\n?`),
		regexp.MustCompile(`(?s) *<div id="dashOptions".*?<div id="dashSections"></div>\s*</div>\n`),
		regexp.MustCompile(` *if \(server\.density[^\n]*\n`),
		regexp.MustCompile(` *(window\.TM_LOOK = |TMLook\.(apply|waiting)\()[^\n]*\n`),
		regexp.MustCompile(`function applyTheme\(mode\)[^\n]*\n`),
		regexp.MustCompile(`let setupTheme = [^\n]*\n`),
	}
	modeRow = regexp.MustCompile(`(?s)<div class="sc-set-n">[^<]*</div>\s*<div class="sc-set-d">[^<]*(<button[^>]*toggleCustomize[^>]*>[^<]*</button>)?</div>(\s*</div>\s*<div class="sc-set-v"><div[^>]*>)?(\s*<div class="seg">)?\s*(<button type="button" id="th(eme-opt)?-dark")`)
)

var serverSwitch = strings.NewReplacer(
	`    Object.keys(_agentRegistry).forEach(id => delete _agentRegistry[id]);
`, "",
	`    const now = _activeAgent && _agentRegistry[_activeAgent.id];
    if (_activeAgent && (!now || now.url !== _activeAgent.url)) switchServer(now ? now.id : null);
    if (now) _activeAgent = now;
`, `    if (_activeAgent && _agentRegistry[_activeAgent.id]) _activeAgent = _agentRegistry[_activeAgent.id];
`,
	`    if ((agent ? String(agent.id) : '') !== _serverNow() || agent && agent.url !== _activeAgent.url) _leaveServer();
`, "",
	`    if (typeof window._lgServerChanged === 'function') window._lgServerChanged();
`, "",
	`    if (sm && sm.style.display !== 'none' && typeof _loadAboutAgentInfo === 'function') { _updateSettingsSidebarForAgent(!!agent); _loadAboutAgentInfo(); }
`, `    if (sm && sm.style.display !== 'none' && typeof _loadAboutAgentInfo === 'function') _loadAboutAgentInfo();
`,
)

func withoutLook(page string, parts []*regexp.Regexp) string {
	for _, p := range parts {
		page = p.ReplaceAllString(page, "")
	}
	return modeRow.ReplaceAllString(page, "$2$3$4")
}

func withAccent(t *testing.T, page string) string {
	t.Helper()
	banner := infoBanner.FindString(page)
	page = staysBlue.ReplaceAllString(page, "--tm-accent: @blue@")
	page = strings.ReplaceAll(page, "var(--blue)", "var(--accent)")
	page = strings.ReplaceAll(page, "@blue@", "var(--blue)")
	page = strings.Replace(page, `id="noAuthBanner" style="background:var(--red);color:#fff;`, `id="noAuthBanner" style="background:var(--red);color:var(--bg);`, 1)
	if banner != "" {
		page = infoBanner.ReplaceAllLiteralString(page, banner)
	}
	return blueOfV1.ReplaceAllStringFunc(page, func(m string) string {
		part, err := strconv.ParseFloat(blueOfV1.FindStringSubmatch(m)[1], 64)
		if err != nil {
			t.Fatal(err)
		}
		return "color-mix(in srgb, var(--accent-tint) " + strconv.FormatFloat(float64(int(part*10000+.5))/100, 'f', -1, 64) + "%, transparent)"
	})
}

func WithoutLook(page string) string { return serverSwitch.Replace(withoutLook(page, newLook)) }
