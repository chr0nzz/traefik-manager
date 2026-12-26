package pages

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"strings"
	"sync"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/i18n/pagetext"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
)

//go:embed templates
var files embed.FS

type jsonText string

func (j jsonText) String() string               { return string(j) }
func (j jsonText) MarshalJSON() ([]byte, error) { return []byte(j), nil }

func toJSON(v any) (jsonText, error) {
	if inner, ok := v.(jsonText); ok {
		v = string(inner)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return jsonText(strings.TrimSuffix(b.String(), "\n")), nil
}

func arguments(page any, pairs ...any) (map[string]any, error) {
	if len(pairs)%2 != 0 {
		return nil, errors.New("a name without a value")
	}
	out := map[string]any{"Page": page}
	for i := 0; i < len(pairs); i += 2 {
		name, ok := pairs[i].(string)
		if !ok {
			return nil, fmt.Errorf("%v is not a name", pairs[i])
		}
		out[name] = pairs[i+1]
	}
	return out, nil
}

func flag(region string) string {
	region = strings.ToUpper(strings.TrimSpace(region))
	if len(region) != 2 {
		return ""
	}
	var out []rune
	for _, r := range region {
		if r < 'A' || r > 'Z' {
			return ""
		}
		out = append(out, 0x1F1E6+r-'A')
	}
	return string(out)
}

func pick(options []i18n.LanguageOption, tag string) *i18n.LanguageOption {
	for i := range options {
		if options[i].Tag == tag {
			return &options[i]
		}
	}
	return nil
}

func tags(options []i18n.LanguageOption) []string {
	out := make([]string, len(options))
	for i, o := range options {
		out[i] = o.Tag
	}
	return out
}

var funcs = template.FuncMap{
	"args":         arguments,
	"flag":         flag,
	"join":         strings.Join,
	"json":         toJSON,
	"language":     pick,
	"settingsfile": i18n.SettingsFile,
	"lower":        pyurl.PyLower,
	"tags":         tags,
	"upper":        strings.ToUpper,
}

func parse(files fs.FS, t *i18n.Translations) (*template.Template, error) {
	set := template.New("pages").Option("missingkey=error").Funcs(funcs).Funcs(pagetext.Funcs(t))
	set.Funcs(template.FuncMap{"captured": pagetext.Capture(set)})
	err := fs.WalkDir(files, "templates", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		text, err := fs.ReadFile(files, path)
		if err != nil {
			return err
		}
		_, err = set.Parse(string(text))
		return err
	})
	if err != nil {
		return nil, err
	}
	for _, name := range entries(set) {
		var bad *template.Error
		if err := set.ExecuteTemplate(io.Discard, name, nil); errors.As(err, &bad) {
			return nil, bad
		}
	}
	return set, nil
}

func entries(set *template.Template) []string {
	names := []string{indexTemplate, loginTemplate}
	for _, t := range set.Templates() {
		if file, _, part := strings.Cut(t.Name(), "#"); part && !strings.HasPrefix(file, "sections/lang_menu") {
			names = append(names, t.Name())
		}
	}
	return names
}

type language struct {
	once    sync.Once
	set     *template.Template
	catalog json.RawMessage
	err     error
}

type Renderer struct {
	mu    sync.Mutex
	langs map[string]*language
}

func (r *Renderer) language(cats *i18n.Catalogs, tag string) *language {
	r.mu.Lock()
	if r.langs == nil {
		r.langs = map[string]*language{}
	}
	l := r.langs[tag]
	if l == nil {
		l = &language{}
		r.langs[tag] = l
	}
	r.mu.Unlock()
	l.once.Do(func() {
		if l.set, l.err = parse(files, cats.For(tag)); l.err != nil {
			return
		}
		cat := cats.ClientCatalog(tag)
		var text jsonText
		text, l.err = toJSON(map[string]any{"locale": cat.Locale, "messages": cat.Messages, "plural": cat.Plural})
		l.catalog = json.RawMessage(text)
	})
	return l
}

func (r *Renderer) Render(cats *i18n.Catalogs, p Page) ([]byte, error) {
	l := r.language(cats, p.language())
	if l.err != nil {
		return nil, l.err
	}
	var b bytes.Buffer
	if err := l.set.ExecuteTemplate(&b, p.template(), p); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
