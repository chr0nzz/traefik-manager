package viewtest

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/confirm"
	"github.com/chr0nzz/traefik-manager/internal/flaskcookie"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/localetest"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/ownfile/v1form"
	"github.com/chr0nzz/traefik-manager/internal/policy"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/version/versiontest"
	"github.com/chr0nzz/traefik-manager/internal/viewtest/decided"
)

type Case struct {
	Differs      bool               `json:"differs"`
	Why          string             `json:"why"`
	SentPosts    bool               `json:"sent_posts"`
	Outbound     map[string]outSpec `json:"outbound"`
	Sent         *[]SentSpec        `json:"sent"`
	Setting      string             `json:"setting"`
	Caller       string             `json:"caller"`
	Request      string             `json:"request"`
	Method       string             `json:"method"`
	Path         string             `json:"path"`
	Body         *string            `json:"body"`
	BodyB64      *string            `json:"body_b64"`
	BodyCFG      bool               `json:"body_cfg"`
	Ctype        *string            `json:"ctype"`
	Session      json.RawMessage    `json:"session"`
	Headers      map[string]string  `json:"headers"`
	Status       int                `json:"status"`
	RespCtype    string             `json:"resp_ctype"`
	RespBody     string             `json:"resp_body"`
	Vary         string             `json:"vary"`
	Cookie       json.RawMessage    `json:"cookie"`
	CookieAttrs  *string            `json:"cookie_attrs"`
	Files        map[string]*string `json:"files"`
	Before       map[string]*string `json:"before"`
	Random       [][3]any           `json:"random"`
	Logs         [][2]string        `json:"logs"`
	Tree         []TreeEntry        `json:"tree"`
	CFG          bool               `json:"cfg"`
	Unordered    bool               `json:"unordered"`
	SentAnyOrder bool               `json:"sent_any_order"`
	AfterTree    map[string]string  `json:"after_tree"`
	RetryAfter   string             `json:"retry_after"`
	Clones       map[string]string  `json:"clones"`
	RespHeaders  map[string]string  `json:"resp_headers"`
	Peer         string             `json:"peer"`
	Latin1       bool               `json:"latin1"`
	GitPushes    *[][2]string       `json:"git_pushes"`
}

type TreeEntry struct {
	Path  string  `json:"path"`
	File  *string `json:"file"`
	Bytes *string `json:"bytes"`
	Dir   bool    `json:"dir"`
	Link  *string `json:"link"`
	Mode  int     `json:"mode"`
	Time  int64   `json:"mtime"`
}

func fromLatin1(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		out = append(out, byte(r))
	}
	return out
}

func toLatin1(b []byte) []byte {
	out := make([]rune, len(b))
	for i, c := range b {
		out[i] = rune(c)
	}
	return []byte(string(out))
}

func buildTree(t *testing.T, dir string, entries []TreeEntry) {
	t.Helper()
	for _, e := range entries {
		p := filepath.Join(dir, e.Path)
		os.MkdirAll(filepath.Dir(p), 0o755)
		var err error
		switch {
		case e.Dir:
			err = os.MkdirAll(p, 0o755)
		case e.Link != nil:
			err = os.Symlink(strings.ReplaceAll(*e.Link, "<CFG>", dir), p)
		case e.File != nil:
			err = os.WriteFile(p, []byte(strings.ReplaceAll(*e.File, "<CFG>", dir)), 0o644)
		case e.Bytes != nil:
			err = os.WriteFile(p, fromLatin1(*e.Bytes), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range entries {
		if e.Time != 0 {
			at := time.Unix(0, e.Time)
			os.Chtimes(filepath.Join(dir, e.Path), at, at)
		}
	}
	for i := len(entries) - 1; i >= 0; i-- {
		if e := entries[i]; e.Mode != 0 {
			os.Chmod(filepath.Join(dir, e.Path), os.FileMode(e.Mode))
			t.Cleanup(func() { os.Chmod(filepath.Join(dir, e.Path), 0o755) })
		}
	}
}

func buildClones(t *testing.T, dir string, clones map[string]string) {
	t.Helper()
	for path, stream := range clones {
		p := filepath.Join(dir, path)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"init", "--quiet", "-b", "main"}, {"fast-import", "--quiet"}} {
			cmd := exec.Command("git", args...)
			cmd.Dir = p
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=/nonexistent", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}
			if args[0] == "fast-import" {
				cmd.Stdin = strings.NewReader(stream)
			}
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v %s", args, err, out)
			}
		}
	}
}

func unorderedEqual(t *testing.T, got, want string) bool {
	var a, b []any
	if json.Unmarshal([]byte(got), &a) != nil || json.Unmarshal([]byte(want), &b) != nil || len(a) != len(b) {
		return false
	}
	key := func(l []any) []string {
		out := make([]string, len(l))
		for i, v := range l {
			bs, _ := json.Marshal(v)
			out[i] = string(bs)
		}
		sort.Strings(out)
		return out
	}
	return reflect.DeepEqual(key(a), key(b))
}

type Meta struct {
	Now       float64 `json:"now"`
	SecretKey string  `json:"secret_key"`
	OTPKey    string  `json:"otp_key"`
	Settings  map[string]struct {
		YAML string            `json:"yaml"`
		Env  map[string]string `json:"env"`
	} `json:"settings"`
	Inactivity int                 `json:"inactivity_minutes"`
	Env        map[string]string   `json:"env"`
	NewPW      string              `json:"new_password"`
	DNS        map[string][]string `json:"dns"`
	Trusted    string              `json:"trusted_proxies"`
}

