package tlsnames

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type Support struct {
	Known     bool
	Curves    []string
	Default   bool
	Warns     bool
	LogsCurve bool
	Newer     bool
}

type release [3]int

type line struct {
	from release
	Support
}

const (
	x25519Hybrid = "X25519MLKEM768"
	p256Hybrid   = "SecP256r1MLKEM768"
	p384Hybrid   = "SecP384r1MLKEM1024"
	pureMLKEM    = "MLKEM1024"
)

var (
	oneCurve    = []string{x25519Hybrid}
	threeCurves = []string{x25519Hybrid, p256Hybrid, p384Hybrid}
	fourCurves  = []string{x25519Hybrid, p256Hybrid, p384Hybrid, pureMLKEM}
)

var lines = []line{
	{release{2, 0, 0}, Support{}},
	{release{2, 11, 26}, Support{Default: true}},
	{release{2, 11, 65}, Support{Default: true, Curves: fourCurves}},
	{release{2, 11, 66}, Support{Default: true, Curves: fourCurves, Warns: true}},
	{release{3, 0, 0}, Support{}},
	{release{3, 4, 2}, Support{Default: true}},
	{release{3, 5, 0}, Support{Default: true, Curves: oneCurve}},
	{release{3, 7, 7}, Support{Default: true, Curves: threeCurves}},
	{release{3, 7, 21}, Support{Default: true, Curves: fourCurves}},
	{release{3, 7, 22}, Support{Default: true, Curves: fourCurves, Warns: true}},
	{release{3, 7, 23}, Support{Default: true, Curves: fourCurves, Warns: true, LogsCurve: true}},
	{release{3, 8, 0}, Support{Default: true, Curves: threeCurves}},
	{release{3, 8, 1}, Support{Default: true, Curves: fourCurves}},
	{release{3, 8, 2}, Support{Default: true, Curves: fourCurves, Warns: true}},
	{release{3, 8, 3}, Support{Default: true, Curves: fourCurves, Warns: true, LogsCurve: true}},
}

var lastTested = []release{{2, 11, 67}, {3, 0, 4}, {3, 1, 7}, {3, 2, 5}, {3, 3, 7}, {3, 4, 5}, {3, 5, 6}, {3, 6, 25}, {3, 7, 23}, {3, 8, 3}}

func (r release) after(o release) bool { return slices.Compare(r[:], o[:]) > 0 }

func (r release) newer() bool {
	for _, last := range lastTested {
		if r[0] == last[0] && r[1] == last[1] {
			return r.after(last)
		}
	}
	return r.after(lastTested[len(lastTested)-1])
}

var releaseText = regexp.MustCompile(`^v?(\d{1,4})\.(\d{1,4})\.(\d{1,4})$`)

func SupportOf(version string) Support {
	m := releaseText.FindStringSubmatch(strings.TrimSpace(version))
	if m == nil {
		return Support{}
	}
	var at release
	for i := range at {
		at[i], _ = strconv.Atoi(m[i+1])
	}
	out := Support{}
	for _, l := range lines {
		if !l.from.after(at) {
			out = l.Support
			out.Known = true
		}
	}
	out.Curves, out.Newer = slices.Clone(out.Curves), out.Known && at.newer()
	return out
}

func listed(names []string, name string) bool {
	return slices.ContainsFunc(names, func(c string) bool { return name == c || name == strings.ToLower(c) })
}

func Classic(name string) bool { return slices.Contains(curves, name) && !listed(fourCurves, name) }

func ClassicNames() []string {
	return slices.DeleteFunc(slices.Clone(curves), func(c string) bool { return !Classic(c) })
}

func (s Support) Accepts(name string) bool {
	return !s.Known || Classic(name) || listed(s.Curves, name)
}

func Hybrids() []string { return slices.Clone(fourCurves) }

func (s Support) Strict() []string { return slices.Clone(s.Curves) }

var numbered = map[string]string{"curveid(514)": pureMLKEM, "curveid(4587)": p256Hybrid, "curveid(4588)": x25519Hybrid, "curveid(4589)": p384Hybrid}

func (s Support) StrictTakes(logged string) bool {
	if name, known := numbered[strings.ToLower(logged)]; known {
		logged = name
	}
	return slices.ContainsFunc(s.Curves, func(c string) bool { return strings.EqualFold(c, logged) })
}

func (s Support) Refused(names []string) []string {
	return slices.DeleteFunc(slices.Clone(names), s.Accepts)
}
