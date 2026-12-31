package agentrole

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const curveLine = `{"DownstreamStatus":200,"RequestMethod":"GET","RequestScheme":"https","RouterName":"web@file","StartUTC":"2027-01-15T08:00:00Z","TLSCurve":"X25519MLKEM768","TLSVersion":"1.3","entryPointName":"websecure"}` + "\n"

func TestTheAgentCountsItsOwnLog(t *testing.T) {
	traefik := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"Version":"3.8.2"}`))
	}))
	defer traefik.Close()
	path := logFile(t, curveLine+strings.Replace(curveLine, "X25519MLKEM768", "X25519", 1))
	a := within(t, t.TempDir(), "ACCESS_LOG_PATH="+path, "TRAEFIK_API_URL="+traefik.URL)
	count := func(query string) map[string]any {
		t.Helper()
		w := a.ask("GET", "/api/logs/pq"+query, "", mainKey)
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return out
	}
	if got := count(""); got["pq"] != 1.0 || got["classic"] != 1.0 || got["known"] != true || got["whole"] != true || got["source"] != "log" {
		t.Errorf("%v", got)
	}
	if got := count("?lines=1"); got["pq"] != 0.0 || got["classic"] != 1.0 || got["whole"] != false {
		t.Errorf("one line: %v", got)
	}
	expect(t, a.ask("GET", "/api/logs/pq?lines=x", "", mainKey), 400, "invalid_lines")
	if got := count("?lines=99999999999999999999"); got["pq"] != 1.0 {
		t.Errorf("a very large number: %v", got)
	}
	for _, key := range []string{"", "wrong"} {
		if mine, theirs := a.ask("GET", "/api/logs/pq", "", key), a.ask("GET", "/api/traefik/logs", "", key); mine.Code != theirs.Code || mine.Code == 200 {
			t.Errorf("key %q: %d, the log answers %d", key, mine.Code, theirs.Code)
		}
	}
	os.WriteFile(path, []byte(strings.Replace(curveLine, `"TLSCurve":"X25519MLKEM768",`, "", 1)), 0o644)
	if got := count(""); got["reason"] != "too_old" || got["version"] != "3.8.2" || got["known"] != false {
		t.Errorf("%v", got)
	}
	os.Remove(path)
	if got := count(""); got["reason"] != "no_path" {
		t.Errorf("%v", got)
	}
	os.Mkdir(path, 0o755)
	if got := count(""); got["reason"] != "unreadable" || strings.Contains(string(must(json.Marshal(got))), filepath.Dir(path)) {
		t.Errorf("%v", got)
	}
}

func must(b []byte, err error) []byte { return b }