func Load(t *testing.T, path string) (Meta, []Case) {
	t.Helper()
	raw, _, err := decided.Load(path)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	var v struct {
		Meta  Meta   `json:"meta"`
		Cases []Case `json:"cases"`
	}
	if err := json.Unmarshal(versiontest.Ours(raw), &v); err != nil {
		t.Fatal(err)
	}
	for i := range v.Cases {
		if c := &v.Cases[i]; c.Method == "GET" && c.Status == 200 && strings.HasSuffix(c.Path, "/api/settings/ui") {
			c.RespBody = withAccent(t, c.RespBody)
		}
	}
	return v.Meta, v.Cases
}

func LocaleDir(t *testing.T) string {
	t.Helper()
	return localetest.Dir(t)
}

type capture struct{ lines [][2]string }

func (c *capture) logger(level string) *log.Logger {
	return log.New(writer(func(p []byte) (int, error) {
		c.lines = append(c.lines, [2]string{level, strings.TrimSuffix(string(p), "\n")})
		return len(p), nil
	}), "", 0)
}

type writer func([]byte) (int, error)

func (f writer) Write(p []byte) (int, error) { return f(p) }

type ReplayRandom struct {
	t      *testing.T
	values [][3]any
	i      int
}

func (r *ReplayRandom) next(kind string) string {
	if r.i >= len(r.values) {
		r.t.Errorf("random %s asked for, v1 used %d values", kind, len(r.values))
		return ""
	}
	v := r.values[r.i]
	r.i++
	if v[0] != kind {
		r.t.Errorf("random %s asked for, v1 asked for %v", kind, v[0])
	}
	return v[2].(string)
}

func (r *ReplayRandom) TokenURLSafe(n int) string { return r.next("urlsafe") }
func (r *ReplayRandom) TokenHex(n int) string     { return r.next("hex") }
func (r *ReplayRandom) Base32() string            { return r.next("base32") }
func (r *ReplayRandom) Salt() string              { return r.next("salt") }

type harness struct {
	gate   *gate.Gate
	dir    string
	logs   *capture
	random *ReplayRandom
	out    *outFake
	pushed [][2]string
	before map[string]string
}

type Deps struct {
	Settings *settings.Store
	Notify   *notify.Store
	Random   *ReplayRandom
	Lookup   func(string) (string, bool)
	Reach    *reach.Client
	Dir      string
	Now      func() time.Time
	Outbound http.RoundTripper
	Pushed   func(agentID, action string)
}

type missing struct {
	t        *testing.T
	endpoint string
}

func (missing) Prepare(*gate.Call) bool         { return true }
func (missing) Limits(*gate.Call) []*gate.Limit { return nil }
func (m missing) Serve(*gate.Call) gate.Reply {
	m.t.Errorf("%s has no handler", m.endpoint)
	return gate.HTMLError(http.StatusInternalServerError, "Internal Server Error", gate.InternalError)
}

func withStandIns(t *testing.T, handlers map[string]gate.Handler) map[string]gate.Handler {
	out := maps.Clone(handlers)
	for _, p := range policy.Default().All() {
		if out[p.Endpoint] == nil {
			out[p.Endpoint] = missing{t, p.Endpoint}
		}
	}
	return out
}

func newHarness(t *testing.T, m Meta, c Case, loc string, handlers func(Deps) map[string]gate.Handler) *harness {
	t.Helper()
	dir := t.TempDir()
	for name, content := range c.Before {
		if content != nil {
			os.WriteFile(filepath.Join(dir, name), []byte(strings.ReplaceAll(*content, "<TMP>/config", dir)), 0o600)
		}
	}
	env := map[string]string{
		"SETTINGS_PATH":              filepath.Join(dir, "manager.yml"),
		"INACTIVITY_TIMEOUT_MINUTES": fmt.Sprint(m.Inactivity),
		"SECRET_KEY":                 m.SecretKey,
		"OTP_ENCRYPTION_KEY":         m.OTPKey,
		"TRUSTED_PROXIES":            m.Trusted,
	}
	for k, v := range m.Env {
		env[k] = strings.ReplaceAll(strings.ReplaceAll(v, "<TMP>", dir), "<CFG>", dir)
	}
	for k, v := range m.Settings[c.Setting].Env {
		env[k] = strings.ReplaceAll(v, "<CFG>", dir)
	}
	buildTree(t, dir, c.Tree)
	buildClones(t, dir, c.Clones)
	getenv := func(k string) string { return env[k] }
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	now := time.Unix(0, int64(m.Now*1e9))
	clock := func() time.Time { return now }
	logs := &capture{}
	info, warn, errl := logs.logger("INFO"), logs.logger("WARNING"), logs.logger("ERROR")
	cats := i18n.Load(loc)
	secrets := &auth.Secrets{ConfigDir: dir, Getenv: getenv, Logger: errl}
	store := &settings.Store{Path: env["SETTINGS_PATH"], Env: lookup, Secrets: secrets, Catalogs: cats, Info: info, Warn: warn, Error: errl}
	h := &harness{dir: dir, logs: logs, random: &ReplayRandom{t: t, values: c.Random}, out: &outFake{script: c.Outbound}}
	d := Deps{
		Settings: store,
		Notify:   &notify.Store{Path: filepath.Join(dir, "notifications.yml"), Settings: store, Catalogs: cats, Info: info, Warn: warn, Now: clock, Async: func(f func()) { f() }},
		Random:   h.random,
		Lookup:   lookup,
		Reach:    &reach.Client{Getter: h.out, Resolver: fakeDNS(m.DNS)},
		Dir:      dir,
		Now:      clock,
		Outbound: h.out,
		Pushed:   func(agentID, action string) { h.pushed = append(h.pushed, [2]string{agentID, action}) },
	}
	g, err := gate.New(gate.Config{AppDir: dir, SecretKey: []byte(m.SecretKey), Getenv: getenv, LocaleDir: loc,
		Info: info, Warn: warn, Error: errl, Now: clock, Handlers: withStandIns(t, handlers(d)),
		Rates: &auth.RateStore{ConfigDir: dir, Logger: warn, Now: clock}})
	if err != nil {
		t.Fatal(err)
	}
	h.gate = g
	t.Chdir(dir)
	return h
}

