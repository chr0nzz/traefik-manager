package gate

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/flaskcookie"
	"github.com/chr0nzz/traefik-manager/internal/localetest"
	"github.com/chr0nzz/traefik-manager/internal/policy"
)

type corpus struct {
	Callers map[string]struct {
		Session string            `json:"session"`
		Headers map[string]string `json:"headers"`
		Kind    string            `json:"kind"`
	} `json:"callers"`
	Now       float64 `json:"now"`
	SecretKey string  `json:"secret_key"`
	Settings  map[string]struct {
		YAML     string            `json:"yaml"`
		Env      map[string]string `json:"env"`
		Fallback bool              `json:"fallback"`
		HandOff  bool              `json:"handoff"`
	} `json:"settings"`
	Compiled []string          `json:"compiled"`
	Cookies  map[string]string `json:"cookies"`
	Bodies   []string          `json:"bodies"`
	Inactive int               `json:"inactivity_minutes"`
}

type pyCase struct {
	Settings, Caller, Method, Rule, Prefix string
	Status                                 int
	Location                               string
	Body, CType                            string
	SetCookie                              []any
	Vary                                   string
}

func loadCorpus(t *testing.T) (corpus, []pyCase) {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "requests.jsonl.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	var c corpus
	sc.Scan()
	if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	var cases []pyCase
	for sc.Scan() {
		var row []any
		if err := json.Unmarshal(sc.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		pc := pyCase{
			Settings: row[0].(string), Caller: row[1].(string), Method: row[2].(string), Rule: row[3].(string),
			Prefix: row[4].(string), Status: int(row[5].(float64)), Location: row[6].(string),
			Body: c.Bodies[int(row[7].(float64))], CType: c.Bodies[int(row[8].(float64))], Vary: row[10].(string),
		}
		if row[9] != nil {
			pc.SetCookie = row[9].([]any)
		}
		cases = append(cases, pc)
	}
	return c, cases
}

var convRe = regexp.MustCompile(`<(?:(\w+):)?\w+>`)

func fillRule(rule string) string {
	return convRe.ReplaceAllStringFunc(rule, func(m string) string {
		switch {
		case strings.HasPrefix(m, "<int:"):
			return "1"
		case strings.HasPrefix(m, "<path:"):
			return "a/b"
		}
		return "x"
	})
}

type fixture struct {
	gates map[string]*Gate
	c     corpus
}

const forwarded = 299

func newFixture(t *testing.T, c corpus, handlers map[string]Handler) *fixture {
	t.Helper()
	loc := localetest.Dir(t)
	fx := &fixture{gates: map[string]*Gate{}, c: c}
	now := time.Unix(0, int64(c.Now*1e9))
	for name, spec := range c.Settings {
		dir := t.TempDir()
		path := filepath.Join(dir, "manager.yml")
		os.WriteFile(path, []byte(spec.YAML), 0o600)
		env := map[string]string{"SETTINGS_PATH": path, "INACTIVITY_TIMEOUT_MINUTES": fmt.Sprint(c.Inactive)}
		for k, v := range spec.Env {
			env[k] = v
		}
		g, err := New(Config{AppDir: dir, SecretKey: []byte(c.SecretKey), LocaleDir: loc,
			Getenv: func(k string) string { return env[k] }, Now: func() time.Time { return now }, Handlers: handlers,
			Rates: &auth.RateStore{ConfigDir: dir}})
		if err != nil {
			t.Fatal(err)
		}
		fx.gates[name] = g
	}
	return fx
}

func (fx *fixture) request(pc pyCase) *http.Request {
	caller := fx.c.Callers[pc.Caller]
	url := pc.Prefix + fillRule(pc.Rule)
	if pc.Caller == "german-anon" && pc.Method == "GET" {
		url += "?lang=fr"
	}
	var body string
	ctype := ""
	if pc.Method != "GET" && pc.Method != "HEAD" {
		switch caller.Kind {
		case "json":
			body, ctype = "{}", "application/json"
		case "form":
			body, ctype = "csrf_token="+fx.c.Cookies["_csrf"]+"&a=b", "application/x-www-form-urlencoded"
		case "badform":
			body, ctype = "csrf_token=nope", "application/x-www-form-urlencoded"
		default:
			body, ctype = "raw", "text/plain"
		}
	}
	r := httptest.NewRequest(pc.Method, "http://localhost"+url, strings.NewReader(body))
	r.RemoteAddr = "192.0.2.10:4242"
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	for k, v := range caller.Headers {
		r.Header.Set(k, v)
	}
	if ck, ok := fx.c.Cookies[caller.Session]; ok {
		r.AddCookie(&http.Cookie{Name: "session", Value: flaskcookie.Translate(ck, []byte(fx.c.SecretKey), time.Unix(0, int64(fx.c.Now*1e9)))})
	}
	return r
}

func TestGateMatchesPython(t *testing.T) {
	c, cases := loadCorpus(t)
	c.Cookies["_csrf"] = strings.Repeat("c", 64)
	fx := newFixture(t, c, everywhere(sentinel{}))
	refusedByGo, deferred, deferredRoutes := replay(t, fx, cases)
	t.Logf("%d cases, %d refused by Go, %d behind a rate limit (%d routes)", len(cases), refusedByGo, deferred, len(deferredRoutes))
	if refusedByGo < 3000 {
		t.Fatalf("only %d refusals answered by Go", refusedByGo)
	}
}

func everywhere(h Handler) map[string]Handler {
	out := map[string]Handler{}
	for _, p := range policy.Default().All() {
		out[p.Endpoint] = h
	}
	return out
}

type noting struct{ s *seen }

func (noting) Prepare(*Call) bool    { return true }
func (noting) Limits(*Call) []*Limit { return nil }
func (n noting) Serve(c *Call) Reply {
	n.s.called, n.s.body = true, c.Body
	return Reply{Status: forwarded}
}

func TestAnAddressWithoutAHandlerIsAnErrorForEveryone(t *testing.T) {
	g, _ := unitGate(t, authed, nil)
	var errl bytes.Buffer
	g.errl = log.New(&errl, "", 0)
	delete(g.handlers, "api_otp_status")
	for _, cookie := range []*http.Cookie{nil, signedIn(t)} {
		errl.Reset()
		r := httptest.NewRequest("GET", "/api/auth/otp/status", nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		if g.ServeHTTP(w, r); w.Code != 500 || !strings.Contains(errl.String(), "No handler for GET /api/auth/otp/status") {
			t.Errorf("%d %s: %s", w.Code, w.Body, errl.String())
		}
	}
}

type sentinel struct{}

func (sentinel) Prepare(*Call) bool    { return true }
func (sentinel) Limits(*Call) []*Limit { return nil }
func (sentinel) Decide(*Call) bool     { return true }
func (sentinel) Serve(c *Call) Reply   { return Reply{Status: http.StatusTeapot} }

func TestSettingsNobodyCanUseAnswer503AfterTheSameChecks(t *testing.T) {
	c, all := loadCorpus(t)
	c.Cookies["_csrf"] = strings.Repeat("c", 64)
	fx := newFixture(t, c, everywhere(sentinel{}))
	files, read := 0, 0
	for name, spec := range c.Settings {
		locked := fx.gates[name].settings.Load().Locked
		if (locked != nil) != spec.Fallback {
			t.Errorf("%s: locked %v, recorded as unusable %v", name, locked, spec.Fallback)
		}
		if spec.Fallback {
			files++
		} else if spec.HandOff {
			read++
		}
	}
	var cases []pyCase
	refusedByV1, allowedByV1 := 0, 0
	for _, pc := range all {
		if spec := c.Settings[pc.Settings]; spec.Fallback || spec.HandOff {
			cases = append(cases, pc)
			if pc.Status == forwarded {
				allowedByV1++
			} else {
				refusedByV1++
			}
		}
	}
	refused, _, _ := replay(t, fx, cases)
	t.Logf("%d files nobody can use, %d odd files v1 reads: %d cases, %d refused by v1, %d allowed by v1, %d answered by Go", files, read,
		len(cases), refusedByV1, allowedByV1, refused)
	if files < 7 || read < 3 || refusedByV1 < 800 || allowedByV1 < 800 {
		t.Fatal("the corpus is too small")
	}
}

func replay(t *testing.T, fx *fixture, cases []pyCase) (int, int, map[string]bool) {
	t.Helper()
	c := fx.c
	codec := auth.NewSessionCodec([]byte(c.SecretKey))
	var refusedByGo, deferred, mismatches int
	deferredRoutes := map[string]bool{}
	for _, pc := range cases {
		g := fx.gates[pc.Settings]
		w := httptest.NewRecorder()
		g.ServeHTTP(w, fx.request(pc))
		id := fmt.Sprintf("%s %s %s %s%s", pc.Settings, pc.Caller, pc.Method, pc.Prefix, pc.Rule)
		m, _ := policy.Default().Lookup(pc.Method, fillRule(pc.Rule))
		if m.Policy != nil && c.Settings[pc.Settings].Fallback && !withoutSettings[m.Policy.Endpoint] && pc.Status == forwarded {
			toLogin := m.Policy.Endpoint == "oidc_login" && w.Code == 302 && strings.HasSuffix(w.Header().Get("Location"), "/login?auto=0")
			if w.Code != http.StatusServiceUnavailable && !toLogin {
				t.Errorf("%s: %d for a file nobody can use", id, w.Code)
				mismatches++
			}
			refusedByGo++
			continue
		}
		if w.Code == http.StatusTeapot {
			if pc.Status != forwarded {
				deferred++
				if !hasLimit(m.Policy) {
					t.Errorf("%s: a handler answered, v1 refused with %d", id, pc.Status)
					mismatches++
				}
				deferredRoutes[pc.Method+" "+pc.Rule] = true
			}
			continue
		}
		refusedByGo++
		if pc.Status == forwarded {
			t.Errorf("%s: Go refused with %d, v1 allowed it", id, w.Code)
			mismatches++
			continue
		}
		if w.Code != pc.Status || w.Header().Get("Location") != pc.Location || w.Header().Get("Content-Type") != pc.CType {
			t.Errorf("%s: got %d %q %q want %d %q %q", id, w.Code, w.Header().Get("Location"), w.Header().Get("Content-Type"), pc.Status, pc.Location, pc.CType)
			mismatches++
			continue
		}
		if pc.Method != "HEAD" && w.Body.String() != pc.Body {
			t.Errorf("%s: body\n got %q\nwant %q", id, w.Body.String(), pc.Body)
			mismatches++
		}
		if w.Header().Get("Vary") != pc.Vary {
			t.Errorf("%s: vary %q want %q", id, w.Header().Get("Vary"), pc.Vary)
		}
		compareCookie(t, id, codec, w.Header().Values("Set-Cookie"), pc.SetCookie, c)
		if mismatches > 30 {
			t.Fatal("too many differences")
		}
	}
	return refusedByGo, deferred, deferredRoutes
}

func hasLimit(p *policy.Policy) bool {
	return p != nil && len(p.Limits()) > 0
}

func compareCookie(t *testing.T, id string, codec *auth.SessionCodec, got []string, want []any, c corpus) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Errorf("%s: unexpected Set-Cookie %q", id, got)
		}
		return
	}
	if len(got) != 1 {
		t.Errorf("%s: want one Set-Cookie, got %q", id, got)
		return
	}
	parts := strings.Split(got[0], "; ")
	value := strings.TrimPrefix(parts[0], "session=")
	var attrs []string
	path := ""
	for _, p := range parts[1:] {
		k, v, _ := strings.Cut(p, "=")
		attrs = append(attrs, k)
		if k == "Path" {
			path = v
		}
	}
	if strings.Join(attrs, ";") != want[0].(string) || path != want[1].(string) {
		t.Errorf("%s: cookie attrs %v path %q want %v %v", id, attrs, path, want[0], want[1])
	}
	idx := int(want[2].(float64))
	if idx < 0 {
		if value != "" {
			t.Errorf("%s: cookie should be deleted, got %q", id, value)
		}
		return
	}
	s, err := codec.Decode(value, time.Unix(0, int64(c.Now*1e9)))
	if err != nil {
		t.Errorf("%s: cookie does not decode: %v", id, err)
		return
	}
	b, _ := auth.PyJSON(map[string]any(s))
	if string(b) != c.Bodies[idx] {
		t.Errorf("%s: cookie payload\n got %s\nwant %s", id, b, c.Bodies[idx])
	}
}
