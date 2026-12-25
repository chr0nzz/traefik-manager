package routesapi

import (
	"encoding/json"
	"maps"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func TestFormViewsMatchV1(t *testing.T) {
	viewtest.Run(t, filepath.Join("testdata", "views-forms.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		return (&API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Notify: d.Notify, Now: d.Now, Pushed: d.Pushed}).Handlers()
	})
}

func formGate(t *testing.T, more string) *helpGate {
	t.Helper()
	return newWrappedGate(t, more, nil, nil)
}

func (h *helpGate) submit(path string, form url.Values, fetch bool) *httptest.ResponseRecorder {
	header := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	if fetch {
		header["X-Requested-With"] = "fetch"
	}
	return h.do("POST", path, form.Encode(), header)
}

func (h *helpGate) flash(t *testing.T, w *httptest.ResponseRecorder) (category, message string) {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		s, err := auth.NewSessionCodec([]byte(h.env["SECRET_KEY"])).Decode(c.Value, time.Now())
		list, _ := s["_flashes"].([]any)
		if err != nil || len(list) != 1 {
			t.Fatalf("session %v %v", s, err)
		}
		pair, _ := list[0].([]any)
		return pair[0].(string), pair[1].(string)
	}
	t.Fatal("no message")
	return "", ""
}

var formActions = map[string]struct {
	path string
	form url.Values
}{
	"new":              {"/save", url.Values{"serviceName": {"fresh"}, "subdomain": {"fresh.test"}, "targetIp": {"10.0.0.1"}, "targetPort": {"80"}}},
	"no name":          {"/save", url.Values{"serviceName": {""}}},
	"taken":            {"/save", url.Values{"serviceName": {"base"}, "subdomain": {"x.test"}, "targetIp": {"10.0.0.1"}, "targetPort": {"80"}}},
	"unknown agent":    {"/save", url.Values{"serviceName": {"fresh"}, "agent_id": {"zz"}}},
	"delete":           {"/delete/base", url.Values{}},
	"delete gone":      {"/delete/gone", url.Values{}},
	"delete, agent":    {"/delete/base", url.Values{"agent_id": {"zz"}}},
	"middleware":       {"/save-middleware", url.Values{"middlewareName": {"fresh"}, "middlewareContent": {"compress: {}"}}},
	"middleware empty": {"/save-middleware", url.Values{"middlewareName": {"fresh"}}},
	"middleware agent": {"/save-middleware", url.Values{"middlewareName": {"fresh"}, "middlewareContent": {"compress: {}"}, "agent_id": {"zz"}}},
	"unmake":           {"/delete-middleware/gone", url.Values{"force": {"true"}}},
	"unmake, agent":    {"/delete-middleware/gone", url.Values{"force": {"true"}, "agent_id": {"zz"}}},
}

