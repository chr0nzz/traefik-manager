package v1form

import (
	"reflect"
	"testing"
)

const (
	yamlText = "- \"at\": 5\n  \"i18n\": {\"id\": \"a\"}\n  \"msg\": \"x: y\"\n"
	jsonText = "[\n  {\n    \"msg\": \"x: y\",\n    \"at\": 5,\n    \"i18n\": {\n      \"id\": \"a\"\n    }\n  }\n]\n"
)

func TestSame(t *testing.T) {
	for name, c := range map[string]struct {
		got, v1 string
		same    bool
	}{
		"the JSON form":      {jsonText, yamlText, true},
		"the same text":      {yamlText, yamlText, true},
		"another value":      {jsonText, "- {at: 6, i18n: {id: a}, msg: 'x: y'}\n", false},
		"another type":       {jsonText, "- {at: '5', i18n: {id: a}, msg: 'x: y'}\n", false},
		"a key less":         {jsonText, "- {at: 5, msg: 'x: y'}\n", false},
		"another order":      {"[\n  1,\n  2\n]\n", "[2, 1]\n", false},
		"YAML in other form": {"- {at: 5, i18n: {id: a}, msg: 'x: y'}\n", yamlText, false},
		"not our layout":     {`[{"msg":"x: y","at":5,"i18n":{"id":"a"}}]`, yamlText, false},
		"nothing written":    {"", yamlText, false},
		"nan":                {"[\n  null\n]\n", "[.nan]\n", true},
	} {
		if Same(c.got, c.v1) != c.same {
			t.Errorf("%s: want %v", name, c.same)
		}
	}
}

func TestTree(t *testing.T) {
	before := map[string]string{"dashboard.yml": "644:a: 1\n", "templates.yml": "644:b: 1\n", "agents.yml": "600:{}\n", "dynamic.yml": "644:x: 1\n"}
	v1 := map[string]string{"dashboard.yml": "644:a: 2\n", "templates.yml": "644:b: 2\n", "agents.yml": "600:c: 1\n", "dynamic.yml": "644:x: 2\n"}
	good := map[string]string{"dashboard.yml": "644:{\n  \"a\": 2\n}\n", "dashboard.yml.before-json": "644:a: 1\n",
		"templates.yml": "600:{\n  \"b\": 2\n}\n", "templates.yml.before-json": "600:b: 1\n", "agents.yml": "600:{\n  \"c\": 1\n}\n", "dynamic.yml": "644:x: 2\n"}
	if want := Tree(good, v1, before); !reflect.DeepEqual(want, good) {
		t.Fatalf("%v", want)
	}
	for name, change := range map[string]func(map[string]string){
		"no backup":            func(m map[string]string) { delete(m, "dashboard.yml.before-json") },
		"another backup":       func(m map[string]string) { m["dashboard.yml.before-json"] = "644:a: 3\n" },
		"a backup others read": func(m map[string]string) { m["templates.yml.before-json"] = "666:b: 1\n" },
		"another value":        func(m map[string]string) { m["dashboard.yml"] = "644:{\n  \"a\": 3\n}\n" },
		"an open file":         func(m map[string]string) { m["templates.yml"] = "666:{\n  \"b\": 2\n}\n" },
		"JSON for Traefik":     func(m map[string]string) { m["dynamic.yml"] = "644:{\n  \"x\": 2\n}\n" },
		"a file more":          func(m map[string]string) { m["agents.yml.before-json"] = "600:{}\n" },
	} {
		got := map[string]string{}
		for k, v := range good {
			got[k] = v
		}
		change(got)
		if reflect.DeepEqual(Tree(got, v1, before), got) {
			t.Errorf("%s: accepted", name)
		}
	}
}
