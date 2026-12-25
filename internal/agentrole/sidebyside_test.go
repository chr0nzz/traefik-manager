package agentrole

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/version"
)

var changing = []struct {
	find *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`"boot":"[0-9a-f]{32}"`), `"boot":"B"`},
	{regexp.MustCompile(`"at":\d+`), `"at":0`},
	{regexp.MustCompile(`"key":"[0-9a-f]{64}"`), `"key":"K"`},
	{regexp.MustCompile(`"id":"[0-9a-f]{16}"`), `"id":"I"`},
	{regexp.MustCompile(`"(created_at|last_used_at)":"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?Z"`), `"$1":"T"`},
	{regexp.MustCompile(`"version":"(1\.17\.1|` + regexp.QuoteMeta(version.App) + `)"`), `"version":"V"`},
	{regexp.MustCompile(`write-probe\.\d+`), `write-probe.P`},
}

func steady(r *running, body string) string {
	body = strings.ReplaceAll(body, r.dir, "<D>")
	for _, c := range changing {
		body = c.find.ReplaceAllString(body, c.with)
	}
	return body
}

func field(t *testing.T, body, name string) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	v, _ := m[name].(string)
	return v
}

func pair(t *testing.T, prepare func(dir string), extra ...string) [2]*running {
	t.Helper()
	var out [2]*running
	for i, which := range []string{"v1", "v2"} {
		dir := t.TempDir()
		if prepare != nil {
			prepare(dir)
		}
		out[i] = start(t, which, dir, extra...)
	}
	return out
}

func same(t *testing.T, both [2]*running, name string, send func(r *running) answer) {
	t.Helper()
	old, now := send(both[0]), send(both[1])
	was, is := steady(both[0], old.body), steady(both[1], now.body)
	if old.status != now.status || was != is || old.header.Get("Content-Type") != now.header.Get("Content-Type") || len(old.header) != len(now.header) {
		t.Errorf("%s:\nv1 %d %v %s\nv2 %d %v %s", name, old.status, old.header, was, now.status, now.header, is)
	}
}

