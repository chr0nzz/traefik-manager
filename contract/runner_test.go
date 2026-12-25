package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMatchJSONPath(t *testing.T) {
	cases := []struct {
		pattern, at string
		want        bool
	}{
		{"$.a.b", "$.a.b", true},
		{"$.a.b", "$.a.c", false},
		{"$.items[*].id", "$.items[3].id", true},
		{"$.items[*].id", "$.items[3].name", false},
		{"..time", "$.x[1].time", true},
		{"..time", "$.x[1].timeout", false},
	}
	for _, c := range cases {
		if got := matchJSONPath(c.pattern, c.at); got != c.want {
			t.Errorf("matchJSONPath(%q, %q) = %v", c.pattern, c.at, got)
		}
	}
}

func TestLookupPath(t *testing.T) {
	doc := map[string]any{"a": []any{map[string]any{"id": "x1"}, map[string]any{"id": 7.0}}}
	if v, err := lookupPath(doc, "$.a[0].id"); err != nil || v != "x1" {
		t.Fatalf("got %v %v", v, err)
	}
	if v, err := lookupPath(doc, "$.a[1].id"); err != nil || v != 7.0 {
		t.Fatalf("got %v %v", v, err)
	}
	for _, bad := range []string{"a", "$.b", "$.a[5].id", "$.a[x]", "$.a[0"} {
		if _, err := lookupPath(doc, bad); err == nil {
			t.Errorf("lookupPath(%q) should fail", bad)
		}
	}
}

func TestCaptureRejectsReservedAndEmpty(t *testing.T) {
	e := &Env{}
	if err := e.capture(&Case{Capture: map[string]string{"STUB": "$.a"}}, []byte(`{"a":"v"}`), ""); err == nil {
		t.Error("reserved name accepted")
	}
	if err := e.capture(&Case{Capture: map[string]string{"lower": "$.a"}}, []byte(`{"a":"v"}`), ""); err == nil {
		t.Error("lower case name accepted")
	}
	if err := e.capture(&Case{Capture: map[string]string{"ID": "$.a"}}, []byte(`{"a":""}`), ""); err == nil {
		t.Error("empty value accepted")
	}
	if err := e.capture(&Case{Capture: map[string]string{"ID": "$.a"}}, []byte(`{"a":"abc123"}`), ""); err != nil || e.caught["ID"] != "abc123" {
		t.Fatalf("capture failed: %v", err)
	}
}