func TestAFormDoesWhatTheFetchAnswerDoes(t *testing.T) {
	const broken = "http:\n  routers: [\n"
	for name, action := range formActions {
		for state, text := range map[string]string{"good": "", "broken": broken} {
			var files [2]map[string]string
			var answers [2]*httptest.ResponseRecorder
			var gates [2]*helpGate
			for i, fetch := range []bool{true, false} {
				h := formGate(t, "")
				if text != "" {
					os.WriteFile(h.cfg, []byte(text), 0o644)
				}
				gates[i], answers[i] = h, h.submit(action.path, action.form, fetch)
				files[i] = viewtest.Snapshot(h.dir)
			}
			if !maps.Equal(withoutTimes(files[0]), withoutTimes(files[1])) {
				t.Errorf("%s, %s file\nfetch %v\nform  %v", name, state, files[0], files[1])
			}
			var want struct {
				OK      bool   `json:"ok"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(answers[0].Body.Bytes(), &want); err != nil || want.Message == "" {
				t.Fatalf("%s, %s file: %s", name, state, answers[0].Body)
			}
			category, message := gates[1].flash(t, answers[1])
			if answers[1].Code != 302 || answers[1].Header().Get("Location") != "/" || message != want.Message || (category == "success") != want.OK {
				t.Errorf("%s, %s file: %d %s %q, fetch %s", name, state, answers[1].Code, category, message, answers[0].Body)
			}
			if strings.Contains(name, "agent") && (message != "Agent not found" || answers[0].Code != 404) {
				t.Errorf("%s: %d %q", name, answers[0].Code, message)
			}
			if state == "broken" && !strings.Contains(name, "agent") && !strings.Contains(name, "name") && !strings.Contains(name, "empty") {
				if now, _ := os.ReadFile(gates[1].cfg); category != "error" || !strings.Contains(message, "dynamic.yml") || !strings.Contains(strings.ToLower(message), "line 2") || string(now) != broken {
					t.Errorf("%s with a broken file: %q", name, message)
				}
			}
		}
	}
}

func withoutTimes(files map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range files {
		out[backupTime.ReplaceAllString(k, ".time.bak")] = v
	}
	return out
}

var backupTime = regexp.MustCompile(`\.\d{8}_\d{6}\w*\.bak$`)

func TestFormsGoBackToTheStartOfThisSite(t *testing.T) {
	h := formGate(t, "")
	for path, want := range map[string]string{"/save": "/", "/de/save": "/de/"} {
		if w := h.submit(path, url.Values{"next": {"//evil.test"}}, false); w.Code != 302 || w.Header().Get("Location") != want {
			t.Errorf("%s: %d %q", path, w.Code, w.Header().Get("Location"))
		}
	}
	_, message := h.flash(t, h.submit("/de/save", url.Values{}, false))
	if message == "" || message == "Service name is required" {
		t.Errorf("not in the language of the page: %q", message)
	}
}

func TestRefusedFormsWriteNothing(t *testing.T) {
	for name, action := range formActions {
		h := formGate(t, "")
		before := viewtest.Snapshot(h.dir)
		for caller, key := range map[string]string{"nobody": "", "wrong key": "tm_wrong"} {
			w := h.do("POST", action.path, action.form.Encode(), map[string]string{"Content-Type": "application/x-www-form-urlencoded", "X-Api-Key": key})
			if w.Code != 403 || !maps.Equal(before, viewtest.Snapshot(h.dir)) || strings.HasPrefix(w.Body.String(), "{") {
				t.Errorf("%s as %s: %d %s", name, caller, w.Code, w.Body)
			}
		}
	}
}

func TestAFormThatIsRefusedSaysWhy(t *testing.T) {
	form := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	down := func(h *helpGate) {
		os.WriteFile(filepath.Join(h.dir, "agents.yml"), []byte(`{"agents": [{"id": "a1", "name": "edge", "url": "http://127.0.0.1:1", "api_key": "k"}]}`), 0o600)
	}
	for name, c := range map[string]struct {
		path, body, ctype, want string
		code                    int
	}{
		"agent down":            {"/save", "serviceName=x&subdomain=x.test&targetIp=h&targetPort=1&agent_id=a1", form["Content-Type"], "Cannot reach agent", 302},
		"agent down, delete":    {"/delete/base", "agent_id=a1", form["Content-Type"], "Cannot reach agent", 302},
		"agent down, new":       {"/save-middleware", "middlewareName=m&middlewareContent=compress:+{}&agent_id=a1", form["Content-Type"], "Cannot reach agent", 302},
		"agent down, unmake":    {"/delete-middleware/m", "agent_id=a1", form["Content-Type"], "Cannot reach agent", 302},
		"cut off":               {"/save", "--x\r\nContent-Disposition: form-data; name=\"serviceName\"\r\n\r\nab", "multipart/form-data; boundary=x", "", 302},
		"over the limit":        {"/save", "serviceName=" + strings.Repeat("x", 600_000), form["Content-Type"], "too large", 413},
		"over the limit, parts": {"/save", strings.Repeat("x", 2<<20), "multipart/form-data; boundary=x", "too large", 413},
		"no such address":       {"/delete-middleware/a/b", "", form["Content-Type"], "Not Found", 404},
	} {
		h := formGate(t, "")
		down(h)
		before := viewtest.Snapshot(h.dir)
		w := h.do("POST", c.path, c.body, map[string]string{"Content-Type": c.ctype})
		if w.Code != c.code || !maps.Equal(before, viewtest.Snapshot(h.dir)) {
			t.Errorf("%s: %d %.200s", name, w.Code, w.Body)
			continue
		}
		text := w.Body.String()
		if w.Code == 302 {
			var category string
			if category, text = h.flash(t, w); category != "error" || text == "" || w.Header().Get("Location") != "/" {
				t.Errorf("%s: %s %q to %s", name, category, text, w.Header().Get("Location"))
			}
		}
		if !strings.Contains(text, c.want) {
			t.Errorf("%s: %.200s", name, text)
		}
	}
}
