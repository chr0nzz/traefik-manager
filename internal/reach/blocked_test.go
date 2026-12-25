package reach

import (
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestBlockedLikePythonIPAddress(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "blocked.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases [][2]any
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		a := netip.MustParseAddr(c[0].(string))
		if got := Blocked(a); got != c[1].(bool) {
			t.Errorf("%s: %v, want %v", c[0], got, c[1])
		}
	}
	if len(cases) < 1000 {
		t.Fatalf("only %d cases", len(cases))
	}
}