func TestCaptureFromHTMLAndLocation(t *testing.T) {
	e := &Env{}
	page := []byte(`<form><input type="hidden" name="csrf_token" value="tok-123"></form>`)
	loc := "https://10.200.0.50/authorize?state=st-1&nonce=no-2&code_challenge=x"
	c := &Case{Capture: map[string]string{"TOKEN": "csrf", "STATE": "location:state", "NONCE": "location:nonce"}}
	if err := e.capture(c, page, loc); err != nil {
		t.Fatal(err)
	}
	if e.caught["TOKEN"] != "tok-123" || e.caught["STATE"] != "st-1" || e.caught["NONCE"] != "no-2" {
		t.Fatalf("caught %v", e.caught)
	}
	for _, bad := range []map[string]string{{"X": "csrf"}, {"X": "location:missing"}} {
		if err := e.capture(&Case{Capture: bad}, []byte("<p>no form</p>"), loc); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	if err := e.capture(&Case{Capture: map[string]string{"X": "location:state"}}, nil, ""); err == nil {
		t.Error("missing Location accepted")
	}
}

func TestDiffersAcceptsOnlyItsStatus(t *testing.T) {
	c := &Case{Differs: &Differs{Status: 400, Why: "x"}}
	if !c.otherStatus(&Result{Status: 400}) || c.otherStatus(&Result{Status: 200}) || c.otherStatus(&Result{Status: 500}) || (&Case{}).otherStatus(&Result{Status: 400}) {
		t.Error("wrong status accepted")
	}
	for _, d := range []*Differs{{Status: 400}, {Status: 200, Why: "x"}} {
		cf := &CaseFile{Cases: []Case{{Name: "a", Method: "GET", Path: "/", Differs: d}}}
		if cf.validate() == nil {
			t.Errorf("%+v accepted", d)
		}
	}
}

func TestTOTPMatchesRFC6238(t *testing.T) {
	secret := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	for _, c := range []struct {
		at   int64
		want string
	}{{59, "287082"}, {1111111109, "081804"}, {1234567890, "005924"}, {2000000000, "279037"}} {
		got, err := totp(secret, time.Unix(c.at, 0))
		if err != nil || got != c.want {
			t.Errorf("totp at %d = %s %v, want %s", c.at, got, err, c.want)
		}
	}
	if got := expandTOTP("code={{TOTP:"+secret+"}}", time.Unix(59, 0)); got != "code=287082" {
		t.Errorf("expand = %s", got)
	}
	if got := expandTOTP("{{TOTP:not-base32}}", time.Unix(59, 0)); got != "{{TOTP:not-base32}}" {
		t.Errorf("bad secret expanded to %s", got)
	}
}

func TestStubOIDCProvider(t *testing.T) {
	s := &Stub{}
	call := func(method, path string, form url.Values, auth string) (int, map[string]any) {
		var body io.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		}
		req := httptest.NewRequest(method, "https://"+oidcHost+path, body)
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		rec := httptest.NewRecorder()
		s.serveOIDC(rec, req)
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	if code, d := call("GET", "/.well-known/openid-configuration", nil, ""); code != 200 || d["issuer"] != oidcIssuer {
		t.Fatalf("discovery %d %v", code, d)
	}
	good := url.Values{"code": {"nonce-1"}, "client_id": {"tm"}, "client_secret": {oidcSecret}, "code_verifier": {"v"}}
	code, tok := call("POST", "/token", good, "")
	if code != 200 {
		t.Fatalf("token %d %v", code, tok)
	}
	parts := strings.Split(tok["id_token"].(string), ".")
	if len(parts) != 3 {
		t.Fatalf("id_token %v", tok["id_token"])
	}
	mac := hmac.New(sha256.New, []byte(oidcSecret))
	mac.Write([]byte(parts[0] + "." + parts[1]))
	if b64(mac.Sum(nil)) != parts[2] {
		t.Fatal("bad signature")
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims map[string]any
	json.Unmarshal(raw, &claims)
	if claims["nonce"] != "nonce-1" || claims["aud"] != "tm" || claims["iss"] != oidcIssuer {
		t.Fatalf("claims %v", claims)
	}
	seen := map[string]bool{}
	for kind := range idTokens {
		good.Set("code", kind+".nonce-1")
		code, answer := call("POST", "/token", good, "")
		token, _ := answer["id_token"].(string)
		raw, _ := base64.RawURLEncoding.DecodeString(strings.Split(token+"..", ".")[1])
		if code != 200 || !strings.Contains(string(raw), `"nonce":"nonce-1"`) || seen[token] {
			t.Errorf("%s: %d %s", kind, code, raw)
		}
		seen[token] = true
	}
	for _, bad := range []url.Values{
		{"code": {"n"}, "client_id": {"tm"}, "client_secret": {"wrong"}, "code_verifier": {"v"}},
		{"code": {""}, "client_id": {"tm"}, "client_secret": {oidcSecret}, "code_verifier": {"v"}},
		{"code": {"n"}, "client_id": {"tm"}, "client_secret": {oidcSecret}},
	} {
		if code, _ := call("POST", "/token", bad, ""); code != 401 {
			t.Errorf("bad token request %v answered %d", bad, code)
		}
	}
	if code, _ := call("GET", "/userinfo", nil, ""); code != 401 {
		t.Error("userinfo without token")
	}
	if code, d := call("GET", "/userinfo", nil, "Bearer "+oidcAccess); code != 200 || d["email"] != oidcEmail {
		t.Errorf("userinfo %d %v", code, d)
	}
}

func testEnv(t *testing.T) *Env {
	stub, err := startStub(t.TempDir(), filepath.Join(t.TempDir(), "ca.pem"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stub.Close)
	return &Env{Dir: "/tmp/tm-contract-abc", Port: 5123, stub: stub, csrf: "tok123", caught: map[string]string{"ID": "abcdef", "LONG": "abcdefgh"}}
}

func TestNormalize(t *testing.T) {
	e := testEnv(t)
	in := map[string]any{
		"path":       "/tmp/tm-contract-abc/config/x.yml",
		"url":        "http://" + e.stub.Addr + "/api",
		"self":       "http://127.0.0.1:5123/login",
		"encoded":    "redirect_uri=http%3A%2F%2F127.0.0.1%3A5123%2Fcb",
		"csrf_token": "anything",
		"ids":        []any{"abcdefgh", "abcdef"},
		"skip":       map[string]any{"time": "now"},
	}
	out := e.normalize(in, []string{"..time"}, "$").(map[string]any)
	want := map[string]any{
		"path":       "{{TMP}}/config/x.yml",
		"url":        "http://{{STUB}}/api",
		"self":       "http://{{TARGET}}/login",
		"encoded":    "redirect_uri=http%3A%2F%2F{{TARGET}}%2Fcb",
		"csrf_token": "{{IGNORED}}",
		"ids":        []any{"{{LONG}}", "{{ID}}"},
		"skip":       map[string]any{"time": "{{IGNORED}}"},
	}
	if d := diffJSON("$", want, out); len(d) > 0 {
		t.Fatal(strings.Join(d, "\n"))
	}
}

func TestDiffResults(t *testing.T) {
	a := &Result{Status: 200, Type: "application/json", JSON: map[string]any{"a": 1.0, "b": []any{1.0}}, Files: map[string]string{"f": "x\ny"}}
	b := &Result{Status: 201, Type: "application/json", JSON: map[string]any{"a": 2.0, "c": true, "b": []any{}}, Files: map[string]string{"f": "x\nz"}}
	d := strings.Join(diffResults(a, b), "\n")
	for _, s := range []string{"status: want 200, got 201", "$.a: want 1, got 2", "$.c: unexpected", "$.b: want 1 items, got 0", "file f differs", "line 2"} {
		if !strings.Contains(d, s) {
			t.Errorf("diff misses %q:\n%s", s, d)
		}
	}
	if len(diffResults(a, a)) != 0 {
		t.Error("identical results differ")
	}
}

const testSpec = `openapi: 3.1.0
paths:
  /api/things/{id}:
    get:
      responses:
        '200':
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Thing'
        '404':
          $ref: '#/components/responses/NotFound'
  /api/agents/proxy/{agent_id}/{path}:
    get:
      responses:
        '200':
          description: any
components:
  responses:
    NotFound:
      content:
        application/json:
          schema:
            type: object
            properties:
              error: {type: string}
  schemas:
    Base:
      type: object
      properties:
        id: {type: string}
    Thing:
      allOf:
        - $ref: '#/components/schemas/Base'
        - type: object
          properties:
            tags:
              type: array
              items: {type: string}
            kind:
              type: [string, 'null']
              enum: [a, b, null]
            extra:
              type: object
              additionalProperties: {type: integer}
            choice:
              oneOf:
                - type: string
                - type: integer
`

func TestSpecCheck(t *testing.T) {
	p := filepath.Join(t.TempDir(), "openapi.yaml")
	os.WriteFile(p, []byte(testSpec), 0o600)
	s, err := loadSpec(p)
	if err != nil {
		t.Fatal(err)
	}
	ok := map[string]any{"id": "x", "tags": []any{"a"}, "kind": nil, "extra": map[string]any{"n": 1.0}, "choice": 3.0}
	if issues := s.Check(&Result{Method: "GET", Path: "/api/things/1?x=1", Status: 200, Type: "application/json"}, ok); len(issues) != 0 {
		t.Fatalf("valid answer flagged: %v", issues)
	}
	bad := map[string]any{"id": 1.0, "tags": []any{1.0, 2.0}, "kind": "c", "extra": map[string]any{"n": "s"}, "choice": true, "new": 1.0}
	issues := strings.Join(s.Check(&Result{Method: "GET", Path: "/api/things/1", Status: 200, Type: "application/json"}, bad), "\n")
	for _, want := range []string{"$.id: integer", "$.tags[*]: integer", "$.kind: c not in enum", "$.extra.n: string", "$.choice: boolean", "$.new: undocumented field"} {
		if !strings.Contains(issues, want) {
			t.Errorf("missing %q in:\n%s", want, issues)
		}
	}
	if strings.Count(issues, "$.tags[*]") != 1 {
		t.Errorf("array issues not folded:\n%s", issues)
	}
	if got := s.Check(&Result{Method: "GET", Path: "/api/things/1", Status: 404, Type: "application/json"}, map[string]any{"error": "x"}); len(got) != 0 {
		t.Errorf("404 via $ref flagged: %v", got)
	}
	if got := s.Check(&Result{Method: "GET", Path: "/api/things/1", Status: 500, Type: "application/json"}, map[string]any{}); len(got) != 1 {
		t.Errorf("undocumented status not flagged: %v", got)
	}
	if got := s.Check(&Result{Method: "POST", Path: "/api/things/1", Status: 200, Type: "application/json"}, map[string]any{}); len(got) != 1 {
		t.Errorf("missing operation not flagged: %v", got)
	}
	if raw, op := s.operation("GET", "/api/agents/proxy/a1/api/routes/x"); op == nil || raw != "/api/agents/proxy/{agent_id}/{path}" {
		t.Errorf("multi segment path param not matched: %q", raw)
	}
}

func TestLoadRoutes(t *testing.T) {
	p := filepath.Join(t.TempDir(), "routes.txt")
	os.WriteFile(p, []byte("GET /api/routes/<path:route_id>/raw\nGET /api/routes/all\nDELETE /api/crowdsec/decisions/<int:decision_id>\n"), 0o600)
	rules, err := loadRoutes(p)
	if err != nil || len(rules) != 3 {
		t.Fatalf("%v %d", err, len(rules))
	}
	if rules[0].rule != "/api/routes/all" {
		t.Errorf("static rule not first: %s", rules[0].rule)
	}
	for _, r := range rules {
		switch r.rule {
		case "/api/routes/<path:route_id>/raw":
			if !r.re.MatchString("/api/routes/a/b@file/raw") {
				t.Error("path param must match slashes")
			}
		case "/api/crowdsec/decisions/<int:decision_id>":
			if r.re.MatchString("/api/crowdsec/decisions/1/2") {
				t.Error("int param matched slash")
			}
		}
	}
}

func TestStubServesFixturesAndBlocksTraversal(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "traefik-api", "http"), 0o700)
	os.WriteFile(filepath.Join(root, "traefik-api", "overview.json"), []byte(`{"ok":true}`), 0o600)
	os.MkdirAll(filepath.Join(root, "services", "agent"), 0o700)
	os.WriteFile(filepath.Join(root, "services", "agent", "x.json"), []byte(`{"get":1}`), 0o600)
	os.WriteFile(filepath.Join(root, "services", "agent", "x.POST.json"), []byte(`{"post":1}`), 0o600)
	os.WriteFile(filepath.Join(root, "secret.json"), []byte(`{"secret":1}`), 0o600)
	s, err := startStub(root, filepath.Join(t.TempDir(), "ca.pem"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	get := func(method, path string) (int, string) {
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		return rec.Code, rec.Body.String()
	}
	if code, body := get("GET", "/api/overview"); code != 200 || body != `{"ok":true}` {
		t.Errorf("overview: %d %s", code, body)
	}
	if _, body := get("GET", "/_/agent/x"); body != `{"get":1}` {
		t.Errorf("service get: %s", body)
	}
	if _, body := get("POST", "/_/agent/x"); body != `{"post":1}` {
		t.Errorf("service post: %s", body)
	}
	for _, p := range []string{"/api/../secret", "/_/../secret", "/_/agent/../../secret", "/_/../../secret"} {
		if code, body := get("GET", p); code != http.StatusNotFound || strings.Contains(body, "secret") {
			t.Errorf("%s served %d %s", p, code, body)
		}
	}
	req := httptest.NewRequest("GET", "http://example.org/x", nil)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Errorf("external host without fixture: %d", rec.Code)
	}
}

func TestExpandVarsInSettings(t *testing.T) {
	in := map[string]any{"a": "{{CONFIG}}/acme.json", "b": []any{"{{STUB}}/x", 3}, "c": map[string]any{"d": "{{LOGS}}"}}
	out := expandVars(in, map[string]string{"CONFIG": "/c", "STUB": "http://s", "LOGS": "/l"}).(map[string]any)
	want := map[string]any{"a": "/c/acme.json", "b": []any{"http://s/x", 3}, "c": map[string]any{"d": "/l"}}
	if d := diffJSON("$", want, out); len(d) > 0 {
		t.Fatal(strings.Join(d, "\n"))
	}
}

func TestSortUnordered(t *testing.T) {
	in := map[string]any{"a": []any{"c", "a", "b"}, "b": []any{"z", "y"}}
	out := sortUnordered(in, []string{"$.a"}, "$").(map[string]any)
	if d := diffJSON("$", map[string]any{"a": []any{"a", "b", "c"}, "b": []any{"z", "y"}}, out); len(d) > 0 {
		t.Fatal(strings.Join(d, "\n"))
	}
	top := sortUnordered([]any{"b", "a"}, []string{"$"}, "$")
	if d := diffJSON("$", []any{"a", "b"}, top); len(d) > 0 {
		t.Fatal(strings.Join(d, "\n"))
	}
}

func TestStubContentTypeByExtension(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "traefik-api"), 0o700)
	os.WriteFile(filepath.Join(root, "traefik-api", "i.png"), []byte("\x89PNG"), 0o600)
	s, err := startStub(root, filepath.Join(t.TempDir(), "ca.pem"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest("GET", "/api/i.png", nil))
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("content type %q", ct)
	}
}