type outSpec struct {
	Raise   string            `json:"raise"`
	Status  int               `json:"status"`
	Reason  *string           `json:"reason"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
	Bytes   *string           `json:"bytes"`
}

type SentSpec struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Body    *string           `json:"body"`
	Headers map[string]string `json:"headers"`
	Verify  bool              `json:"verify"`
	Timeout float64           `json:"timeout"`
}

var sentHeaders = []string{"Content-Type", "Authorization", "X-Title", "X-Priority", "X-Tags", "X-Api-Key", "X-Gotify-Key", "Access-Token"}

type outFake struct {
	script map[string]outSpec
	mu     sync.Mutex
	sent   []SentSpec
}

func scriptedError(kind string) error {
	switch kind {
	case "refused":
		return &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	case "timeout":
		return context.DeadlineExceeded
	case "dns":
		return &net.DNSError{Err: "no such host", Name: "x", IsNotFound: true}
	case "reset":
		return &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}
	case "closed":
		return io.EOF
	case "no_route":
		return &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.EHOSTUNREACH)}
	case "network":
		return &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ENETUNREACH)}
	case "read_timeout":
		return headerTimeout{}
	}
	return errors.New(kind)
}

func (g *outFake) Send(ctx context.Context, r *reach.Request) (*reach.Response, error) {
	req, err := r.Prepare()
	if err != nil {
		return nil, err
	}
	sp := SentSpec{Method: req.Method, URL: req.URL.String(), Headers: map[string]string{}, Verify: !r.Insecure,
		Timeout: r.Timeout.Seconds()}
	if r.Body != nil {
		b := string(r.Body)
		sp.Body = &b
	}
	for _, k := range sentHeaders {
		if vs, ok := req.Header[http.CanonicalHeaderKey(k)]; ok && len(vs) > 0 {
			sp.Headers[k] = vs[0]
		}
	}
	g.mu.Lock()
	g.sent = append(g.sent, sp)
	nth := 0
	for _, before := range g.sent {
		if before.Method == sp.Method && before.URL == sp.URL {
			nth++
		}
	}
	g.mu.Unlock()
	key := sp.URL
	for _, k := range []string{sp.Method + " " + sp.URL, fmt.Sprintf("%s %s #%d", sp.Method, sp.URL, nth)} {
		if _, ok := g.script[k]; ok {
			key = k
		}
	}
	if spec, ok := g.script[key]; ok && spec.Raise != "" {
		return nil, scriptedError(spec.Raise)
	}
	resp, err := g.Get(ctx, key)
	if resp != nil {
		resp.URL = sp.URL
	}
	return resp, err
}

func (g *outFake) RoundTrip(r *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	text := string(body)
	sp := SentSpec{Method: r.Method, URL: r.URL.String(), Body: &text, Headers: map[string]string{}, Verify: true, Timeout: 5}
	for _, k := range sentHeaders {
		if v := r.Header.Get(k); v != "" {
			sp.Headers[k] = v
		}
	}
	g.mu.Lock()
	g.sent = append(g.sent, sp)
	g.mu.Unlock()
	spec, ok := g.script[sp.URL]
	if !ok {
		spec.Status = http.StatusOK
	}
	if spec.Raise != "" {
		return nil, scriptedError(spec.Raise)
	}
	h := http.Header{}
	for k, v := range spec.Headers {
		h.Set(k, v)
	}
	return &http.Response{StatusCode: spec.Status, Header: h, Body: io.NopCloser(strings.NewReader(spec.Body)), Request: r}, nil
}

func (g *outFake) Get(ctx context.Context, target string) (*reach.Response, error) {
	sp, ok := g.script[target]
	if !ok {
		return &reach.Response{Status: 404, Reason: "Not Found", URL: target}, nil
	}
	reason := "OK"
	if sp.Reason != nil {
		reason = *sp.Reason
	}
	h := http.Header{}
	for k, v := range sp.Headers {
		h.Set(k, v)
	}
	body := []byte(sp.Body)
	if sp.Bytes != nil {
		body = fromLatin1(*sp.Bytes)
	}
	return &reach.Response{Status: sp.Status, Reason: reason, Location: h.Get("Location"), URL: target, Body: body, Header: h}, nil
}

type headerTimeout struct{}

func (headerTimeout) Error() string   { return "net/http: timeout awaiting response headers" }
func (headerTimeout) Timeout() bool   { return true }
func (headerTimeout) Temporary() bool { return true }

type fakeDNS map[string][]string

func (f fakeDNS) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a}, nil
	}
	ips, ok := f[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	var out []netip.Addr
	for _, ip := range ips {
		out = append(out, netip.MustParseAddr(ip))
	}
	return out, nil
}

func pyCanon(t *testing.T, raw []byte) string {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	b, err := auth.PyJSON(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var uncheckedCurves = regexp.MustCompile(`,"warnings":\["The Traefik version of this server is not known, so it was not checked whether it accepts [^"]*"\]`)

var curveName = regexp.MustCompile(`(?i)mlkem`)

func namesCurve(c Case) bool { return c.Body != nil && curveName.MatchString(*c.Body) }

var SameBody = func(body string, _ time.Time) string { return body }

var CutLogs = regexp.MustCompile(`^(Docker restart failed|Signal file write failed): .*`)

func Run(t *testing.T, path string, handlers func(Deps) map[string]gate.Handler) {
	t.Helper()
	m, cases := Load(t, path)
	RunCases(t, m, cases, handlers, nil)
}

var editReasons bool

var byHand = map[string]bool{
	"an entry point whose name is not text is not used": true,
	"v1 answers 500": true,
	"refused: 409 with the reason for a file nobody can read":                        true,
	"own text with the file and the reason":                                          true,
	"the relative path means another file here: the recording ran in another folder": true,
	"a name that is not text in YAML is text":                                        true,
	"real names instead of template markers":                                         true,
	"the whole entry point is shown, v1 shows its first letter":                      true,
	"refused: a host written as a number, or port 0":                                 true,
	"refused: a port that does not exist, own text":                                  true,
	"agents.yml cannot be read: 409 with the reason, v1 says the agent is not found": true,
	"the log names a proxy that is not trusted, once for each address":               true,
	"the log names the file that cannot be read":                                     true,
	"an address without http:// or https:// is asked and not reachable":              true,
	"a login in an address is hidden":                                                true,
}

func RunEdits(t *testing.T, path string, handlers func(Deps) map[string]gate.Handler) {
	t.Helper()
	editReasons = true
	defer func() { editReasons = false }()
	Run(t, path, handlers)
}

type SamePage func(id string, res *http.Response, body []byte)

func RunCases(t *testing.T, m Meta, cases []Case, handlers func(Deps) map[string]gate.Handler, page func(i int) SamePage) {
	t.Helper()
	loc := LocaleDir(t)
	now := time.Unix(0, int64(m.Now*1e9))
	codec := auth.NewSessionCodec([]byte(m.SecretKey))
	for i, c := range cases {
		id := fmt.Sprintf("%d %s/%s/%s", i, c.Setting, c.Caller, c.Request)
		h := newHarness(t, m, c, loc, handlers)
		var body io.Reader = http.NoBody
		if c.Body != nil {
			text := *c.Body
			if c.BodyCFG {
				text = strings.NewReplacer("%3CCFG%3E", url.QueryEscape(h.dir), "<CFG>", h.dir).Replace(text)
			}
			body = strings.NewReader(text)
		}
		if c.BodyB64 != nil {
			raw, err := base64.StdEncoding.DecodeString(*c.BodyB64)
			if err != nil {
				t.Fatal(err)
			}
			body = bytes.NewReader(raw)
		}
		r := httptest.NewRequest(c.Method, "http://localhost"+c.Path, body)
		r.RemoteAddr = "127.0.0.1:4242"
		if c.Peer != "" {
			r.RemoteAddr = net.JoinHostPort(c.Peer, "4242")
		}
		if c.Ctype != nil {
			r.Header.Set("Content-Type", *c.Ctype)
		}
		for k, v := range c.Headers {
			r.Header.Set(k, v)
			if k == "Host" {
				r.Host = v
			}
		}
		if string(c.Session) != "null" {
			var sess auth.Session
			dec := json.NewDecoder(bytes.NewReader(c.Session))
			dec.UseNumber()
			dec.Decode(&sess)
			if sess.Str("auth_method") == "oidc" {
				sess[confirm.SignedInAgain] = true
			}
			ck, err := codec.Encode(flaskcookie.Plain(sess), now)
			if err != nil {
				t.Fatal(err)
			}
			r.AddCookie(&http.Cookie{Name: "session", Value: ck})
		}
		w := httptest.NewRecorder()
		h.before = Snapshot(h.dir)
		h.gate.ServeHTTP(w, r)
		if reported(h, w, c, m) {
			continue
		}
		isLocked := locked(h.dir)
		if isLocked {
			c.Logs, h.logs.lines = withoutLoadLines(c.Logs), withoutLoadLines(h.logs.lines)
		}
		if isLocked && w.Code == http.StatusServiceUnavailable {
			checkLocked(t, id, h.dir, w, c)
			continue
		}
		if c.Differs {
			logsOnly := aboutLogs(c.Why) && !reflect.DeepEqual(nonNil(h.logs.lines), nonNil(c.Logs))
			if sameOutcome(h, w, c, m) && !logsOnly {
				t.Errorf("%s: listed as different from v1, but the answer and the files are the same", id)
			}
			checkWhy(t, id, strings.ReplaceAll(w.Body.String(), h.dir, "<CFG>"), w.Code, c)
			if w.Code >= 400 && c.Status < 400 {
				checkUntouched(t, id, h, w.Code, c)
			}
			if editReasons && c.Why != "" && !byHand[c.Why] && !strings.HasPrefix(c.Why, listReasons) {
				got, want, before := outcomes(h, w, c)
				if why := whyEditDiffers(got, want, before, editedBy(c)); why != c.Why {
					t.Errorf("%s: differs by %q, listed %q", id, why, c.Why)
				}
			}
			continue
		}
		res := w.Result()
		got, _ := io.ReadAll(res.Body)
		if c.Latin1 {
			got = toLatin1(got)
		}
		if c.CFG {
			right := res.Header.Get("Content-Length") == strconv.Itoa(len(got))
			got = []byte(strings.ReplaceAll(string(got), h.dir, "<CFG>"))
			if right {
				res.Header.Set("Content-Length", strconv.Itoa(len(got)))
			}
			for i := range h.logs.lines {
				h.logs.lines[i][1] = strings.ReplaceAll(h.logs.lines[i][1], h.dir, "<CFG>")
			}
			for i := range c.Logs {
				c.Logs[i][1] = strings.ReplaceAll(c.Logs[i][1], "<TMP>/config", "<CFG>")
			}
		}
		if namesCurve(c) {
			got = uncheckedCurves.ReplaceAll(got, nil)
		}
		got = []byte(SameBody(string(got), time.Unix(int64(m.Now), 0).UTC()))
		sameBody := string(got) == c.RespBody || (c.Unordered && unorderedEqual(t, string(got), c.RespBody))
		if same := pageCheck(page, i); same != nil {
			if res.StatusCode != c.Status || res.Header.Get("Content-Type") != c.RespCtype {
				t.Errorf("%s: %d %s, want %d %s", id, res.StatusCode, res.Header.Get("Content-Type"), c.Status, c.RespCtype)
				continue
			}
			same(id, res, got)
		} else if res.StatusCode != c.Status || res.Header.Get("Content-Type") != c.RespCtype || !sameBody {
			t.Errorf("%s:\n got %d %s %s\nwant %d %s %s", id, res.StatusCode, res.Header.Get("Content-Type"), got, c.Status, c.RespCtype, c.RespBody)
		}
		if v := strings.Join(res.Header.Values("Vary"), ", "); v != c.Vary {
			t.Errorf("%s: vary %q, want %q", id, v, c.Vary)
		}
		if c.RespHeaders != nil {
			checkHeaders(t, id, res.Header, c.RespHeaders)
		}
		checkCookie(t, id, res, c, codec, now)
		checkFiles(t, id, h.dir, c, m)
		if c.AfterTree != nil {
			checkTree(t, id, h, c.AfterTree, m)
		}
		for i := range h.logs.lines {
			h.logs.lines[i][1] = CutLogs.ReplaceAllString(h.logs.lines[i][1], "$1")
		}
		if got := res.Header.Get("Retry-After"); got != c.RetryAfter {
			t.Errorf("%s: Retry-After %q, want %q", id, got, c.RetryAfter)
		}
		if res.StatusCode != c.Status || !sameBody || !reflect.DeepEqual(nonNil(h.logs.lines), nonNil(c.Logs)) {
			noteFailure(h, w, c)
		}
		if !reflect.DeepEqual(nonNil(h.logs.lines), nonNil(c.Logs)) {
			t.Errorf("%s: logs\n got %q\nwant %q", id, h.logs.lines, c.Logs)
		}
		if c.Sent != nil {
			sent := h.out.sent
			if sent == nil {
				sent = []SentSpec{}
			}
			want := *c.Sent
			if c.SentPosts {
				sent, want = onlyPosts(sent), onlyPosts(want)
			}
			if c.SentAnyOrder {
				sent, want = sortedSent(sent), sortedSent(want)
			}
			if !reflect.DeepEqual(sent, want) {
				t.Errorf("%s: sent\n got %+v\nwant %+v", id, sent, want)
			}
		}
		if c.GitPushes != nil && fmt.Sprint(h.pushed) != fmt.Sprint(*c.GitPushes) {
			t.Errorf("%s: git pushes %v, v1 asks for %v", id, h.pushed, *c.GitPushes)
		}
		if h.random.i != len(c.Random) {
			t.Errorf("%s: used %d random values, v1 used %d", id, h.random.i, len(c.Random))
		}
	}
}

const (
	listReasons = "in the list: "
	saysWhy     = "v1 answers 500, Go says why"
)

func aboutLogs(why string) bool {
	return strings.HasPrefix(why, "the warning") || strings.HasPrefix(why, "the log ")
}

func checkWhy(t *testing.T, id, body string, status int, c Case) {
	t.Helper()
	if strings.Contains(body, `"code":"`+gate.CodeTryAgain+`"`) {
		t.Errorf("%s: refused without a reason", id)
	}
	if strings.Contains(body, `"code":"agent_unreachable"`) && status != http.StatusBadGateway {
		t.Errorf("%s: an agent that is not reachable answers %d", id, status)
	}
	if c.Why == saysWhy && (status < 400 || status == http.StatusInternalServerError) && !strings.Contains(body, `"ok":false`) {
		t.Errorf("%s: %d is no refusal", id, status)
	}
	if c.Why == "" {
		return
	}
	if c.Status < 400 && status >= 400 && !strings.HasPrefix(c.Why, "refused: ") {
		t.Errorf("%s: v1 answers %d, Go refuses with %d, and the reason does not say so: %s", id, c.Status, status, c.Why)
	}
	if status == http.StatusInternalServerError && c.Status != http.StatusInternalServerError {
		t.Errorf("%s: 500", id)
	}
	if want, ok := strings.CutPrefix(c.Why, listReasons); ok {
		if got := WhyListDiffers(body, c.RespBody); got != want {
			t.Errorf("%s: differs by %q, listed %q\n got %.300s\nwant %.300s", id, got, want, body, c.RespBody)
		}
	}
}

func checkUntouched(t *testing.T, id string, h *harness, status int, c Case) {
	t.Helper()
	for name, text := range configFiles(Snapshot(h.dir)) {
		if configFiles(h.before)[name] != text {
			t.Errorf("%s: refused, but %s changed", id, name)
		}
	}
	if posts := onlyPosts(h.out.sent); len(posts) > 0 && status < http.StatusInternalServerError {
		t.Errorf("%s: refused, but something was sent: %+v", id, posts)
	}
	if want := c.Before["manager.yml"]; want != nil {
		if now, err := os.ReadFile(filepath.Join(h.dir, "manager.yml")); err != nil || string(now) != strings.ReplaceAll(*want, "<TMP>/config", h.dir) {
			t.Errorf("%s: refused, but manager.yml changed: %v", id, err)
		}
	}
}

func noteFailure(h *harness, w *httptest.ResponseRecorder, c Case) {
	out := os.Getenv("TM_VIEWS_FAILED")
	if out == "" {
		return
	}
	if f, err := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		body := strings.ReplaceAll(w.Body.String(), h.dir, "<CFG>")
		line, _ := json.Marshal(map[string]any{"key": []string{c.Setting, c.Caller, c.Request, c.Path}, "got": w.Code, "body": body,
			"want": c.Status, "wantBody": c.RespBody, "list": WhyListDiffers(body, c.RespBody), "logs": h.logs.lines, "wantLogs": c.Logs})
		f.Write(append(line, '\n'))
		f.Close()
	}
}

