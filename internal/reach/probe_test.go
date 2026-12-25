package reach

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRedirectTargetHostMatchesV1(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "redirect.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Base     string `json:"base"`
		Code     int    `json:"code"`
		Location string `json:"location"`
		Host     string `json:"host"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	bad := 0
	for _, c := range cases {
		if got := RedirectTargetHost(c.Base, c.Code, c.Location); got != c.Host {
			bad++
			if bad < 30 {
				t.Errorf("%q %d %q: got %q, v1 %q", c.Base, c.Code, c.Location, got, c.Host)
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d differ", bad, len(cases))
	}
}
