package pagetext

import (
	"errors"
	"fmt"
	"html/template"
	"regexp"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

func Funcs(t *i18n.Translations) template.FuncMap {
	return template.FuncMap{
		"t": func(text string, values ...any) (template.HTML, error) {
			return fill(t.Gettext(text), text, values, nil)
		},
		"tp": func(context, text string, values ...any) (template.HTML, error) {
			return fill(t.PGettext(context, text), text, values, []i18n.Param{{Key: "context", Value: escape(context)}})
		},
		"tag": Tag,
	}
}

func Captured(set *template.Template, name string, data any) (template.HTML, error) {
	var b strings.Builder
	if err := set.ExecuteTemplate(&b, name, data); err != nil {
		return "", err
	}
	return template.HTML(b.String()), nil
}

func Capture(set *template.Template) any {
	return func(name string, data any) (template.HTML, error) { return Captured(set, name, data) }
}

var escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&#34;", "'", "&#39;")

func escape(v any) string {
	switch x := v.(type) {
	case template.HTML:
		return string(x)
	case string:
		return escaper.Replace(x)
	case nil:
		return "None"
	}
	return escaper.Replace(fmt.Sprint(v))
}

func pairs(values []any) ([]i18n.Param, error) {
	if len(values)%2 != 0 {
		return nil, errors.New("a name without a value")
	}
	out := make([]i18n.Param, 0, len(values)/2)
	for i := 0; i < len(values); i += 2 {
		name, ok := values[i].(string)
		if !ok {
			return nil, fmt.Errorf("%v is not a name", values[i])
		}
		out = append(out, i18n.Param{Key: name, Value: values[i+1]})
	}
	return out, nil
}

func fill(text, english string, values []any, params []i18n.Param) (template.HTML, error) {
	given, err := pairs(values)
	if err != nil {
		return "", fmt.Errorf("%q: %w", english, err)
	}
	for _, p := range given {
		switch p.Value.(type) {
		case int, int64, float64:
		default:
			p.Value = escape(p.Value)
		}
		params = append(params, p)
	}
	out, err := i18n.PercentFormat(escape(text), params)
	if err != nil {
		if out, err = i18n.PercentFormat(escape(english), params); err != nil {
			return "", fmt.Errorf("%q: %w", english, err)
		}
	}
	return template.HTML(out), nil
}

var (
	inlineTags = map[string]bool{"a": true, "b": true, "br": true, "code": true, "em": true, "i": true, "kbd": true,
		"small": true, "span": true, "strong": true, "u": true}
	attrName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	safeHref = regexp.MustCompile(`^(?:https?://|/[^/\\]|/$|#)`)
)

func Tag(name string, text any, attrs ...any) (template.HTML, error) {
	if !inlineTags[name] {
		return "", fmt.Errorf("tag does not build <%s>", name)
	}
	given, err := pairs(attrs)
	if err != nil {
		return "", fmt.Errorf("tag %s: %w", name, err)
	}
	var b strings.Builder
	b.WriteString("<" + name)
	for _, p := range given {
		attr := strings.ReplaceAll(strings.TrimRight(p.Key, "_"), "_", "-")
		if !attrName.MatchString(attr) || strings.HasPrefix(attr, "on") || attr == "style-src" || attr == "srcdoc" {
			return "", fmt.Errorf("tag does not set the attribute %s", attr)
		}
		value := ""
		if p.Value != nil {
			value = fmt.Sprint(p.Value)
		}
		if attr == "href" && !safeHref.MatchString(strings.TrimSpace(value)) {
			return "", errors.New("tag only links to http(s), relative or fragment addresses")
		}
		b.WriteString(" " + attr + `="` + escaper.Replace(value) + `"`)
	}
	b.WriteString(">")
	if name != "br" {
		b.WriteString(escape(text) + "</" + name + ">")
	}
	return template.HTML(b.String()), nil
}