func locked(dir string) bool {
	blob, missing, err := settings.ReadFile(filepath.Join(dir, "manager.yml"))
	if missing || err != nil {
		return err != nil
	}
	data, err := settings.Document(blob)
	return err != nil || settings.Problem(data) != nil
}

func withoutLoadLines(lines [][2]string) [][2]string {
	var out [][2]string
	for _, l := range lines {
		if !strings.Contains(l[1], "keeping the existing configuration locked") && !strings.Contains(l[1], "Agent migration from manager.yml failed") &&
			!strings.Contains(l[1], "Could not load manager.yml, using defaults") && !strings.Contains(l[1], "/manager.yml: ") {
			out = append(out, l)
		}
	}
	return out
}

func checkLocked(t *testing.T, id, dir string, w *httptest.ResponseRecorder, c Case) {
	t.Helper()
	if c.Status == http.StatusUnauthorized || c.Status == http.StatusForbidden || c.Status == http.StatusFound {
		t.Errorf("%s: 503 where v1 refuses the caller with %d", id, c.Status)
	}
	body, named := w.Body.String(), !strings.Contains(c.Path, "/setup")
	if strings.Contains(body, "manager.yml") != named || !named && strings.Contains(body, "line ") || strings.Contains(body, dir) {
		t.Errorf("%s: the reason is missing or shows a folder: %s", id, w.Body)
	}
	if want := c.Before["manager.yml"]; want != nil {
		if now, err := os.ReadFile(filepath.Join(dir, "manager.yml")); err != nil || string(now) != strings.ReplaceAll(*want, "<TMP>/config", dir) {
			t.Errorf("%s: manager.yml changed: %q %v", id, now, err)
		}
	}
}

