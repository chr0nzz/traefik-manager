package staticedit

import (
	"slices"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const anchoredStatic = "# top\nx: &t [10.0.0.0/8]\nentryPoints:\n  web:   # plain\n    address: \":80\"\n    forwardedHeaders: {trustedIPs: *t}\ncertificatesResolvers:\n  le: {acme: {email: a@b.c, storage: /a.json}}\n"

func TestHostileTextInTheStaticConfig(t *testing.T) {
	saved := 0
	for _, text := range []string{"a\nb: c", "a\r\n  x: y", "\u0085b: c", "x: y", "x #y", "# x", "'x", "\"x", "&a x", "*t", "!!int 5", "{a: b}", "[a, b]", "- x", "? x", "| x", "%x", "@x", "x:", ": x", "---", "<<", "true", "{{ .x }}", "__TM_TPL_00__"} {
		for name, ed := range map[string]Edit{
			"address":  {Section: "entrypoints", Action: "add", Name: "fresh", OldName: "fresh", Data: yamlrt.Map{{Key: "address", Value: text}}},
			"name":     {Section: "entrypoints", Action: "add", Name: text, OldName: text, Data: yamlrt.Map{{Key: "address", Value: ":443"}}},
			"resolver": {Section: "resolvers", Action: "add", Name: "fresh", OldName: "fresh", Data: yamlrt.Map{{Key: "email", Value: text}, {Key: "storage", Value: text}}},
			"plugin":   {Section: "plugins", Action: "add", Name: "fresh", OldName: "fresh", Data: yamlrt.Map{{Key: "module", Value: text}, {Key: "moduleName", Value: text}, {Key: "version", Value: text}}},
			"log":      {Section: "log", Action: "set", Data: yamlrt.Map{{Key: "log_file", Value: text}, {Key: "file_path", Value: text}}},
		} {
			res, err := Apply(NewBudget(), anchoredStatic, ed)
			if err != nil {
				if _, refused := err.(*Refusal); !refused {
					t.Errorf("%s %q: %v", name, text, err)
				}
				continue
			}
			saved++
			root, bad := looseRoot(NewBudget(), res.Raw)
			if bad != nil {
				t.Fatalf("%s %q: %v\n%s", name, text, bad, res.Raw)
			}
			now, _ := yamlrt.ValuesOf(root, 1<<20)
			for _, it := range now {
				if !slices.Contains([]string{"x", "entryPoints", "certificatesResolvers", "experimental", "log", "accessLog", "api"}, it.Key) {
					t.Fatalf("%s %q: new section %q\n%s", name, text, it.Key, res.Raw)
				}
			}
			for _, line := range strings.Split(strings.TrimSpace(anchoredStatic), "\n") {
				if !strings.Contains(res.Raw, line+"\n") {
					t.Fatalf("%s %q: line %q changed\n%s", name, text, line, res.Raw)
				}
			}
		}
	}
	if saved < 60 {
		t.Errorf("only %d saves", saved)
	}
}
