package agentrole

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

type banStore struct {
	mu   sync.Mutex
	rows []map[string]any
	sent []string
}

func (b *banStore) serve(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch call := r.Method + " " + r.URL.Path; {
	case call == "GET /v1/decisions/stream":
		json.NewEncoder(w).Encode(map[string]any{"new": b.rows, "deleted": nil})
	case call == "POST /v1/alerts":
		raw, _ := io.ReadAll(r.Body)
		b.sent = append(b.sent, string(raw))
		var alerts []struct{ Decisions []map[string]any }
		json.Unmarshal(raw, &alerts)
		for _, d := range alerts[0].Decisions {
			d["id"] = 100 + len(b.rows)
			b.rows = append(b.rows, d)
		}
		fmt.Fprint(w, `["1"]`)
	case r.Method == "DELETE":
		id := strings.TrimPrefix(r.URL.Path, "/v1/decisions/")
		for i, d := range b.rows {
			if fmt.Sprint(d["id"]) == id {
				b.rows = append(b.rows[:i:i], b.rows[i+1:]...)
				fmt.Fprint(w, `{"nbDeleted":"1"}`)
				return
			}
		}
		w.WriteHeader(500)
	default:
		fmt.Fprint(w, `[{"id":1,"source":{"scope":"Ip","ip":"198.51.100.0/24","value":"198.51.100.0/24"}},{"id":2,"source":{"scope":"Ip","ip":"203.0.113.9"}}]`)
	}
}

func TestARangeIsBannedWithScopeRange(t *testing.T) {
	store := &banStore{}
	a := within(t, t.TempDir(), "TMA_RATE_LIMIT=0", "CROWDSEC_LAPI_URL="+spying(t, store.serve).URL, "CROWDSEC_API_KEY=made-up-bouncer-key")
	for _, c := range [][3]string{{"203.0.113.0/24", "203.0.113.0/24", "Range"}, {"2001:db8::/32", "2001:db8::/32", "Range"}, {"203.0.113.5", "203.0.113.5", "Ip"}, {"203.0.113.6/32", "203.0.113.6", "Ip"}} {
		store.sent = nil
		if w := a.ask("POST", "/api/crowdsec/decisions", `{"value":"`+c[0]+`"}`, mainKey); w.Code != 200 {
			t.Fatalf("%v: %d %s", c, w.Code, w.Body)
		}
		if got := strings.Join(store.sent, ""); strings.Count(got, `"scope":"`+c[2]+`"`) != 2 || strings.Count(got, `"value":"`+c[1]+`"`) != 2 {
			t.Errorf("%v: %s", c, got)
		}
	}
}

func TestABanOfSomethingElseIsRefusedBeforeLAPI(t *testing.T) {
	store := &banStore{}
	api := spying(t, store.serve)
	a := within(t, t.TempDir(), "TMA_RATE_LIMIT=0", "CROWDSEC_LAPI_URL="+api.URL, "CROWDSEC_MACHINE_ID=tm", "CROWDSEC_MACHINE_PASSWORD=made-up-password")
	for _, body := range []string{`{"value":"example.com"}`, `{"value":"DE","scope":"Country"}`, `{"value":"64500","scope":"AS"}`, `{"value":"203.0.113.5/33"}`,
		`{"value":"fe80::1%eth0"}`, `{"value":"203.0.113.5,203.0.113.6","type":"captcha"}`} {
		w := a.ask("POST", "/api/crowdsec/decisions", body, mainKey)
		if w.Code != 400 || codeOf(w) != "ban_value_invalid" || !strings.Contains(w.Body.String(), "Not an IP address or a range") {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	if n := len(api.take()); n != 0 {
		t.Errorf("%d requests reached LAPI", n)
	}
}

func TestOldRangeBansAreShownFoundAndRemoved(t *testing.T) {
	ban := func(id int, scope, value string) map[string]any {
		return map[string]any{"id": id, "scope": scope, "value": value, "type": "ban", "origin": "manual"}
	}
	store := &banStore{rows: []map[string]any{ban(1, "Ip", "198.51.100.0/24"), ban(2, "Range", "192.0.2.0/24"), ban(3, "Ip", "203.0.113.5")}}
	a := within(t, t.TempDir(), "TMA_RATE_LIMIT=0", "CROWDSEC_LAPI_URL="+spying(t, store.serve).URL, "CROWDSEC_API_KEY=made-up-bouncer-key")
	read := func(path string, into any) {
		t.Helper()
		w := a.ask("GET", path, "", mainKey)
		if err := json.Unmarshal(w.Body.Bytes(), into); w.Code != 200 || err != nil {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	type decision struct {
		ID           int
		Scope, Value string
	}
	scopes := func(rows []decision) string {
		out := ""
		for _, d := range rows {
			out += fmt.Sprintf("%d=%s ", d.ID, d.Scope)
		}
		return strings.TrimSpace(out)
	}
	var list []decision
	read("/api/crowdsec/decisions", &list)
	if got := scopes(list); got != "1=Range 2=Range 3=Ip" {
		t.Errorf("list: %s", got)
	}
	for query, want := range map[string]string{"q=range": "2=Range 1=Range", "q=198.51.100.0/24": "1=Range", "ip=198.51.100.0/24": "1=Range"} {
		var found struct{ Rows []decision }
		read("/api/crowdsec/decisions/search?"+query, &found)
		if got := scopes(found.Rows); got != want {
			t.Errorf("%s: %s", query, got)
		}
	}
	var sum struct {
		Decisions struct {
			Wide int
			Rows []decision
		}
		Alerts struct {
			Rows []struct {
				ID      int
				Handled bool
				Source  struct{ Scope string }
			}
		}
	}
	read("/api/crowdsec/summary", &sum)
	if got := scopes(sum.Decisions.Rows); sum.Decisions.Wide != 2 || got != "3=Ip 2=Range 1=Range" {
		t.Errorf("summary: %d wide, %s", sum.Decisions.Wide, got)
	}
	if rows := fmt.Sprint(sum.Alerts.Rows); rows != "[{2 false {Ip}} {1 true {Range}}]" {
		t.Errorf("alerts: %s", rows)
	}
	if w := a.ask("DELETE", "/api/crowdsec/decisions/1", "", mainKey); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"nbDeleted":"1","ok":true}` {
		t.Fatalf("remove: %d %s", w.Code, w.Body)
	}
	list = nil
	read("/api/crowdsec/decisions", &list)
	if got := scopes(list); got != "2=Range 3=Ip" {
		t.Errorf("after the removal: %s", got)
	}
}

func TestAnUnbanAlwaysSaysOK(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{200, `{"nbDeleted":"1"}`, `{"nbDeleted":"1","ok":true}`}, {200, `{"nbDeleted":"0","ok":false}`, `{"nbDeleted":"0","ok":true}`},
		{200, "", `{"ok":true}`}, {200, "null", `{"ok":true}`}, {200, `["1"]`, `{"ok":true}`}, {204, "", `{"ok":true}`},
	} {
		api := spying(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			io.WriteString(w, tc.body)
		})
		a := within(t, t.TempDir(), "TMA_RATE_LIMIT=0", "CROWDSEC_LAPI_URL="+api.URL, "CROWDSEC_API_KEY=made-up-bouncer-key")
		w := a.ask("DELETE", "/api/crowdsec/decisions/7", "", mainKey)
		if got := strings.TrimSpace(w.Body.String()); w.Code != 200 || got != tc.want || w.Header().Get("Content-Type") != "application/json" {
			t.Errorf("LAPI %d %q: %d %s", tc.status, tc.body, w.Code, got)
		}
	}
}
