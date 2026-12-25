package crowdsecapi

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func TestRangesOfTheHostHaveScopeRange(t *testing.T) {
	type row struct {
		ID    int
		Scope string
	}
	scopes := func(rows []row) string {
		out := ""
		for _, r := range rows {
			out += fmt.Sprintf("%d=%s ", r.ID, r.Scope)
		}
		return strings.TrimSpace(out)
	}
	banned := map[string][2]string{"add-min": {"203.0.113.50", "Ip"}, "add-bypass": {"198.51.100.0/24", "Range"}, "add-range-6": {"2001:db8::/32", "Range"},
		"add-one-4": {"203.0.113.50", "Ip"}, "add-one-6": {"2001:db8::5", "Ip"}, "add-host-bits": {"10.0.0.9/8", "Range"}}
	const all = "41=Range 42=Range 43=Range 44=Ip 45=Ip 46=Country 47=Ip 48=ip 49=Ip 50=Ip 51=Ip 52=Ip 53=Range 54=Ip 55=Ip 56=Ip 57=Range"
	read := map[string]string{"/api/crowdsec/decisions": all, "/api/crowdsec/decisions/search?q=range": "43=Range 41=Range 42=Range 57=Range 53=Range",
		"/api/crowdsec/decisions/search?ip=198.51.100.0/24": "42=Range 41=Range 48=ip", "/api/crowdsec/summary": "45=Ip 44=Ip 43=Range 42=Range 41=Range"}
	_, cases := viewtest.Load(t, filepath.Join("testdata", "views.json.gz"))
	seen := map[string]bool{}
	for _, c := range cases {
		if want, ok := banned[c.Request]; ok {
			sent := ""
			for _, s := range *c.Sent {
				sent += *s.Body
			}
			if strings.Count(sent, `"scope": "`+want[1]+`"`) != 2 || strings.Count(sent, `"value": "`+want[0]+`"`) != 2 {
				t.Errorf("%s: %s", c.Request, sent)
			}
			seen[c.Request] = true
		}
		if want, ok := read[c.Path]; ok && c.Request == "ranges" {
			var list []row
			var one struct {
				Rows      []row
				Decisions struct {
					Wide int
					Rows []row
				}
				Alerts struct {
					Rows []struct {
						ID      int
						Handled bool
						Source  struct{ Scope string }
					}
				}
			}
			if json.Unmarshal([]byte(c.RespBody), &list) != nil {
				if err := json.Unmarshal([]byte(c.RespBody), &one); err != nil {
					t.Fatal(err)
				}
				list = append(one.Rows, one.Decisions.Rows...)
			}
			sameRows := map[string]bool{}
			for _, s := range strings.Fields(want) {
				sameRows[s] = true
			}
			for _, s := range strings.Fields(scopes(list)) {
				if !sameRows[s] {
					t.Errorf("%s: %s is not expected", c.Path, s)
				}
				delete(sameRows, s)
			}
			if len(sameRows) != 0 {
				t.Errorf("%s: %v missing in %s", c.Path, sameRows, scopes(list))
			}
			if strings.HasSuffix(c.Path, "summary") && (one.Decisions.Wide != 7 || fmt.Sprint(one.Alerts.Rows) != "[{63 true {Range}} {62 true {Ip}} {61 true {Range}}]") {
				t.Errorf("%d wide, %v", one.Decisions.Wide, one.Alerts.Rows)
			}
			seen[c.Path] = true
		}
	}
	if len(seen) != len(banned)+len(read) {
		t.Errorf("checked only %v", seen)
	}
}

func TestOnlyAddressesAndRangesReachLAPI(t *testing.T) {
	_, cases := viewtest.Load(t, filepath.Join("testdata", "views.json.gz"))
	seen := 0
	for _, c := range cases {
		if !strings.HasPrefix(c.Request, "add-not-") {
			continue
		}
		seen++
		if c.Status != 400 || len(*c.Sent) != 0 || (c.Caller == "session" && !strings.Contains(c.RespBody, "Not an IP address or a range")) {
			t.Errorf("%s: %d %s, %d sent", c.Request, c.Status, c.RespBody, len(*c.Sent))
		}
	}
	if seen < 19 {
		t.Errorf("%d cases", seen)
	}
}
