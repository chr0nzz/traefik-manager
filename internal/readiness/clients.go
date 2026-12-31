package readiness

import "github.com/chr0nzz/traefik-manager/internal/i18n"

const ClientsChecked = "2026-12-30"

type Client struct {
	Product string
	Name    *i18n.Spec
	Since   *i18n.Spec
	Source  string
}

func text(id string) *i18n.Spec { return &i18n.Spec{ID: id} }

const (
	technet = "Microsoft Tech Community, Browsers and Post-Quantum Cryptography, 2026-12"
	android = "developer.android.com, Securing Android's network connections for the quantum era, 2026-12-29"
	apple   = "support.apple.com/en-us/122756"
	chrome  = "Chromium, net/base/features.cc, 132 and 133, 2026-12-31"
	ran     = "2026-12-30"
)

var clients = []Client{
	{"", text("Chrome and Edge on computers and Android"), text("Version 131 on computers, 133 on Android and newer work"), chrome},
	{"", text("Firefox on computers and Android"), text("Version 132 on the desktop, 145 on Android and newer work"), technet},
	{"", text("Every browser and app on iPhone and iPad, also Chrome, Edge and Firefox. Safari on Mac"), text("iOS, iPadOS and macOS 26 and newer work"), apple},
	{"", text("Web pages inside Android apps (WebView)"), text("Version 133 and newer work"), chrome},
	{"", text("Apps on Android, also the Traefik Manager app"), text("Not yet. Planned for January 2027 on Android 12 and newer"), android},
	{"", text("Windows programs that use the encryption of Windows"), text("Only after it is switched on by hand"), technet},
	{"curl", nil, text("With OpenSSL 3.5: Debian 13, Ubuntu 26.04, Alpine 3.22 and newer"), ran},
	{"wget", nil, text("Alpine 3.22 works, Debian and Ubuntu do not"), ran},
	{"", text("Programs written in Go"), text("Built with Go 1.24 and newer"), ran},
	{"Java", nil, text("25.0.5, 27 and newer"), ran},
	{"Python", nil, text("With OpenSSL 3.5 and newer"), ran},
	{"Node.js", nil, text("22.24, 24.22, 26.10 and newer"), ran},
	{"", text("TVs, media players and streaming sticks"), text("Not known. Expect them to be refused"), ""},
	{"", text("Monitoring services"), text("Not known. Expect them to be refused"), ""},
}

func (c Client) source(t *i18n.Translations) string {
	if c.Source != ran {
		return c.Source
	}
	return i18n.Render(&i18n.Spec{ID: "Tried by Traefik Manager in containers, %(date)s", Params: []i18n.Param{param("date", ran)}}, t)
}

func (c Client) name(t *i18n.Translations) string {
	if c.Name == nil {
		return c.Product
	}
	return i18n.Render(c.Name, t)
}
