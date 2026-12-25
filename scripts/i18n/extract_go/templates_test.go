package main

import (
	"strings"
	"testing"
)

func pageText(t *testing.T, html string) result {
	t.Helper()
	return readFiles(t, map[string]string{"internal/pages/templates/tabs/a.html": html}, nil, nil)
}

func TestTextsOfThePagesAreFound(t *testing.T) {
	got := pageText(t, `{{define "tabs/a.html"}}
<p title="{{tp "tooltip" "Name"}}">{{t "Hello"}}</p>
{{if .X}}{{t "In %(place)s" "place" (t "a condition")}}{{else}}{{t "Else"}}{{end}}
{{range $x := .L}}{{t "Loop"}}{{end}}{{with .W}}{{t "With"}}{{end}}
{{$v := t "Variable"}}{{template "b" (t "Argument")}}{{tag "a" (t "Link") "href" "/x"}}{{end}}
{{define "b"}}{{t "Second"}}{{end}}`)
	if want := "Argument;Else;Hello;In %(place)s;Link;Loop;Second;Variable;With;a condition;tooltip|Name"; texts(got) != want || len(got.Errors) > 0 {
		t.Fatalf("%s\n%v", texts(got), got.Errors)
	}
	for _, m := range got.Messages {
		if m.Msgid == "Hello" && m.Location != "internal/pages/templates/tabs/a.html:2" {
			t.Errorf("found at %s", m.Location)
		}
	}
}

func TestTextsOfThePagesThatAreRefused(t *testing.T) {
	for html, want := range map[string]string{
		`{{t .Name}}`:                                "not a constant",
		`{{tp .Context "Save"}}`:                     "not a constant",
		`{{t (printf "%s" "x")}}`:                    "not a constant",
		`{{"Save" | t}}`:                             "from a pipe",
		`{{.Name | t "Save %(x)s"}}`:                 "from a pipe",
		`{{t ""}}`:                                   "no text",
		`{{tp "menu"}}`:                              "no text",
		`{{t "Save %(name)s"}}`:                      "name",
		`{{t "Save" "name" .Name}}`:                  "name",
		`{{t "Save %(name)s" .Key .Name}}`:           "no constant name",
		`{{t "Save %(name)s" "name"}}`:               "no constant name",
		`{{if .X}}{{range .L}}{{t .}}{{end}}{{end}}`: "not a constant",
	} {
		got := pageText(t, "\n"+html)
		if len(got.Errors) != 1 || !strings.Contains(got.Errors[0], want) || !strings.HasPrefix(got.Errors[0], "internal/pages/templates/tabs/a.html:2: ") {
			t.Errorf("%s: %v %v", html, got.Errors, got.Messages)
		}
	}
	if _, err := extract(tree(t, map[string]string{"internal/pages/templates/a.html": "{{if}}"}), nil, nil); err == nil {
		t.Error("a page nobody can read is no error")
	}
}