func TestAnswersMatchTheV1Agent(t *testing.T) {
	readOnly := func(dir string) {
		os.MkdirAll(filepath.Join(dir, "config"), 0o755)
		os.Chmod(filepath.Join(dir, "config"), 0o500)
		t.Cleanup(func() { os.Chmod(filepath.Join(dir, "config"), 0o700) })
	}
	both := pair(t, readOnly, "TMA_MAX_BODY_MB=1")
	extra := map[*running][2]string{}
	for _, r := range both {
		a := r.main("POST", "/api/keys", `{"name":" phone <b> & \u00e9 "}`)
		extra[r] = [2]string{field(t, a.body, "id"), field(t, a.body, "key")}
	}
	big := `{"name":"` + strings.Repeat("x", 1<<20) + `"}`
	plain := []struct {
		name, method, path, body string
		header                   []string
	}{
		{"health", "GET", "/health", "", nil},
		{"health with a wrong key", "GET", "/health", "", []string{"X-Api-Key", "x"}},
		{"health head", "HEAD", "/health", "", nil},
		{"no key", "GET", "/api/keys", "", nil},
		{"no key, unknown path", "GET", "/api/nothing", "", nil},
		{"wrong key", "GET", "/api/keys", "", []string{"X-Api-Key", "x"}},
		{"wrong key, right bearer", "GET", "/api/keys", "", []string{"X-Api-Key", "x", "Authorization", "Bearer " + mainKey}},
		{"wrong key, large body", "POST", "/api/keys", big, []string{"X-Api-Key", "x"}},
		{"bearer", "GET", "/api/keys", "", []string{"Authorization", "Bearer " + mainKey}},
		{"bearer without the word", "GET", "/api/keys", "", []string{"Authorization", mainKey}},
		{"bearer in small letters", "GET", "/api/keys", "", []string{"Authorization", "bearer " + mainKey}},
		{"basic", "GET", "/api/keys", "", []string{"Authorization", "Basic " + mainKey}},
		{"spaces around", "GET", "/api/keys", "", []string{"X-Api-Key", "  " + mainKey + " "}},
		{"key in the query", "GET", "/api/keys?api_key=" + mainKey, "", nil},
		{"key in a cookie", "GET", "/api/keys", "", []string{"Cookie", "session=" + mainKey, "X-CSRF-Token", mainKey}},
	}
	for _, c := range plain {
		same(t, both, c.name, func(r *running) answer { return r.ask(c.method, c.path, c.body, c.header...) })
	}
	signed := [][3]string{
		{"GET", "/api/keys", ""}, {"GET", "/api/%6beys", ""}, {"GET", "/api/keys?x=1", ""}, {"HEAD", "/api/keys", ""}, {"PUT", "/api/keys", "{}"},
		{"POST", "/api/keys", ""}, {"POST", "/api/keys", "{"}, {"POST", "/api/keys", `{"name":""}`}, {"POST", "/api/keys", `{"name":"  "}`},
		{"POST", "/api/keys", `{"name":5}`}, {"POST", "/api/keys", `[]`}, {"POST", "/api/keys", `null`}, {"POST", "/api/keys", big},
		{"POST", "/api/keys", `{"name":"second"} trailing`}, {"POST", "/api/keys", `{"NAME":"case"}`}, {"GET", "/api/keys", ""},
		{"DELETE", "/api/keys/none", ""}, {"DELETE", "/api/keys/", ""}, {"DELETE", "/api/keys/a%2Fb", ""}, {"DELETE", "/api/keys", ""}, {"GET", "/api/keys/none", ""},
		{"GET", "/api/events", ""}, {"GET", "/api/events?since=0", ""}, {"GET", "/api/events?since=1", ""}, {"GET", "/api/events?since=99", ""},
		{"GET", "/api/events?since=-1", ""}, {"GET", "/api/events?since=x", ""}, {"GET", "/api/events?since=", ""}, {"GET", "/api/events?since=9223372036854775808", ""},
		{"GET", "/api/events?since=99&boot=other", ""}, {"GET", "/api/events?since=x&boot=other", ""}, {"GET", "/api/events?since=1&since=99", ""}, {"POST", "/api/events", ""},
		{"GET", "/api/", ""}, {"GET", "/api/nothing", ""}, {"GET", "/api/keys/", ""}, {"GET", "/api/Keys", ""}, {"GET", "/api/keys;x", ""}, {"GET", "/api/keys%2F", ""},
		{"GET", "/api/configs/", ""}, {"PATCH", "/api/configs", "{}"}, {"GET", "/api/keys%00", ""}, {"GET", "/api/%2e%2e/health", ""},
		{"DELETE", "/api/traefik/overview", ""}, {"GET", "/api/restore/x.bak", ""}, {"GET", "/api/crowdsec/decisions/5", ""},
	}
	for _, c := range signed {
		same(t, both, strings.Join(c[:2], " ")+" "+c[2][:min(len(c[2]), 30)], func(r *running) answer { return r.main(c[0], c[1], c[2]) })
	}
	same(t, both, "extra key", func(r *running) answer { return r.ask("GET", "/api/keys", "", "X-Api-Key", extra[r][1]) })
	same(t, both, "extra key as bearer", func(r *running) answer {
		return r.ask("GET", "/api/events", "", "Authorization", "Bearer "+extra[r][1])
	})
	same(t, both, "the list shows the last use", func(r *running) answer { return r.main("GET", "/api/keys", "") })
	same(t, both, "delete", func(r *running) answer { return r.main("DELETE", "/api/keys/"+extra[r][0], "") })
	same(t, both, "delete again", func(r *running) answer { return r.main("DELETE", "/api/keys/"+extra[r][0], "") })
	same(t, both, "deleted key", func(r *running) answer { return r.ask("GET", "/api/keys", "", "X-Api-Key", extra[r][1]) })
	if a := both[1].main("GET", "/api/events", ""); os.Geteuid() != 0 && !strings.Contains(a.body, "Dynamic config at") {
		t.Fatalf("the start check reported nothing, so the events above compared nothing: %s", a.body)
	}
}