func pageCheck(page func(int) SamePage, i int) SamePage {
	if page == nil {
		return nil
	}
	return page(i)
}

var otherChecks = map[string]bool{"Service-Worker-Allowed": true, "Set-Cookie": true, "Vary": true, "Date": true, "Content-Type": true}

func CheckPolicy(t *testing.T, id string, got http.Header) {
	t.Helper()
	if want := map[bool]string{true: gate.ContentPolicy}[gate.ShownAsPage(got)]; got.Get(gate.PolicyHeader) != want {
		t.Errorf("%s: %s with the policy %q, want %q", id, got.Get("Content-Type"), got.Get(gate.PolicyHeader), want)
	}
}

func checkHeaders(t *testing.T, id string, got http.Header, want map[string]string) {
	t.Helper()
	left := got.Clone()
	if want[gate.PolicyHeader] == "" {
		CheckPolicy(t, id, got)
		left.Del(gate.PolicyHeader)
	}
	for k, w := range want {
		g := got.Get(k)
		left.Del(k)
		prefix, open := strings.CutSuffix(w, "*")
		if g != w && !(open && g != "" && strings.HasPrefix(g, prefix)) {
			t.Errorf("%s: header %s %q, want %q", id, k, g, w)
		}
	}
	for k := range left {
		if !otherChecks[k] {
			t.Errorf("%s: header %s %q, v1 sends none", id, k, left.Get(k))
		}
	}
}