func TestSpecIssuesPointAtTheSchema(t *testing.T) {
	p := filepath.Join(t.TempDir(), "openapi.yaml")
	os.WriteFile(p, []byte(testSpec), 0o600)
	s, err := loadSpec(p)
	if err != nil {
		t.Fatal(err)
	}
	bad := map[string]any{"id": "x", "tags": []any{1.0}, "new": 1.0, "extra": map[string]any{"n": "s"}}
	got := map[string]string{}
	for _, i := range s.Issues(&Result{Method: "GET", Path: "/api/things/1", Status: 200, Type: "application/json"}, bad) {
		got[i.Kind+" "+i.At] = i.Ptr
	}
	want := map[string]string{
		"field $.new":    "#/components/schemas/Thing",
		"type $.tags[*]": "#/components/schemas/Thing/allOf/1/properties/tags/items",
		"type $.extra.n": "#/components/schemas/Thing/allOf/1/properties/extra/additionalProperties",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: ptr %q, want %q (all %v)", k, got[k], v, got)
		}
	}
	st := s.Issues(&Result{Method: "GET", Path: "/api/things/1", Status: 500, Type: "application/json"}, map[string]any{})
	if len(st) != 1 || st[0].Kind != "status" || st[0].Ptr != "#/paths/~1api~1things~1{id}/get" {
		t.Errorf("status issue %+v", st)
	}
}

