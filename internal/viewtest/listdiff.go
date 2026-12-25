package viewtest

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/ownfile"
)

func sameYAMLValues(a, b string) bool {
	va, errA := ownfile.ParseConfig(a, 1<<20)
	vb, errB := ownfile.ParseConfig(b, 1<<20)
	return errA == nil && errB == nil && reflect.DeepEqual(va.Value, vb.Value)
}

func textNames(v any) any {
	rows, _ := v.([]any)
	for _, r := range rows {
		row, _ := r.(map[string]any)
		for _, k := range []string{"id", "name"} {
			if row[k] != nil {
				row[k] = fmt.Sprint(row[k])
			}
			for py, name := range map[string]string{"::True": "::true", "::False": "::false", "::None": "::null"} {
				if text, ok := row[k].(string); ok && strings.HasSuffix(text, py) {
					row[k] = strings.TrimSuffix(text, py) + name
				}
			}
		}
	}
	return v
}

var noNumber = regexp.MustCompile(`[:,\[](?:NaN|-?Infinity)\b`)

var webDate = regexp.MustCompile(`"[A-Z][a-z]{2}, \d{2} [A-Z][a-z]{2} \d{4} \d{2}:\d{2}:\d{2} GMT"`)

func writtenDate(m string) string {
	at, err := time.Parse(`"`+time.RFC1123+`"`, m)
	if err != nil {
		return m
	}
	return `"` + strings.TrimSuffix(at.Format("2006-01-02 15:04:05"), " 00:00:00") + `"`
}

func pythonNumber(m string) string {
	names := map[string]string{"NaN": "nan", "Infinity": "inf", "-Infinity": "-inf"}
	return m[:1] + `"` + names[m[1:]] + `"`
}

func WhyListDiffers(got, want string) string {
	var g, w map[string]any
	var reasons []string
	if fixed := noNumber.ReplaceAllStringFunc(want, pythonNumber); fixed != want {
		reasons = append(reasons, "a number JSON cannot hold is text")
		want = fixed
	}
	if fixed := webDate.ReplaceAllStringFunc(want, writtenDate); fixed != want {
		reasons = append(reasons, "a date is shown as written")
		want = fixed
	}
	if json.Unmarshal([]byte(got), &g) != nil || json.Unmarshal([]byte(want), &w) != nil {
		return ""
	}
	if !reflect.DeepEqual(g["configErrors"], w["configErrors"]) {
		ge, _ := g["configErrors"].([]any)
		we, _ := w["configErrors"].([]any)
		if len(ge) != len(we) {
			return ""
		}
		for i := range ge {
			text, _ := ge[i].(map[string]any)["error"].(string)
			if ge[i].(map[string]any)["file"] != we[i].(map[string]any)["file"] || !strings.HasPrefix(text, "line ") {
				return ""
			}
		}
		reasons = append(reasons, "own text with the line for a file nobody can read")
	}
	gm, _ := g["middlewares"].([]any)
	wm, _ := w["middlewares"].([]any)
	if len(gm) != len(wm) {
		return ""
	}
	layout := false
	for i := range gm {
		a, b := gm[i].(map[string]any), wm[i].(map[string]any)
		if a["yaml"] != b["yaml"] {
			if !sameYAMLValues(a["yaml"].(string), b["yaml"].(string)) {
				return ""
			}
			layout = true
			a["yaml"] = b["yaml"]
		}
	}
	if layout {
		reasons = append(reasons, "layout of a middleware text, same values")
	}
	if !reflect.DeepEqual(g["apps"], w["apps"]) || !reflect.DeepEqual(gm, wm) {
		switch {
		case strings.Contains(want, "__TM_TEMPLATE_") && !strings.Contains(got, "__TM_TEMPLATE_"):
			reasons = append(reasons, "real names instead of template markers")
		case reflect.DeepEqual(textNames(g["apps"]), textNames(w["apps"])) && reflect.DeepEqual(textNames(gm), textNames(wm)):
			reasons = append(reasons, "a name that is a number is text")
		default:
			return ""
		}
	}
	return strings.Join(reasons, "; ")
}
