package agentproxy

import "testing"

func TestTheRawRouteIsReadFromWhatIsSent(t *testing.T) {
	for _, c := range []struct{ base, path, id string }{
		{"http://a:1", "/api/routes/web/raw", "web"},
		{"http://a:1/", "/api/routes/f.yml::web/raw", "f.yml::web"},
		{"http://a:1/tm/agent", "/api/routes/web/raw", "web"},
		{"http://a:1", "/api/routes/web/%72aw", "web"},
		{"http://a:1", "/api/routes/a b/raw", "a b"},
		{"http://a:1", "/api/routes/web", ""},
		{"http://a:1", "/api/routes/web?x=/raw", ""},
		{"http://a:1", "/api/configs/raw", ""},
	} {
		target, ok := Prepare(c.base, c.path, "protocol=tcp")
		if !ok {
			t.Fatal(c)
		}
		if id, found := target.RawRoute(); id != c.id || found != (c.id != "") {
			t.Errorf("%s %s: %q %v", c.base, c.path, id, found)
		}
	}
}
