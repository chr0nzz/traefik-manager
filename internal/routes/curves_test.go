package routes

import (
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

func TestNewCurvesCountsNamesNotPlaces(t *testing.T) {
	profile := func(name, curves string) string {
		return "tls:\n  options:\n    " + name + ":\n      curvePreferences: " + curves + "\n"
	}
	for _, tc := range []struct{ name, before, after, want string }{
		{"new", "", profile("a", "[MLKEM1024, X25519]"), "MLKEM1024"},
		{"kept", profile("a", "[MLKEM1024]"), profile("a", "[MLKEM1024]") + "      sniStrict: true\n", ""},
		{"renamed", profile("a", "[MLKEM1024]"), profile("b", "[MLKEM1024]"), ""},
		{"copied", profile("a", "[MLKEM1024]"), profile("a", "[MLKEM1024]") + "    b: {curvePreferences: [MLKEM1024]}\n", "MLKEM1024"},
		{"other spelling", profile("a", "[MLKEM1024]"), profile("a", "[mlkem1024]"), "mlkem1024"},
		{"a name nobody knows", "", profile("a", "[nonsense]"), "nonsense"},
		{"another key", "", "x: [MLKEM1024]\n", ""},
		{"a field of a plugin", "", "http:\n  middlewares:\n    a: {plugin: {b: {curvePreferences: [MLKEM1024]}}}\n", ""},
		{"a field of the static config of a plugin", "", "experimental: {plugins: {b: {settings: {curvePreferences: [MLKEM1024]}}}}\n", ""},
		{"Traefik reads keys in any case", "", "http:\n  ServersTransports:\n    a: {CurvePreferences: [MLKEM1024]}\n", "MLKEM1024 " + inTransport},
		{"a comment", "", "# curvePreferences: [MLKEM1024]\nhttp: {}\n", ""},
		{"a template", "", profile("a", "['{{ env \"C\" }}']"), ""},
		{"an anchor", "", "x: &c [MLKEM1024]\n" + profile("a", "*c"), "MLKEM1024"},
		{"repair of broken YAML", "tls: [\n" + profile("a", "[MLKEM1024]"), profile("a", "[MLKEM1024]"), ""},
		{"TCP and static", "", "tcp:\n  serversTransports:\n    a: {tls: {curvePreferences: [MLKEM1024]}}\nserversTransport: {curvePreferences: [SecP256r1MLKEM768]}\n", "MLKEM1024 SecP256r1MLKEM768 " + inTransport},
	} {
		if got := strings.Join(NewCurves(tc.before, tc.after), " "); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestCurveVerdicts(t *testing.T) {
	for _, tc := range []struct{ version, name, code string }{
		{"3.8.3", "MLKEM1024", ""}, {"3.8.0", "MLKEM1024", "curve_not_accepted"}, {"v3.3.7", "X25519MLKEM768", "curve_none_accepted"},
		{"3.8.3", "nonsense", "curve_not_accepted"}, {"3.9.1", "nonsense", "curve_newer"}, {"3.6.26", "MLKEM1024", "curve_newer"}, {"2.11.68", "nonsense", "curve_newer"}, {"3.6.26", "X25519MLKEM768", ""}, {"3.6.25", "MLKEM1024", "curve_not_accepted"}, {"", "MLKEM1024", "curve_unchecked"}, {"3.9.0-rc.1", "MLKEM1024", "curve_unchecked"},
	} {
		v := JudgeCurves(tc.version, []string{tc.name})
		if (v == nil) != (tc.code == "") || v != nil && (v.Code != tc.code || v.Refused == (tc.code == "curve_unchecked" || tc.code == "curve_newer") || strings.Contains(v.Text(nil), "%(")) {
			t.Errorf("%s %s: %+v", tc.version, tc.name, v)
		}
	}
}

const transportCurves = "http:\n  serversTransports:\n    st:\n      curvePreferences: [CurveP256]\n"

func TestTransportCurvesNeedAVersionThatKnowsThem(t *testing.T) {
	tcp := "tcp:\n  serversTransports:\n    st:\n      tls:\n        curvePreferences: []\n"
	static := "serversTransport:\n  curvePreferences: [CurveP256]\n"
	profile := "tls:\n  options:\n    a:\n      curvePreferences: [CurveP256]\n"
	for _, tc := range []struct {
		before, after, version, want string
	}{
		{"", transportCurves, "3.8.1", "curve_no_field"}, {"", tcp, "v3.7.21", "curve_no_field"}, {"", static, "3.6.25", "curve_no_field"}, {"", transportCurves, "2.11.65", "curve_no_field"},
		{"", transportCurves, "3.8.2", ""}, {"", transportCurves, "3.7.22", ""}, {"", transportCurves, "2.11.66", ""}, {"", transportCurves, "", ""}, {"", transportCurves, "3.9.0", ""},
		{"", profile, "3.8.1", ""}, {transportCurves, transportCurves + "# more\n", "3.8.1", ""}, {transportCurves + "  : [\n", transportCurves, "3.8.1", ""},
	} {
		v, code := JudgeCurves(tc.version, NewCurves(tc.before, tc.after)), ""
		if v != nil {
			code = v.Code
		}
		if code != tc.want || v != nil && (!v.Refused || !strings.Contains(v.Text(nil), strings.TrimPrefix(tc.version, "v"))) {
			t.Errorf("%q on %s: %+v", tc.after, tc.version, v)
		}
	}
}

func TestARestoreOnlyWarnsAboutCurves(t *testing.T) {
	names := "tls:\n  options:\n    a:\n      curvePreferences: [MLKEM1024]\n"
	for _, tc := range []struct{ before, after, version, want string }{
		{"", names, "3.8.0", "does not accept MLKEM1024 as a curve preference. Everything in the restored files"},
		{"", transportCurves, "3.8.0", "It does not read a restored file that has them"},
		{"", names, "", "is not known"}, {"", names, "3.8.3", ""}, {names, names, "3.8.0", ""}, {names, "", "3.8.0", ""},
	} {
		notes := WayAfterRestore(t.Context(), i18n.Null, [][2]string{{"a.yml", tc.before}}, [][2]string{{"a.yml", tc.after}}, WayLive{Version: func() string { return tc.version }}, nil)
		if tc.want == "" && len(notes) > 0 || tc.want != "" && (len(notes) != 1 || !strings.Contains(notes[0], tc.want)) {
			t.Errorf("%q on %s: %q", tc.after, tc.version, notes)
		}
	}
}
