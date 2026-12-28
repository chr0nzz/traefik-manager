package viewtest

import (
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestOnlyAnEntryThatWasThereStaysAsItIs(t *testing.T) {
	const stays = "a route of another type stays as it is"
	by := edited{names: map[string]bool{"web": true}, edit: true, proto: "http"}
	entry := yamlrt.Map{{Key: "rule", Value: "a"}}
	for name, c := range map[string]struct {
		path []string
		got  any
		was  any
		want bool
	}{
		"as before":      {[]string{"tcp", "routers", "web"}, entry, entry, true},
		"not there":      {[]string{"tcp", "routers", "web"}, entry, nil, false},
		"changed":        {[]string{"tcp", "routers", "web"}, entry, yamlrt.Map{{Key: "rule", Value: "b"}}, false},
		"the edited one": {[]string{"http", "routers", "web"}, entry, entry, false},
	} {
		if why := whyValue(valueDiff{path: c.path, got: c.got}, c.was, by); (why == stays) != c.want {
			t.Errorf("%s: %q", name, why)
		}
	}
}