func TestWriteStaysInsideTheTempDir(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	victim := filepath.Join(outside, "victim.yml")
	os.WriteFile(victim, []byte("keep"), 0o600)
	os.Symlink(outside, filepath.Join(dir, "out"))
	os.Symlink(victim, filepath.Join(dir, "file.yml"))
	os.Mkdir(filepath.Join(dir, "in"), 0o755)
	os.Symlink("in", filepath.Join(dir, "inlink"))
	e := &Env{Dir: dir, stub: &Stub{}}
	text := "new"
	for _, name := range []string{"out/victim.yml", "file.yml", "../x.yml", "/etc/x.yml"} {
		if err := e.writeFiles(&Case{Name: "c", Write: map[string]*string{name: &text}}); err == nil {
			t.Errorf("%s: written", name)
		}
	}
	if err := e.writeFiles(&Case{Name: "c", Write: map[string]*string{"out/victim.yml": nil}}); err == nil {
		t.Error("removed through a symlink leaving the temp dir")
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("file outside the temp dir changed: %q", b)
	}
	if err := e.writeFiles(&Case{Name: "c", Write: map[string]*string{"inlink/a.yml": &text, "b.yml": &text}}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "in", "a.yml")); string(b) != "new" {
		t.Fatal("symlink inside the temp dir not followed")
	}
	if err := e.writeFiles(&Case{Name: "c", Write: map[string]*string{"b.yml": nil, "gone.yml": nil}}); err != nil {
		t.Fatal(err)
	}
}

