package agentsapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

const hostileName = `<img src=x onerror=alert(1)>.yml`

func unreadableAgent(t *testing.T, list string) *rig {
	return newRig(t, echoAgent(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/configs" {
			io.WriteString(w, `{"files": [{"name": "good.yml", "content": "http:\n  routers:\n    web: {rule: Host('a'), service: s}\n"}], "single": false, "unreadable": `+list+`}`)
			return
		}
		io.WriteString(w, `{}`)
	}))
}

func shownErrors(t *testing.T, r *rig) (out []map[string]string) {
	t.Helper()
	w := r.do("GET", "/api/agents/a1/routes", "")
	var body struct {
		Apps         []any               `json:"apps"`
		ConfigErrors []map[string]string `json:"configErrors"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 200 || len(body.Apps) != 1 {
		t.Fatalf("%d %s, %v", w.Code, w.Body, err)
	}
	return body.ConfigErrors
}

func TestFilesTheAgentCannotReadAreNamedWithTheReason(t *testing.T) {
	r := unreadableAgent(t, `[
		{"name": "secret.yml", "code": "file_unreadable", "error": "could not read secret.yml: permission denied", "params": {"file": "secret.yml", "detail": "permission denied"}},
		{"name": "linked.yml", "code": "link_owner", "error": "linked.yml was not used: the link /etc/tm/linked.yml belongs to another user (id 1001)", "params": {"file": "linked.yml", "link": "/etc/tm/linked.yml", "uid": 1001}},
		{"name": "`+hostileName+`", "code": "new_code", "error": "a later agent says why"},
		{"name": "quiet.yml"}, {"name": "../../up.yml", "error": "e"}, {"name": 7}, {}, 5, null]`)
	got := map[string]string{}
	for _, e := range shownErrors(t, r) {
		got[e["file"]] = e["error"]
	}
	for name, want := range map[string]string{
		"secret.yml": "ould not read secret.yml: permission denied", "linked.yml": "the link /etc/tm/linked.yml belongs to another user (id 1001)",
		hostileName: "a later agent says why", "quiet.yml": "Could not read this file", "up.yml": "e",
	} {
		if !strings.Contains(got[name], want) {
			t.Errorf("%s: %q, want %q", name, got[name], want)
		}
	}
	if len(got) != 5 {
		t.Errorf("%v", got)
	}
}

func TestTheReasonsOfAnAgentStaySmall(t *testing.T) {
	var list []string
	for i := range 1000 {
		list = append(list, fmt.Sprintf(`{"name": "%d%s.yml", "error": "%s"}`, i, strings.Repeat("n", 600), strings.Repeat("e", 5000)))
	}
	got := shownErrors(t, unreadableAgent(t, "["+strings.Join(list, ",")+"]"))
	if len(got) != 200 || len([]rune(got[0]["file"])) > 256 || len([]rune(got[0]["error"])) > 501 {
		t.Errorf("%d entries, name %d, reason %d", len(got), len(got[0]["file"]), len(got[0]["error"]))
	}
	for _, odd := range []string{`null`, `"x"`, `{"name": "a"}`, `[]`} {
		if got := shownErrors(t, unreadableAgent(t, odd)); len(got) != 0 {
			t.Errorf("%s: %v", odd, got)
		}
	}
}

func TestProxiedAnswersNameUnreadableFilesInTheLanguage(t *testing.T) {
	r := unreadableAgent(t, `[{"name": "a.yml", "code": "file_unreadable", "error": "could not read a.yml: no", "params": {"file": "a.yml", "detail": "no"}}]`)
	req := r.request("GET", "/api/agents/proxy/a1/configs", "", "")
	if w := r.do("GET", "/api/agents/proxy/a1/configs", ""); !strings.Contains(w.Body.String(), "ould not read a.yml: no") {
		t.Fatalf("%s: %s", req.URL, w.Body)
	}
	w := r.do("GET", "/api/agents/proxy/a1/configs?lang=de", "")
	var body struct{ Unreadable []struct{ Error string } }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body.Unreadable) != 1 || body.Unreadable[0].Error == "could not read a.yml: no" {
		t.Errorf("%v %s", err, w.Body)
	}
}
