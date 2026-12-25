package launcher

import (
	"strings"
	"testing"
)

func TestAQuoteInTheNameOfASettingIsSaidOnce(t *testing.T) {
	const settings = "setup_complete: true\npassword_hash: x\notp_enabled: false\n"
	const said = "in the name of a setting"
	p := newProgram(t, settings+"# auth_enabled\": 1\nauth_enabled\": false\ntraefik_api_password\":very-hidden: 5\ndomains: [a.test]\n")
	p.start()
	p.stop()
	log := p.logs.String()
	want := "[WARNING] [traefik-manager] " + p.path + ": a quote is missing or too many in the name of a setting, so it is ignored: line 5 auth_enabled, line 6 traefik_api_password."
	if strings.Count(log, said) != 1 || !strings.Contains(log, want) || strings.Contains(log, "very-hidden") || strings.Contains(log, "Could not store") {
		t.Errorf("log\n%s", log)
	}
	if !strings.Contains(log, "Auth Enabled:   True") {
		t.Errorf("the setting counts\n%s", log)
	}
	if text := p.read(); !strings.Contains(text, "a.test") || !strings.Contains(text, "auth_enabled\": false") {
		t.Errorf("the file changed: %s", text)
	}
	for _, text := range []string{settings + "ui_prefs: {'a\"b': 1}\ncert_resolver: \"it's\"\n", settings + "\"auth_enabled\": true\n'cert_resolver': le\n"} {
		p := newProgram(t, text)
		p.start()
		p.stop()
		if log := p.logs.String(); strings.Contains(log, said) {
			t.Errorf("%q\n%s", text, log)
		}
	}
}
