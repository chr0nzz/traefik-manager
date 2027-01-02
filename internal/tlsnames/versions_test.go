package tlsnames

import (
	"slices"
	"strings"
	"testing"
)

func TestCurvesPerTraefikVersion(t *testing.T) {
	const x, p256, p384, pure = "X25519MLKEM768", "SecP256r1MLKEM768", "SecP384r1MLKEM1024", "MLKEM1024"
	for _, tc := range []struct {
		version             string
		curves              []string
		offers, warns, logs bool
	}{
		{"2.11.25", nil, false, false, false}, {"2.11.26", nil, true, false, false}, {"2.11.64", nil, true, false, false},
		{"2.11.65", []string{x, p256, p384, pure}, true, false, false}, {"v2.11.67", []string{x, p256, p384, pure}, true, true, false},
		{"3.0.0", nil, false, false, false}, {"3.3.7", nil, false, false, false}, {"3.4.1", nil, false, false, false}, {"3.4.2", nil, true, false, false},
		{"3.4.5", nil, true, false, false}, {"3.5.0", []string{x}, true, false, false}, {"3.6.25", []string{x}, true, false, false}, {"3.7.6", []string{x}, true, false, false},
		{"3.7.7", []string{x, p256, p384}, true, false, false}, {"3.7.20", []string{x, p256, p384}, true, false, false},
		{"3.7.21", []string{x, p256, p384, pure}, true, false, false}, {"3.7.22", []string{x, p256, p384, pure}, true, true, false},
		{"3.7.23", []string{x, p256, p384, pure}, true, true, true}, {"3.7.40", []string{x, p256, p384, pure}, true, true, true},
		{"3.8.0", []string{x, p256, p384}, true, false, false}, {"3.8.1", []string{x, p256, p384, pure}, true, false, false},
		{"3.8.2", []string{x, p256, p384, pure}, true, true, false}, {"3.8.3", []string{x, p256, p384, pure}, true, true, true},
		{"3.6.26", []string{x}, true, false, false}, {"3.5.7", []string{x}, true, false, false}, {"3.4.6", nil, true, false, false}, {"2.11.68", []string{x, p256, p384, pure}, true, true, false},
		{"3.9.0", []string{x, p256, p384, pure}, true, true, true}, {"4.0.0", []string{x, p256, p384, pure}, true, true, true},
	} {
		s := SupportOf(tc.version)
		if !s.Known || !slices.Equal(s.Curves, tc.curves) || s.Default != tc.offers || s.Warns != tc.warns || s.LogsCurve != tc.logs {
			t.Errorf("%s: %+v", tc.version, s)
		}
		for _, name := range []string{x, p256, p384, pure} {
			want := slices.Contains(tc.curves, name)
			if s.Accepts(name) != want || s.Accepts(strings.ToLower(name)) != want {
				t.Errorf("%s accepts %s: %v", tc.version, name, !want)
			}
		}
		if newer := slices.Contains([]string{"2.11.68", "3.4.6", "3.5.7", "3.6.26", "3.7.40", "3.9.0", "4.0.0"}, tc.version); s.Newer != newer || s.Accepts("nonsense") {
			t.Errorf("%s is newer than the table: %v, accepts a name nobody knows: %v", tc.version, s.Newer, s.Accepts("nonsense"))
		}
		if !s.Accepts("X25519") || !s.Accepts("secp256r1") || !slices.Equal(s.Strict(), tc.curves) || s.StrictTakes(pure) != slices.Contains(tc.curves, pure) || s.StrictTakes("CurveID(514)") != s.StrictTakes(pure) || s.StrictTakes("X25519") || s.StrictTakes("X25519Kyber768Draft00") {
			t.Errorf("%s: %+v", tc.version, s)
		}
	}
}

func TestAnUnknownTraefikVersionAcceptsEveryName(t *testing.T) {
	for _, version := range []string{"", "dev", "3.8", "3.8.0-rc.1", "v3.9.0-ea.2", "1.7.34", "3.8.3; x"} {
		if s := SupportOf(version); s.Known || !s.Accepts("MLKEM1024") {
			t.Errorf("%q: %+v", version, s)
		}
	}
}

func TestSupportIsNotShared(t *testing.T) {
	SupportOf("3.8.3").Curves[0] = "x"
	if got := SupportOf("3.8.3").Curves[0]; got != "X25519MLKEM768" {
		t.Error(got)
	}
}