func sortedSent(l []SentSpec) []SentSpec {
	out := append([]SentSpec{}, l...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].URL < out[j].URL })
	return out
}

func sameOutcome(h *harness, w *httptest.ResponseRecorder, c Case, m Meta) bool {
	if w.Code != c.Status || strings.ReplaceAll(w.Body.String(), h.dir, "<CFG>") != c.RespBody || c.AfterTree != nil && !sameTree(Snapshot(h.dir), c.AfterTree, h.before) || !sameSession(w, c, m) {
		return false
	}
	if c.Sent != nil && !reflect.DeepEqual(onlyPosts(h.out.sent), onlyPosts(*c.Sent)) {
		return false
	}
	if !sameCounters(h.dir, c) {
		return false
	}
	want := c.Before["manager.yml"]
	if now, changed := c.Files["manager.yml"]; changed {
		want = now
	}
	b, err := os.ReadFile(filepath.Join(h.dir, "manager.yml"))
	if err != nil || want == nil {
		return (err != nil) == (want == nil)
	}
	return v1form.Same(strings.ReplaceAll(string(b), h.dir, "<TMP>/config"), *want)
}

func sameCounters(dir string, c Case) bool {
	const name = ".rate_limits.json"
	want, changed := c.Files[name]
	if !changed {
		want = c.Before[name]
	}
	var now *string
	if b, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
		text := string(b)
		now = &text
	}
	return equalFile(name, now, want)
}