func TestDifferencesFromTheV1Agent(t *testing.T) {
	both := pair(t, nil)
	for _, c := range []struct {
		method, path string
		old, now     int
	}{
		{"POST", "/health", 200, 404}, {"DELETE", "/health", 200, 404},
		{"GET", "/api//keys", 301, 404}, {"GET", `/api\keys`, 404, 404}, {"GET", "/api/x/../keys", 301, 404}, {"GET", "/api/./keys", 301, 404},
		{"GET", "/x/../health", 301, 404}, {"GET", "/api", 301, 404}, {"DELETE", "/api/keys/../keys/x", 301, 404},
	} {
		old, now := both[0].main(c.method, c.path, ""), both[1].main(c.method, c.path, "")
		if old.status != c.old && !(c.old == 301 && old.status == 307) || now.status != c.now {
			t.Errorf("%s %s: v1 %d, v2 %d, want %d and %d", c.method, c.path, old.status, now.status, c.old, c.now)
		}
		if field(t, now.body, "code") != "not_found" {
			t.Errorf("%s %s: %s", c.method, c.path, now.body)
		}
	}
	old, now := both[0].main("GET", "/other", ""), both[1].main("GET", "/other", "")
	if old.status != 404 || now.status != 404 || !strings.HasPrefix(old.header.Get("Content-Type"), "text/plain") || field(t, now.body, "code") != "not_found" {
		t.Errorf("a path outside /api/: %+v %+v", old, now)
	}
}

func TestRateLimitMatchesTheV1Agent(t *testing.T) {
	both := pair(t, nil, "TMA_RATE_LIMIT=7")
	limited := 0
	for range 12 {
		same(t, both, "request", func(r *running) answer {
			a := r.main("GET", "/api/keys", "")
			if a.status == 429 {
				limited++
			}
			return a
		})
	}
	if limited < 8 {
		t.Fatalf("%d refused", limited)
	}
	old, now := both[0].ask("GET", "/api/keys", "", "X-Api-Key", "x"), both[1].ask("GET", "/api/keys", "", "X-Api-Key", "x")
	if old.status != 429 || now.status != 401 {
		t.Errorf("a wrong key counts on its own: v1 %d, v2 %d", old.status, now.status)
	}
	same(t, both, "health is never limited", func(r *running) answer { return r.ask("GET", "/health", "") })
}

func TestAShortKeyIsLimitedBeforeItIsChecked(t *testing.T) {
	both := pair(t, nil, "TMA_RATE_LIMIT=4", "TMA_API_KEY=short")
	for i, key := range []string{"x", "short", "y", "", "short", "z"} {
		same(t, both, fmt.Sprint("request ", i), func(r *running) answer {
			a := r.ask("GET", "/api/keys", "", "X-Api-Key", key)
			if i == 1 && a.status != 200 {
				t.Fatalf("the short key is not the main key: %d", a.status)
			}
			return a
		})
	}
}

func TestTheKeyFileWorksInBothDirections(t *testing.T) {
	dir := t.TempDir()
	first := start(t, "v1", dir)
	made := first.main("POST", "/api/keys", `{"name":"from v1"}`)
	oldID, oldKey := field(t, made.body, "id"), field(t, made.body, "key")
	first.ask("GET", "/api/keys", "", "X-Api-Key", oldKey)
	first.stop()

	second := start(t, "v2", dir)
	if a := second.ask("GET", "/api/keys", "", "X-Api-Key", oldKey); a.status != 200 || !strings.Contains(a.body, "from v1") {
		t.Fatalf("a key of the v1 agent does not work: %d %s", a.status, a.body)
	}
	made = second.main("POST", "/api/keys", `{"name":"from v2 <&> \u2028"}`)
	newKey := field(t, made.body, "key")
	second.stop()
	path := filepath.Join(dir, "backups", keyFile)
	before, _ := os.ReadFile(path)
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", info, err)
	}

	third := start(t, "v1", dir)
	a := third.ask("GET", "/api/keys", "", "X-Api-Key", newKey)
	if a.status != 200 || !strings.Contains(a.body, "from v2") || !strings.Contains(a.body, oldID) {
		t.Fatalf("the v1 agent does not take the keys back: %d %s\n%s", a.status, a.body, before)
	}
	if a := third.ask("GET", "/api/keys", "", "X-Api-Key", oldKey); a.status != 200 {
		t.Fatalf("%d", a.status)
	}
	if aside, _ := filepath.Glob(path + ".corrupt-*"); len(aside) != 0 {
		t.Fatal(aside)
	}
}