func TestLineEndOnlyForgivesTheLastLineBreak(t *testing.T) {
	want := &Result{Status: 200, Files: map[string]string{"a": "x: 1"}}
	other := &Case{Differs: &Differs{LineEnd: true, Why: "w"}}
	for text, same := range map[string]bool{"x: 1": true, "x: 1\n": true, "x: 1\n\n": false, "x: 2\n": false, "": false} {
		got := &Result{Status: 200, Files: map[string]string{"a": text}}
		if d := diffResults(want, other.withoutLineEnds(want, got)); (len(d) == 0) != same {
			t.Errorf("%q: %v", text, d)
		}
		if d := diffResults(want, (&Case{}).withoutLineEnds(want, got)); (len(d) == 0) != (text == "x: 1") {
			t.Errorf("%q without differs: %v", text, d)
		}
	}
	if other.otherStatus(&Result{}) {
		t.Error("line_end accepts another status")
	}
}

func TestDifferentFilesAcceptOnlyTheirText(t *testing.T) {
	want := &Result{Status: 200, Files: map[string]string{"a": "lost", "b": "1"}}
	other := &Case{Differs: &Differs{Files: map[string]string{"a": "kept"}, Why: "w"}}
	for _, c := range []struct {
		a, b string
		same bool
	}{{"kept", "1", true}, {"lost", "1", true}, {"other", "1", false}, {"kept", "2", false}} {
		got := &Result{Status: 200, Files: map[string]string{"a": c.a, "b": c.b}}
		if d := diffResults(want, other.withoutDifferences(want, got)); (len(d) == 0) != c.same {
			t.Errorf("%+v: %v", c, d)
		}
	}
	if (&CaseFile{Cases: []Case{{Name: "a", Method: "GET", Path: "/", Differs: &Differs{Files: map[string]string{"a": "x"}}}}}).validate() == nil {
		t.Error("files without why accepted")
	}
}