func onlyPosts(l []SentSpec) []SentSpec {
	out := []SentSpec{}
	for _, s := range l {
		if s.Method != http.MethodGet {
			out = append(out, s)
		}
	}
	return out
}

const (
	decryptNoise = "Failed to decrypt a stored secret"
	convertNoise = "Kept the old "
	moveNoise    = "Migrated "
)

func nonNil(l [][2]string) [][2]string {
	out := [][2]string{}
	for _, e := range l {
		if !strings.HasPrefix(e[1], decryptNoise) && !strings.HasPrefix(e[1], convertNoise) && !strings.HasPrefix(e[1], moveNoise) {
			out = append(out, e)
		}
	}
	return out
}

func checkCookie(t *testing.T, id string, res *http.Response, c Case, codec *auth.SessionCodec, now time.Time) {
	t.Helper()
	sc := res.Header.Values("Set-Cookie")
	if c.CookieAttrs == nil {
		if len(sc) > 0 {
			t.Errorf("%s: set-cookie %q, v1 sets none", id, sc)
		}
		return
	}
	if len(sc) != 1 {
		t.Errorf("%s: set-cookie %q, want one", id, sc)
		return
	}
	value, attrs, _ := strings.Cut(sc[0], ";")
	if strings.TrimSpace(attrs) != *c.CookieAttrs {
		t.Errorf("%s: cookie attrs %q, want %q", id, strings.TrimSpace(attrs), *c.CookieAttrs)
	}
	_, val, _ := strings.Cut(value, "=")
	var gotPayload string
	if val == "" {
		gotPayload = "{}"
	} else {
		s, err := codec.Decode(val, now)
		if err != nil {
			t.Errorf("%s: cookie: %v", id, err)
			return
		}
		delete(s, confirm.SignedInAgain)
		delete(s, confirm.SignInAgainStarted)
		b, _ := auth.PyJSON(map[string]any(s))
		gotPayload = string(b)
	}
	if want := plainSession(t, c.Cookie); gotPayload != want {
		t.Errorf("%s: session\n got %s\nwant %s", id, gotPayload, want)
	}
}

func plainSession(t *testing.T, raw []byte) string {
	t.Helper()
	var s auth.Session
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&s); err != nil {
		t.Fatal(err)
	}
	b, err := auth.PyJSON(flaskcookie.Plain(s))
	if err != nil {
		t.Fatal(err)
	}
	return pyCanon(t, b)
}

var (
	tokenRe  = regexp.MustCompile(`gAAAAA[A-Za-z0-9_\-=]+`)
	bcryptRe = regexp.MustCompile(`\$2[aby]\$12\$[./A-Za-z0-9]{53}`)
)

var hashNames sync.Map

func normalize(t *testing.T, text string, m Meta) string {
	f, err := auth.NewFernet(m.OTPKey)
	if err != nil {
		t.Fatal(err)
	}
	text = tokenRe.ReplaceAllStringFunc(text, func(tok string) string {
		p, err := f.Decrypt(tok)
		if err != nil {
			return "<undecryptable>"
		}
		return "<enc:" + url.QueryEscape(string(p)) + ">"
	})
	return bcryptRe.ReplaceAllStringFunc(text, func(h string) string {
		id := m.NewPW + "\x00" + h
		name, known := hashNames.Load(id)
		if !known {
			name = "<bcrypt:other>"
			if auth.CheckPassword(m.NewPW, h) {
				name = "<bcrypt:new>"
			}
			hashNames.Store(id, name)
		}
		return name.(string)
	})
}

