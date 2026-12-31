package routes

import (
	"strings"
	"testing"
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
		{"Traefik reads keys in any case", "", "http:\n  ServersTransports:\n    a: {CurvePreferences: [MLKEM1024]}\n", "MLKEM1024"},
		{"a comment", "", "# curvePreferences: [MLKEM1024]\nhttp: {}\n", ""},
		{"a template", "", profile("a", "['{{ env \"C\" }}']"), ""},
		{"an anchor", "", "x: &c [MLKEM1024]\n" + profile("a", "*c"), "MLKEM1024"},
		{"repair of broken YAML", "tls: [\n" + profile("a", "[MLKEM1024]"), profile("a", "[MLKEM1024]"), ""},
		{"TCP and static", "", "tcp:\n  serversTransports:\n    a: {tls: {curvePreferences: [MLKEM1024]}}\nserversTransport: {curvePreferences: [SecP256r1MLKEM768]}\n", "MLKEM1024 SecP256r1MLKEM768"},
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
