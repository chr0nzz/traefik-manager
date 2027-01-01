package routes

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agenterrors"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/tlsnames"
)

const (
	curveField  = "curvePreferences"
	VersionWait = 2 * time.Second
	anyName     = "*"
	inTransport = "serversTransport " + curveField
)

var curvePlaces = [][]string{
	{"tls", "options", anyName, curveField},
	{"http", "serversTransports", anyName, curveField},
	{"tcp", "serversTransports", anyName, "tls", curveField},
	{"serversTransport", curveField},
	{"tcpServersTransport", "tls", curveField},
}

var (
	curveFieldText = regexp.MustCompile(`(?i)` + curveField)
	curveWord      = regexp.MustCompile(`[A-Za-z][A-Za-z0-9]{4,40}`)
)

type curveCount map[string]int

func (n curveCount) add(v any) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			n.add(e)
		}
	case string:
		if !strings.Contains(x, "{{") && !strings.Contains(x, markerText) && !tlsnames.Classic(x) {
			n[x]++
		}
	}
}

func (n curveCount) at(v any, place []string, transport bool) {
	if len(place) == 0 {
		if transport {
			n[inTransport]++
		}
		n.add(v)
		return
	}
	d, _ := v.(*Dict)
	for _, k := range d.keys() {
		if place[0] == anyName || strings.EqualFold(k, place[0]) {
			n.at(d.M[k], place[1:], transport)
		}
	}
}

func (n curveCount) read(file *Dict) {
	for _, place := range curvePlaces {
		n.at(file, place, place[0] != "tls")
	}
}

func (n curveCount) text(text string, before bool) {
	if !curveFieldText.MatchString(text) {
		return
	}
	parsed, err := ParseText("", text)
	if err == nil && !parsed.Unusable() {
		n.read(parsed.Display)
		return
	}
	if before {
		n[inTransport] += len(curveFieldText.FindAllString(text, -1))
		for _, word := range curveWord.FindAllString(text, -1) {
			n[word]++
		}
	}
}

type curveChange struct{ before, after curveCount }

func (c curveChange) added() []string {
	var out []string
	for name, n := range c.after {
		if n > c.before[name] {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func NewCurves(before, after string) []string {
	c := curveChange{curveCount{}, curveCount{}}
	c.after.text(after, false)
	if len(c.after) > 0 {
		c.before.text(before, true)
	}
	return c.added()
}

func (c curveChange) files(writes []rawWrite) {
	for _, w := range writes {
		c.after.text(string(w.data), false)
		if was, err := fileio.ReadRegular(w.path, MaxFileBytes); err == nil {
			c.before.text(string(was), true)
		}
	}
}

func (e *EditResult) NewCurves(writes []AgentWrite) []string {
	c := curveChange{curveCount{}, curveCount{}}
	c.files(e.writes)
	for _, w := range writes {
		c.after.text(w.Content, false)
		if w.Base != nil {
			c.before.text(*w.Base, true)
		}
	}
	return c.added()
}

func (r *RawSaveResult) NewCurves() []string {
	if r.plan == nil {
		return nil
	}
	c := curveChange{curveCount{}, curveCount{}}
	c.files(r.plan.writes)
	return c.added()
}

type CurveVerdict struct {
	Refused bool
	Code    string
	Params  map[string]any
}

func JudgeCurves(version string, names []string) *CurveVerdict {
	support := tlsnames.SupportOf(version)
	field := slices.Contains(names, inTransport)
	if field && support.Known && !support.Warns && !support.Newer {
		return &CurveVerdict{Refused: true, Code: "curve_no_field", Params: map[string]any{"version": strings.TrimPrefix(strings.TrimSpace(version), "v")}}
	}
	if field {
		names = slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == inTransport })
	}
	if support.Known {
		names = support.Refused(names)
	}
	if len(names) == 0 {
		return nil
	}
	shown := make([]string, len(names))
	for i, name := range names {
		shown[i] = trunc80(name)
	}
	out := &CurveVerdict{Refused: support.Known && !support.Newer, Code: "curve_unchecked", Params: map[string]any{"names": nameList(shown)}}
	if !support.Known {
		return out
	}
	out.Params["version"] = strings.TrimPrefix(strings.TrimSpace(version), "v")
	switch {
	case support.Newer:
		out.Code = "curve_newer"
	case len(support.Curves) > 0:
		out.Code, out.Params["accepted"] = "curve_not_accepted", strings.Join(support.Curves, ", ")
	default:
		out.Code = "curve_none_accepted"
	}
	return out
}

func MayNeedVersion(names []string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return n != "" && !tlsnames.Classic(n) })
}

func (v *CurveVerdict) Text(t *i18n.Translations) string {
	return agenterrors.Render(v.Code, v.Params, cmp.Or(t, i18n.Null))
}

func (v *CurveVerdict) Body(t *i18n.Translations) map[string]any {
	msg := v.Text(t)
	return map[string]any{"ok": false, "error": msg, "message": msg, "code": v.Code, "params": v.Params}
}

func restoredCurves(t *i18n.Translations, before, after [][2]string, version func() string) string {
	c := curveChange{curveCount{}, curveCount{}}
	for _, f := range after {
		c.after.text(f[1], false)
	}
	for _, f := range before {
		c.before.text(f[1], true)
	}
	names := c.added()
	if len(names) == 0 || version == nil {
		return ""
	}
	v := JudgeCurves(version(), names)
	switch {
	case v == nil:
		return ""
	case v.Refused && v.Code == "curve_no_field":
		return i18n.Render(saying("Traefik %(version)s does not know curve preferences in a servers transport. It does not read a restored file that has them", v.param("version")), t)
	case v.Refused:
		return i18n.Render(saying("Traefik %(version)s does not accept %(names)s as a curve preference. Everything in the restored files that uses it stops answering", v.param("version"), v.param("names")), t)
	}
	return v.Text(t)
}

func (v *CurveVerdict) param(key string) i18n.Param {
	return i18n.Param{Key: key, Value: v.Params[key]}
}

func AddWarning(body map[string]any, text string) {
	list, _ := body["warnings"].([]any)
	body["warnings"] = append(list, text)
}