func checkFiles(t *testing.T, id, dir string, c Case, m Meta) {
	t.Helper()
	for _, name := range []string{"manager.yml", "notifications.yml", ".rate_limits.json"} {
		before := c.Before[name]
		b, err := os.ReadFile(filepath.Join(dir, name))
		var now *string
		if err == nil {
			s := strings.ReplaceAll(string(b), dir, "<TMP>/config")
			now = &s
		}
		want, changed := c.Files[name]
		if !changed {
			want = before
		}
		if name == "manager.yml" && now != nil && want != nil {
			a, b := normalize(t, *now, m), normalize(t, *want, m)
			now, want = &a, &b
		}
		if !equalFile(name, now, want) {
			t.Errorf("%s: %s\n got %v\nwant %v", id, name, show(now), v1form.JSON(show(want)))
		}
	}
	checkBackup(t, id, dir, c.Before["manager.yml"])
}

func checkBackup(t *testing.T, id, dir string, before *string) {
	t.Helper()
	path := filepath.Join(dir, "manager.yml")
	now, _ := os.ReadFile(path)
	old := ""
	if before != nil {
		old = strings.ReplaceAll(*before, "<TMP>/config", dir)
	}
	want := old != "" && !json.Valid([]byte(old)) && json.Valid(now)
	if data, err := settings.Document([]byte(old)); err != nil || len(data) == 0 {
		want = false
	}
	kept, err := os.ReadFile(path + ".before-json")
	if (err == nil) != want || want && string(kept) != old && !strings.Contains(string(kept), "gAAAAA") {
		t.Errorf("%s: a copy of the old manager.yml: %v, want %v, %.200s", id, err == nil, want, kept)
	}
	if st, err := os.Stat(path + ".before-json"); err == nil && st.Mode().Perm()&0o177 != 0 {
		t.Errorf("%s: the copy of manager.yml has mode %o", id, st.Mode().Perm())
	}
}

func show(s *string) string {
	if s == nil {
		return "<missing>"
	}
	return *s
}

var OwnCounters *regexp.Regexp

func onlyV1Counters(m map[string]any) map[string]any {
	for k := range m {
		if OwnCounters != nil && OwnCounters.MatchString(k) {
			delete(m, k)
		}
	}
	return m
}

func equalFile(name string, a, b *string) bool {
	if name == ".rate_limits.json" && OwnCounters != nil {
		none := "{}"
		if a == nil {
			a = &none
		}
		if b == nil {
			b = &none
		}
	}
	if a == nil || b == nil {
		return a == b
	}
	if name == ".rate_limits.json" {
		var x, y map[string]any
		json.Unmarshal([]byte(*a), &x)
		json.Unmarshal([]byte(*b), &y)
		return reflect.DeepEqual(onlyV1Counters(x), onlyV1Counters(y))
	}
	return v1form.SameFile(name, *a, *b)
}

var treeSkip = map[string]bool{".secret_key": true, ".otp_key": true, "notifications.yml": true, ".rate_limits.json": true, "manager.yml": true, "manager.yml.before-json": true}

func Snapshot(dir string) map[string]string {
	out := map[string]string{}
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || p == dir {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		top := !strings.Contains(rel, "/")
		if rel == ".locks" || (d.IsDir() && d.Name() == ".git") {
			return filepath.SkipDir
		}
		st, lerr := os.Lstat(p)
		if lerr != nil {
			return nil
		}
		switch {
		case st.Mode()&os.ModeSymlink != 0:
			target, _ := os.Readlink(p)
			out[rel] = "link:" + strings.ReplaceAll(target, dir, "<CFG>")
		case st.IsDir():
			out[rel+"/"] = fmt.Sprintf("dir:%o", st.Mode().Perm())
		case (top && treeSkip[rel]) || strings.HasSuffix(rel, ".lock"):
		case !st.Mode().IsRegular():
			out[rel] = "special"
		default:
			b, rerr := os.ReadFile(p)
			text := "<unreadable>"
			if rerr == nil {
				text = strings.ToValidUTF8(string(b), "\uFFFD")
			}
			out[rel] = fmt.Sprintf("%o:", st.Mode().Perm()) + strings.ReplaceAll(text, dir, "<CFG>")
		}
		return nil
	})
	return out
}

func sameTree(got, want, before map[string]string) bool {
	return reflect.DeepEqual(got, v1form.Tree(got, want, before))
}

func checkTree(t *testing.T, id string, h *harness, want map[string]string, m Meta) {
	t.Helper()
	got := Snapshot(h.dir)
	want = v1form.Tree(got, want, h.before)
	keys := map[string]bool{}
	for k := range got {
		keys[k] = true
	}
	for k := range want {
		keys[k] = true
	}
	var names []string
	for k := range keys {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		g, gok := got[k]
		w, wok := want[k]
		if k == "agents.yml" {
			if normalize(t, g, m) != normalize(t, w, m) {
				w = v1form.JSON(w)
			}
			g, w = normalize(t, g, m), normalize(t, w, m)
		}
		if gok != wok || !v1form.SameFile(k, g, w) {
			t.Errorf("%s: tree %s\n got %q (%v)\nwant %q (%v)", id, k, g, gok, w, wok)
		}
	}
}