func TestTheStubPassesRequestsToARealAgent(t *testing.T) {
	var seen []string
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.RequestURI+" "+r.Header.Get("X-Api-Key"))
	}))
	defer agent.Close()
	s, err := startStub(t.TempDir(), filepath.Join(t.TempDir(), "ca.pem"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.UseAgent(agent.URL, "main"); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"stored", ""} {
		req, _ := http.NewRequest("POST", s.URL()+"/_/agent/api/a%2Fb?x=1", strings.NewReader("{}"))
		if key != "" {
			req.Header.Set("X-Api-Key", key)
		}
		if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 200 {
			t.Fatal(resp, err)
		}
	}
	if got := strings.Join(seen, "\n"); got != "POST /api/a%2Fb?x=1 main\nPOST /api/a%2Fb?x=1 " {
		t.Errorf("%s", got)
	}
}

func TestWhatOnlyGoAnswersIsChecked(t *testing.T) {
	answer := func(ctype, policy string, v any) *Result {
		h := http.Header{}
		if policy != "" {
			h.Set("Content-Security-Policy", policy)
		}
		return &Result{Type: ctype, JSON: v, header: h}
	}
	for _, c := range []struct {
		ctype, policy string
		ok            bool
	}{
		{"text/html", pagePolicy, true},
		{"text/html", "", false},
		{"text/html", "default-src *", false},
		{"image/svg+xml", "", false},
		{"application/json", "", true},
		{"application/json", pagePolicy, false},
	} {
		if got := len(checkPolicy(answer(c.ctype, c.policy, nil))) == 0; got != c.ok {
			t.Errorf("%s with %q accepted: %v", c.ctype, c.policy, got)
		}
	}
	v2 := &V2{JSON: map[string]any{"skipped": []any{"a.yml"}}}
	want := &Result{JSON: map[string]any{"ok": true}}
	found, rest := v2.check(want, answer("application/json", "", map[string]any{"ok": true, "skipped": []any{"a.yml"}}))
	if len(found) != 0 || len(diffResults(&Result{Type: "application/json", JSON: want.JSON}, rest)) != 0 {
		t.Errorf("the right field is refused: %v %v", found, rest)
	}
	if found, _ := v2.check(want, answer("application/json", "", map[string]any{"ok": true})); len(found) == 0 {
		t.Error("a missing field is accepted")
	}
	if found, _ := (&V2{Headers: map[string]string{"X-Test": ""}}).check(want, answer("text/html", "", nil)); len(found) != 0 {
		t.Errorf("a header that must be missing: %v", found)
	}
}

