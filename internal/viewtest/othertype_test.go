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

func TestASameRefusalNamesTheBackupOfV1(t *testing.T) {
	const body = `{"ok":false,"message":"no"}`
	for name, c := range map[string]struct {
		got, want outcome
		why       string
	}{
		"a backup":      {outcome{status: 409, body: body}, outcome{status: 409, body: body, kept: "b"}, "the same refusal, v1 makes a backup first"},
		"another text":  {outcome{status: 409, body: `{"message":"why"}`}, outcome{status: 409, body: body, kept: "b"}, "own text for the refusal"},
		"Go makes one":  {outcome{status: 409, body: body, kept: "b"}, outcome{status: 409, body: body, kept: "b"}, "own text for the refusal"},
		"another state": {outcome{status: 404, body: body}, outcome{status: 409, body: body, kept: "b"}, "404 instead of 409"},
	} {
		if why := whyEditDiffers(c.got, c.want, outcome{}, edited{}); why != c.why {
			t.Errorf("%s: %q", name, why)
		}
	}
}

func TestARouteThatStaysOnADeleteIsNamed(t *testing.T) {
	d := valueDiff{path: []string{"http", "routers", "web"}, got: "x"}
	if why := whyValue(d, "x", edited{gone: true, names: map[string]bool{"web": true}}); why != otherFile {
		t.Error(why)
	}
	if why := whyValue(d, "x", edited{}); why == otherFile {
		t.Error(why)
	}
	if why := whyValue(d, "y", edited{gone: true, names: map[string]bool{"web": true}}); why == otherFile {
		t.Error(why)
	}
}

func TestALostPriorityIsNamed(t *testing.T) {
	d := valueDiff{path: []string{"disabled_routes", "dynamic.yml::web", "router", "priority"}, want: "7"}
	if why := whyRow(d, "7", false); why != "the priority goes when the request has none" {
		t.Error(why)
	}
	if why := whyRow(d, "8", false); why != "" {
		t.Error(why)
	}
}
