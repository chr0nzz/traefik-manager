package staticedit

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func apply(t *testing.T, src string, ed Edit) (string, *Refusal) {
	t.Helper()
	if ed.OldName == "" {
		ed.OldName = ed.Name
	}
	res, err := Apply(NewBudget(), src, ed)
	var refused *Refusal
	if errors.As(err, &refused) {
		return "", refused
	}
	if err != nil {
		t.Fatal(err)
	}
	return res.Raw, nil
}

func TestProviderWithBrokenYAMLIsRefused(t *testing.T) {
	src := "providers:\n  consul:\n    rootKey: traefik\n"
	for _, text := range []string{"a: [", "a:\n\tb: 1", "just text", "- a\n- b", "5", "a: 1\na: 2", "a: b: c", "'x", "a: 1\n---\nb: 2", "a: {b", "%YAML 1.1\n---\na: 1"} {
		raw, refused := apply(t, src, Edit{Section: "providers", Action: "edit", Name: "consul", Data: yamlrt.Map{{Key: "yaml_config", Value: text}}})
		if refused == nil || refused.Status != 400 {
			t.Errorf("%q: %q %v", text, raw, refused)
			continue
		}
		if msg := refused.Error(); !strings.HasPrefix(msg, "Invalid YAML: ") && msg != "Provider settings must be a YAML mapping" {
			t.Errorf("%q: %s", text, msg)
		}
	}
	for text, why := range map[string]string{"a:\n\tb: 1": "a tab", "%YAML 1.1\n---\na: 1": "a directive", "a: 1\na: 2": "duplicate key"} {
		_, refused := apply(t, src, Edit{Section: "providers", Action: "edit", Name: "consul", Data: yamlrt.Map{{Key: "yaml_config", Value: text}}})
		if refused == nil || !strings.Contains(refused.Error(), why) {
			t.Errorf("%q: %v, want %q", text, refused, why)
		}
	}
	raw, _ := apply(t, src, Edit{Section: "providers", Action: "edit", Name: "consul", Data: yamlrt.Map{{Key: "yaml_config", Value: "rootKey: x"}}})
	if raw != "providers:\n  consul:\n    rootKey: x\n" {
		t.Errorf("%q", raw)
	}
}

func TestRenameOntoAnExistingNameIsRefused(t *testing.T) {
	src := "entryPoints:\n  a: {address: ':1'}\n  b: {address: ':2'}\ncertificatesResolvers:\n  a: {acme: {email: x}}\n  b: {acme: {email: y}}\n" +
		"providers:\n  a: {}\n  b: {x: 1}\nexperimental:\n  plugins:\n    a: {moduleName: a}\n  localPlugins:\n    b: {moduleName: b}\n"
	for _, section := range []string{"entrypoints", "resolvers", "plugins", "providers"} {
		for _, pair := range [][2]string{{"a", "b"}, {"b", "a"}} {
			raw, refused := apply(t, src, Edit{Section: section, Action: "edit", Name: pair[1], OldName: pair[0], Data: yamlrt.Map{{Key: "address", Value: ":3"}}})
			if refused == nil || refused.Status != 409 || !strings.HasSuffix(refused.Error(), "named "+pair[1]+" already exists") {
				t.Errorf("%s %v: %q %v", section, pair, raw, refused)
			}
		}
		if _, refused := apply(t, src, Edit{Section: section, Action: "edit", Name: "c", OldName: "a", Data: yamlrt.Map{{Key: "address", Value: ":3"}}}); refused != nil {
			t.Errorf("%s: rename to a free name: %v", section, refused)
		}
	}
}

func TestLowerCaseEntryPointsAreEditedInPlace(t *testing.T) {
	src := "entrypoints:\n  web:\n    address: \":80\"\n  old:\n    address: \":81\"\n"
	for want, ed := range map[string]Edit{
		"entrypoints:\n  web:\n    address: \":90\"\n  old:\n    address: \":81\"\n": {Action: "edit", Name: "web", Data: yamlrt.Map{{Key: "address", Value: ":90"}}},
		"entrypoints:\n  web:\n    address: \":80\"\n":                               {Action: "remove", Name: "old"},
		src + "  new:\n    address: \":82\"\n":                                       {Action: "add", Name: "new", Data: yamlrt.Map{{Key: "address", Value: ":82"}}},
	} {
		ed.Section = "entrypoints"
		if raw, refused := apply(t, src, ed); raw != want {
			t.Errorf("%+v: %q %v", ed, raw, refused)
		}
	}
	both := "entrypoints:\n  a: {}\nentryPoints:\n  b: {}\n"
	if raw, _ := apply(t, both, Edit{Section: "entrypoints", Action: "remove", Name: "b"}); raw != "entrypoints:\n  a: {}\nentryPoints: {}\n" {
		t.Errorf("%q", raw)
	}
}

