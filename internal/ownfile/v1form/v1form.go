package v1form

import (
	"encoding/json"
	"io"
	"path"
	"reflect"
	"regexp"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

var own = map[string]bool{"manager.yml": true, "notifications.yml": true, "dashboard.yml": true, "templates.yml": true, "agents.yml": true}

const backup = ".before-json"

var mode = regexp.MustCompile(`^[0-7]{3}:`)

func split(text string) (string, string) {
	m := mode.FindString(text)
	return m, text[len(m):]
}

func values(text string) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil, false
	}
	_, err := dec.Token()
	return v, err == io.EOF
}

func Same(got, v1 string) bool {
	if got == v1 {
		return true
	}
	g, err := ownfile.Parse([]byte(got))
	if err != nil {
		return false
	}
	if again, err := ownfile.Marshal(g.Value); err != nil || string(again) != got {
		return false
	}
	w, err := ownfile.Parse([]byte(v1))
	if err != nil || w.Form == ownfile.Blank {
		return false
	}
	text, err := ownfile.Marshal(w.Value)
	if err != nil {
		return false
	}
	a, ok1 := values(got)
	b, ok2 := values(string(text))
	return ok1 && ok2 && reflect.DeepEqual(a, b)
}

func JSON(text string) string {
	m, body := split(text)
	doc, err := ownfile.Parse([]byte(body))
	if err != nil || doc.Form == ownfile.Blank {
		return text
	}
	out, err := ownfile.Marshal(doc.Value)
	if err != nil {
		return text
	}
	return m + string(out)
}

func YAML(text string) string {
	if !strings.HasPrefix(text, "{") {
		return text
	}
	doc, err := ownfile.Parse([]byte(text))
	if err != nil {
		return text
	}
	out, err := yamlrt.Marshal(doc.Value)
	if err != nil {
		return text
	}
	return string(out)
}

func SameFile(name, got, v1 string) bool {
	if got == v1 {
		return true
	}
	if !own[path.Base(name)] {
		return false
	}
	gm, g := split(got)
	vm, v := split(v1)
	return (gm == vm || gm == "600:") && Same(g, v)
}

func Tree(got, v1, before map[string]string) map[string]string {
	want := make(map[string]string, len(v1))
	for name, text := range v1 {
		want[name] = text
		if now, there := got[name]; there && now != text && SameFile(name, now, text) {
			want[name] = now
		}
	}
	for name, text := range before {
		if !own[path.Base(name)] || got[name] == text {
			continue
		}
		m, old := split(text)
		if strings.TrimSpace(old) == "" || json.Valid([]byte(old)) {
			continue
		}
		kept := got[name+backup]
		if km, _ := split(kept); km == "600:" {
			m = km
		}
		want[name+backup] = m + old
	}
	return want
}
