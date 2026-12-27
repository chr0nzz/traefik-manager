package dashboard

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestTheOrderOfSections(t *testing.T) {
	b := newConfig(t, goodFile)
	save := func(server string, order any, sent bool) {
		t.Helper()
		data := yamlrt.Map{{Key: "custom_groups", Value: []any{}}, {Key: "route_overrides", Value: yamlrt.Map{}}}
		if sent {
			data = append(data, yamlrt.Item{Key: "group_order", Value: order})
		}
		scope, err := Clean(data)
		if err != nil {
			t.Fatal(err)
		}
		if err := b.Save(server, scope); err != nil {
			t.Fatal(err)
		}
	}
	is := func(server, want string) {
		t.Helper()
		scope, err := b.Read().Scope(server)
		if got := fmt.Sprint(scope.Order); err != nil || got != want {
			t.Errorf("%q: %s %v, want %s", server, got, err, want)
		}
	}
	is("", "[]")
	save("", []any{"Media", " Media ", "", int64(3), "Other", strings.Repeat("x", 300)}, true)
	save("a1", []any{"Other"}, true)
	is("", "[Media Other]")
	is("a1", "[Other]")
	save("", nil, false)
	save("a1", nil, false)
	is("", "[Media Other]")
	is("a1", "[Other]")
	save("", "Media", true)
	is("", "[Media Other]")
	save("", []any{}, true)
	is("", "[]")
	is("a1", "[Other]")
}
