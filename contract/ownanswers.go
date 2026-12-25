package main

import (
	"encoding/json"
	"path"
	"path/filepath"
	"reflect"
	"strings"

	"go.yaml.in/yaml/v3"
)

var ownFiles = map[string]bool{"manager.yml": true, "notifications.yml": true, "dashboard.yml": true, "templates.yml": true, "agents.yml": true}

func (o *Options) isV1() bool { return filepath.Base(o.Start) == "python.sh" }

func (cf *CaseFile) v2Only(c *Case) string {
	if cf.V2Only != "" {
		return cf.V2Only
	}
	return c.V2Only
}

var placeholders = strings.NewReplacer("{{", "((", "}}", "))")

func ownValue(text string) (any, bool) {
	text = placeholders.Replace(text)
	var v any
	if json.Unmarshal([]byte(text), &v) == nil {
		return v, true
	}
	if yaml.Unmarshal([]byte(text), &v) != nil || v == nil {
		return nil, false
	}
	plain, err := json.Marshal(v)
	if err != nil {
		return nil, false
	}
	var out any
	err = json.Unmarshal(plain, &out)
	return out, err == nil
}

func sameFile(name, want, got string, mustBeJSON bool) bool {
	if want == got {
		return true
	}
	if !ownFiles[path.Base(name)] || mustBeJSON && !json.Valid([]byte(got)) {
		return false
	}
	w, ok1 := ownValue(want)
	g, ok2 := ownValue(got)
	return ok1 && ok2 && reflect.DeepEqual(w, g)
}

func (c *Case) withoutForms(want, got *Result, mustBeJSON bool) *Result {
	out := *got
	out.Files = map[string]string{}
	for name, text := range got.Files {
		if w, ok := want.Files[name]; ok && sameFile(name, w, text, mustBeJSON) {
			text = w
		}
		out.Files[name] = text
	}
	return &out
}