func TestAnswersV1DoesNotGive(t *testing.T) {
	yamlForm, jsonForm := "- at: 5\n  msg: 'a: b'\n", "[\n  {\n    \"msg\": \"a: b\",\n    \"at\": 5\n  }\n]\n"
	for name, c := range map[string]struct {
		file, want, got string
		mustBeJSON      bool
		same            bool
	}{
		"v1 writes YAML":              {"config/notifications.yml", jsonForm, yamlForm, false, true},
		"Go writes JSON":              {"config/notifications.yml", yamlForm, jsonForm, true, true},
		"Go must not write YAML":      {"config/notifications.yml", jsonForm, yamlForm, true, false},
		"another value":               {"config/notifications.yml", jsonForm, "- {at: 6, msg: 'a: b'}\n", false, false},
		"a captured id":               {"config/templates.yml", "{\"templates\": [{\"id\": \"{{A}}\"}]}\n", "templates:\n- id: {{A}}\n", false, true},
		"a broken file":               {"config/notifications.yml", jsonForm, "- [\n", false, false},
		"a missing file":              {"config/notifications.yml", jsonForm, "<missing>", false, false},
		"Traefik's files stay a text": {"config/dynamic.yml", "a: 1\n", "{\"a\": 1}\n", false, false},
	} {
		if got := sameFile(c.file, c.want, c.got, c.mustBeJSON); got != c.same {
			t.Errorf("%s: %v", name, got)
		}
	}
	whole, one := &CaseFile{V2Only: "all"}, &CaseFile{}
	if whole.v2Only(&Case{}) != "all" || one.v2Only(&Case{V2Only: "this"}) != "this" || one.v2Only(&Case{}) != "" {
		t.Error("the reason of a file or a case is not found")
	}
	if !(&Options{Start: "/x/targets/python.sh"}).isV1() || (&Options{Start: "/x/targets/go.sh"}).isV1() {
		t.Error("only python.sh is v1")
	}
}
