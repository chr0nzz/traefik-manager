package policy

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEveryRouteHasAPolicy(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "contract", "routes.txt"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		want[line] = true
	}
	got := map[string]bool{}
	for _, p := range Default().All() {
		if p.Endpoint == "static" {
			continue
		}
		got[p.Method+" "+p.Rule] = true
	}
	for k := range want {
		if !got[k] {
			t.Errorf("no policy for %s", k)
		}
	}
	for k := range got {
		if !want[k] {
			t.Errorf("policy for %s, which is not in routes.txt", k)
		}
	}
}

func TestMatchesWerkzeug(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "werkzeug.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		parts := strings.Split(sc.Text(), "\t")
		if len(parts) != 5 {
			t.Fatalf("bad line %q", sc.Text())
		}
		method, result, rulePath, varsJSON := parts[0], parts[2], parts[3], parts[4]
		var path string
		if err := json.Unmarshal([]byte(parts[1]), &path); err != nil {
			t.Fatal(err)
		}
		n++
		if path != "" {
			checkResolution(t, method, path, result, rulePath, varsJSON)
		}
		if method == "OPTIONS" {
			continue
		}
		m, ok := Default().Lookup(method, path)
		switch result {
		case "match":
			if !ok || m.Rule != rulePath || m.Policy == nil {
				t.Errorf("%s %q: got %q %v want %s", method, path, m.Rule, ok, rulePath)
				continue
			}
			var vars map[string]string
			json.Unmarshal([]byte(varsJSON), &vars)
			for k, v := range vars {
				if m.Vars[k] != v {
					t.Errorf("%s %q: %s=%q want %q", method, path, k, m.Vars[k], v)
				}
			}
		case "method":
			if !ok || m.Policy != nil {
				t.Errorf("%s %q: want method not allowed, got %q %v", method, path, m.Rule, ok)
			}
		case "none", "redirect":
			if ok && m.Policy != nil {
				t.Errorf("%s %q: want no view, got %s", method, path, m.Rule)
			}
		}
	}
	if n < 1000 {
		t.Fatalf("only %d cases", n)
	}
}

func checkResolution(t *testing.T, method, path, result, want, more string) {
	t.Helper()
	r := Default().Resolve(method, path)
	switch result {
	case "match":
		if r.Outcome != Found {
			t.Errorf("%s %q: %+v, want a view", method, path, r)
		}
	case "options":
		if r.Outcome != Options || strings.Join(r.Allow, ",") != want || fmt.Sprint(r.Exempt) != more {
			t.Errorf("%s %q: %+v, want options %s %s", method, path, r, want, more)
		}
	case "method":
		if r.Outcome != WrongMethod || strings.Join(r.Allow, ",") != want {
			t.Errorf("%s %q: %+v, want %s", method, path, r, want)
		}
	case "redirect":
		var target string
		json.Unmarshal([]byte(want), &target)
		if r.Outcome != Redirect || r.Path != target {
			t.Errorf("%s %q: %+v, want a redirect to %q", method, path, r, target)
		}
	case "none":
		if r.Outcome != NotFound {
			t.Errorf("%s %q: %+v, want nothing", method, path, r)
		}
	default:
		t.Fatalf("result %q", result)
	}
}

func TestStaticFilesLoadDuringAForcedPasswordChange(t *testing.T) {
	m, _ := Default().Lookup("GET", "/static/css/app.css")
	if m.Policy == nil || !m.Policy.Flag(FlagPasswordChangeExempt) {
		t.Fatal("the page to change the password has no styles")
	}
}

func TestChecks(t *testing.T) {
	cases := []struct {
		method, path string
		has          []string
		not          []string
		flags        []string
	}{
		{"POST", "/api/auth/otp/enable", []string{Login, CSRF, SessionOnly}, []string{Public}, nil},
		{"GET", "/api/routes", []string{Login}, []string{CSRF, Public}, nil},
		{"POST", "/login", []string{Public, "limit:login_failure_limit"}, []string{Login}, []string{FlagPasswordChangeExempt, FlagInlineCSRF}},
		{"GET", "/static/app.js", []string{Public}, []string{Login}, nil},
		{"GET", "/api/health", []string{Public}, nil, []string{FlagPasswordChangeExempt}},
		{"POST", "/logout", []string{Public, CSRF}, []string{Login}, nil},
		{"HEAD", "/api/routes", []string{Login}, nil, nil},
	}
	for _, c := range cases {
		m, ok := Default().Lookup(c.method, c.path)
		if !ok || m.Policy == nil {
			t.Errorf("%s %s: no policy", c.method, c.path)
			continue
		}
		for _, h := range c.has {
			if !m.Policy.Has(h) {
				t.Errorf("%s %s: missing %s", c.method, c.path, h)
			}
		}
		for _, h := range c.not {
			if m.Policy.Has(h) {
				t.Errorf("%s %s: has %s", c.method, c.path, h)
			}
		}
		for _, fl := range c.flags {
			if !m.Policy.Flag(fl) {
				t.Errorf("%s %s: missing flag %s", c.method, c.path, fl)
			}
		}
	}
	m, _ := Default().Lookup("POST", "/api/auth/apikey/generate")
	if l := m.Policy.Limits(); len(l) != 4 || l[0] != "rate(5 per hour)" {
		t.Errorf("limits %v", l)
	}
	if got := Default().Methods("/api/settings/ui"); strings.Join(got, ",") != "GET,POST" {
		t.Errorf("methods %v", got)
	}
}

func TestEveryWriteNeedsLoginOrIsKnown(t *testing.T) {
	known := map[string]bool{
		"POST /login": true, "POST /login/otp": true, "POST /logout": true, "POST /setup": true,
		"POST /setup/test-crowdsec": true, "POST /setup/test-git": true,
	}
	for _, p := range Default().All() {
		if p.Method == "GET" || p.Has(Login) {
			continue
		}
		if !known[p.Method+" "+p.Rule] {
			t.Errorf("public write %s %s: review it and add it here", p.Method, p.Rule)
		}
	}
}

func TestParseRefusals(t *testing.T) {
	for name, text := range map[string]string{
		"fields":      "GET\t/\tindex\tlogin\n",
		"both":        "GET\t/\tindex\tpublic,login\t-\n",
		"neither":     "GET\t/\tindex\tcsrf\t-\n",
		"unknown":     "GET\t/\tindex\tlogin,admin\t-\n",
		"empty limit": "GET\t/\tindex\tlogin,limit:\t-\n",
		"duplicate":   "GET\t/\tindex\tlogin\t-\nGET\t/\tindex\tlogin\t-\n",
		"converter":   "GET\t/a/<uuid:id>\tx\tlogin\t-\n",
		"relative":    "GET\ta\tx\tlogin\t-\n",
		"mixed":       "GET\t/a/b<id>\tx\tlogin\t-\n",
	} {
		if _, err := Parse(text); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
