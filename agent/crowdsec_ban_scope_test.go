package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func banApp(t *testing.T, status int, answer string) (*App, *[]map[string]any) {
	t.Helper()
	sent := &[]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if raw, _ := io.ReadAll(r.Body); r.Method == http.MethodPost {
			var alerts []map[string]any
			if err := json.Unmarshal(raw, &alerts); err != nil {
				t.Error(err)
			}
			*sent = append(*sent, alerts...)
		}
		w.WriteHeader(status)
		w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	return &App{cfg: &Config{CrowdSecLAPIURL: srv.URL, CrowdSecAPIKey: "k", CrowdSecReadTimeout: 5}}, sent
}

func banAnswer(t *testing.T, a *App, method, path, body string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	a.router(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%v: %s", err, rec.Body)
	}
	return rec.Code, out
}

func TestABanHasTheScopeOfItsValue(t *testing.T) {
	for _, c := range []struct{ value, scope, target string }{
		{"10.9.0.1", "Ip", "10.9.0.1"},
		{"10.9.0.0/16", "Range", "10.9.0.0/16"},
		{"10.9.1.1/16", "Range", "10.9.1.1/16"},
		{"2001:db8::/32", "Range", "2001:db8::/32"},
		{"10.9.0.1/32", "Ip", "10.9.0.1"},
		{"2001:db8::1/128", "Ip", "2001:db8::1"},
	} {
		a, sent := banApp(t, 201, `["1"]`)
		if code, out := banAnswer(t, a, http.MethodPost, "/api/crowdsec/decisions", `{"value": "`+c.value+`"}`); code != http.StatusOK {
			t.Fatalf("%s: got %d %v", c.value, code, out)
		}
		decision := (*sent)[0]["decisions"].([]any)[0].(map[string]any)
		source := (*sent)[0]["source"].(map[string]any)
		for _, part := range []map[string]any{decision, source} {
			if part["scope"] != c.scope || part["value"] != c.target {
				t.Errorf("%s: sent %v", c.value, part)
			}
		}
	}
}

func TestABanOfSomethingThatIsNoAddressIsRefused(t *testing.T) {
	for _, value := range []string{"not-an-address", "10.9.0", "10.9.0.0/33", "10.9.0.0/", "10.9.0.0/255.255.0.0", "10.9.0.0/016", "010.9.0.1", "fe80::1%eth0", "1"} {
		a, sent := banApp(t, 201, `["1"]`)
		code, out := banAnswer(t, a, http.MethodPost, "/api/crowdsec/decisions", `{"value": "`+value+`"}`)
		if code != http.StatusBadRequest || out["code"] != "ban_value_invalid" || len(*sent) != 0 {
			t.Errorf("%s: got %d %v, sent %v", value, code, out, *sent)
		}
	}
}

func TestAnUnbanAnswersLikeTheHost(t *testing.T) {
	a, _ := banApp(t, 200, `{"nbDeleted":"1"}`)
	if code, out := banAnswer(t, a, http.MethodDelete, "/api/crowdsec/decisions/7", ""); code != http.StatusOK || out["ok"] != true {
		t.Errorf("got %d %v", code, out)
	}
	a, _ = banApp(t, 500, `{"message":"no such decision"}`)
	if code, out := banAnswer(t, a, http.MethodDelete, "/api/crowdsec/decisions/7", ""); code != 500 || out["ok"] == true || out["message"] != "no such decision" {
		t.Errorf("got %d %v", code, out)
	}
}