func TestRedirectKeepsItsOtherSettings(t *testing.T) {
	head := "entryPoints:\n  web:\n    address: \":80\"\n    http:\n      redirections:\n        entryPoint:\n          to: "
	for tail, want := range map[string]string{
		"\n          scheme: https\n          permanent: false   # testing\n          priority: 10\n": "\n          scheme: https\n          permanent: false   # testing\n          priority: 10\n",
		"\n          priority: 10\n":    "\n          priority: 10\n",
		"\n          scheme: http\n":    "\n          scheme: http\n",
		"\n          scheme: https\n":   "\n          scheme: https\n          permanent: true\n",
		"\n          permanent: true\n": "\n          scheme: https\n          permanent: true\n",
	} {
		raw, refused := apply(t, head+"a"+tail, Edit{Section: "entrypoints", Action: "edit", Name: "web", Data: yamlrt.Map{{Key: "address", Value: ":80"}, {Key: "redirect_to", Value: "b"}}})
		if raw != head+"b"+want {
			t.Errorf("%q: %q %v", tail, raw, refused)
		}
	}
}

func TestOnlyMappingsAreEdited(t *testing.T) {
	for _, src := range []string{"just text\n", "- a\n", "5\n"} {
		_, refused := apply(t, src, Edit{Section: "api", Action: "set"})
		if refused == nil || refused.Status != 400 || refused.Error() != "Static config is not a mapping" {
			t.Errorf("%q: %v", src, refused)
		}
	}
}

func TestEmptyBlocksAreFilled(t *testing.T) {
	for section, want := range map[string]string{
		"entrypoints": "entryPoints:\n  x:\n    address: \":1\"\n",
		"providers":   "providers:\n  x: {}\n",
		"plugins":     "experimental:\n  plugins:\n    x:\n      moduleName: ''\n      version: ''\n",
	} {
		src := want[:strings.Index(want, "\n")+1]
		if raw, refused := apply(t, src, Edit{Section: section, Action: "add", Name: "x", Data: yamlrt.Map{{Key: "address", Value: ":1"}}}); raw != want {
			t.Errorf("%s: %q %v", section, raw, refused)
		}
	}
}

func TestCheckRefusesAnythingButAMapping(t *testing.T) {
	for _, after := range []string{"text", "- a", "5", "[]"} {
		_, err := Check(NewBudget(), "", after)
		var refused *Refusal
		if !errors.As(err, &refused) || refused.Status != 400 {
			t.Errorf("%q: %v", after, err)
		}
	}
	for _, after := range []string{"# only a comment", "a: 1", "~"} {
		if _, err := Check(NewBudget(), "- broken", after); err != nil {
			t.Errorf("%q: %v", after, err)
		}
	}
	for after, line := range map[string]string{"a: [": "line 1", "a: 1\na: 2": "line 2", "a: 1\n---\nb: 1": "line 2"} {
		_, err := Check(NewBudget(), "", after)
		var refused *Refusal
		if !errors.As(err, &refused) || refused.Status != 400 || !strings.Contains(refused.Error(), line) {
			t.Errorf("%q: %v", after, err)
		}
	}
	if _, err := Check(NewBudget(), "", "a: !!str x"); err != nil {
		t.Errorf("a tag: %v", err)
	}
}

func TestPluginRenamesAndRemovals(t *testing.T) {
	file := func(entries string) string { return "experimental:\n  plugins:\n" + entries }
	before := file("    a: {moduleName: m1}\n    b: {moduleName: ' m2 '}\n    c: {version: v1}\n    d: text\n")
	for after, want := range map[string]Checked{
		before: {},
		file("    x: {moduleName: m1}\n    b: {moduleName: m2}\n    c: {}\n"):            {Renames: []routes.PluginRename{{From: "a", To: "x"}}},
		file("    y: {moduleName: m2}\n    x: {moduleName: m1}\n"):                       {Renames: []routes.PluginRename{{From: "a", To: "x"}, {From: "b", To: "y"}}, Gone: []string{"c"}},
		file("    a: {moduleName: m1}\n    b: {moduleName: m2}\n    z: {version: v1}\n"): {Gone: []string{"c"}},
		file("    a: {moduleName: other}\n"):                                             {Gone: []string{"b", "c"}},
		"log: {}":                                                                        {Gone: []string{"a", "b", "c"}},
	} {
		got, err := Check(NewBudget(), before, after)
		if err != nil || !reflect.DeepEqual(got.Renames, want.Renames) || !reflect.DeepEqual(got.Gone, want.Gone) {
			t.Errorf("%q: %+v %v", after, got, err)
		}
	}
}

func TestTheMemoryBudgetIsChecked(t *testing.T) {
	src := "entryPoints:\n  web:\n    address: ':80'\n"
	small := func() *routes.Budget { return routes.NewBudgetOf(2000) }
	large := func(what string, err error) {
		t.Helper()
		var refused *Refusal
		if !errors.As(err, &refused) || refused.Status != 409 || !strings.Contains(refused.Error(), "too large") {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, err := Apply(small(), src, Edit{Section: "api", Action: "set"})
	large("section", err)
	_, err = TrustedIPs(small(), src, Preview{})
	large("preview", err)
	_, err = Check(small(), "", src)
	large("save", err)
	if _, err := Parsed(small(), src); err != ErrUndecided {
		t.Errorf("read: %v", err)
	}
}
