package routes

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/agenterrors"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/tlsnames"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const curveField = "curvePreferences"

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

func (n curveCount) walk(v any) {
	entry := func(key string, v any) {
		if strings.EqualFold(key, curveField) {
			n.add(v)
			return
		}
		n.walk(v)
	}
	switch x := v.(type) {
	case *Dict:
		for _, k := range x.keys() {
			entry(k, x.M[k])
		}
	case yamlrt.Map:
		for _, it := range x {
			entry(it.Key, it.Value)
		}
	case []any:
		for _, e := range x {
			n.walk(e)
		}
	}
}

func (n curveCount) text(text string, before bool) {
	if !curveFieldText.MatchString(text) {
		return
	}
	parsed, err := ParseText("", text)
	if err == nil && !parsed.Unusable() {
		n.walk(parsed.Display)
		return
	}
	if before {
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

func (e *EditResult) NewCurves(disabled yamlrt.Map, writes []AgentWrite) []string {
	c := curveChange{curveCount{}, curveCount{}}
	c.files(e.writes)
	for _, w := range writes {
		c.after.text(w.Content, false)
		if w.Base != nil {
			c.before.text(*w.Base, true)
		}
	}
	if e.SaveDisabled {
		c.before.walk(disabled)
		c.after.walk(e.DisabledAfter)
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
	out := &CurveVerdict{Refused: support.Known, Code: "curve_unchecked", Params: map[string]any{"names": nameList(shown)}}
	if support.Known {
		out.Params["version"] = strings.TrimPrefix(strings.TrimSpace(version), "v")
		out.Code = "curve_none_accepted"
		if len(support.Curves) > 0 {
			out.Code, out.Params["accepted"] = "curve_not_accepted", strings.Join(support.Curves, ", ")
		}
	}
	return out
}

func (v *CurveVerdict) Text(t *i18n.Translations) string {
	return agenterrors.Render(v.Code, v.Params, cmp.Or(t, i18n.Null))
}

func (v *CurveVerdict) Body(t *i18n.Translations) map[string]any {
	msg := v.Text(t)
	return map[string]any{"ok": false, "error": msg, "message": msg, "code": v.Code, "params": v.Params}
}

func AddWarning(body map[string]any, text string) {
	list, _ := body["warnings"].([]any)
	body["warnings"] = append(list, text)
}
