package yamlrt

import (
	"fmt"
	"testing"
)

func TestACommentedListOfMixedStylesStaysValid(t *testing.T) {
	const src = "services:\n  # first\n  - {name: api, weight: 1}  # flow\n  - name: web\n    weight: 2\n  # last\n  - {name: db}\n"
	d, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	again, bad := ParseSource(string(out), NewTextHider(), nil)
	if bad != nil {
		t.Fatalf("written as invalid YAML: %v\n%s", bad, out)
	}
	was, _ := ParseSource(src, NewTextHider(), nil)
	now, _ := again.Values(1000)
	before, _ := was.Values(1000)
	if a, b := fmt.Sprint(now), fmt.Sprint(before); a != b || again.CommentCount()["# flow"] != 1 {
		t.Errorf("%s, want %s\n%s", a, b, out)
	}
}
