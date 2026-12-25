package crowdsec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type call struct{ method, path, auth, key, body string }

type lapi struct {
	*httptest.Server
	mu    sync.Mutex
	calls []call
	next  func(w http.ResponseWriter, r *http.Request, n int)
}

func newLAPI(t *testing.T, next func(w http.ResponseWriter, r *http.Request, n int)) *lapi {
	t.Helper()
	l := &lapi{next: next}
	l.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		l.mu.Lock()
		l.calls = append(l.calls, call{r.Method, r.URL.RequestURI(), r.Header.Get("Authorization"), r.Header.Get("X-Api-Key"), string(b)})
		n := len(l.calls)
		f := l.next
		l.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		f(w, r, n)
	}))
	t.Cleanup(l.Close)
	return l
}

func (l *lapi) set(f func(http.ResponseWriter, *http.Request, int)) {
	l.mu.Lock()
	l.next = f
	l.mu.Unlock()
}

func (l *lapi) seen() []call {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]call(nil), l.calls...)
}

func say(text string) func(http.ResponseWriter, *http.Request, int) {
	return func(w http.ResponseWriter, r *http.Request, _ int) { io.WriteString(w, text) }
}

func login(w http.ResponseWriter, r *http.Request, token string) bool {
	if r.URL.Path != "/v1/watchers/login" {
		return false
	}
	fmt.Fprintf(w, `{"token": %q, "expire": %q}`, token, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	return true
}

type rig struct {
	*Client
	dir  string
	logs *bytes.Buffer
}

func newRig(t *testing.T) *rig {
	dir := t.TempDir()
	return &rig{Client: &Client{Reach: reach.Default(), Store: Files{Dir: dir}}, dir: dir, logs: &bytes.Buffer{}}
}

func (r *rig) ask(cfg Config) *Query {
	if cfg.Connect == 0 {
		cfg.Connect, cfg.Read = 2*time.Second, 2*time.Second
	}
	l := log.New(r.logs, "", 0)
	return r.Query(context.Background(), cfg, l, l)
}

func ids(rows []any) string {
	var out []string
	for _, d := range rows {
		out = append(out, fmt.Sprint(get(d, "id")))
	}
	return strings.Join(out, ",")
}

const three = `{"new": [{"id": 1, "value": "192.0.2.1"}, {"id": 2, "value": "192.0.2.2"}, {"id": 3, "value": "192.0.2.3"}], "deleted": null}`

func TestTokenStaysWithItsAddressAndCredentials(t *testing.T) {
	answer := func(name string) func(http.ResponseWriter, *http.Request, int) {
		return func(w http.ResponseWriter, r *http.Request, _ int) {
			if !login(w, r, "token-"+name) {
				io.WriteString(w, `{}`)
			}
		}
	}
	one, two := newLAPI(t, answer("one")), newLAPI(t, answer("two"))
	base := Config{URL: one.URL, MachineID: "tm", Password: "pw"}
	r := newRig(t)
	r.ask(base).Write("DELETE", "/v1/decisions/1", nil)
	r.ask(base).Write("DELETE", "/v1/decisions/2", nil)
	slash := base
	slash.URL += "/"
	r.ask(slash).Write("DELETE", "/v1/decisions/3", nil)
	if n := len(one.seen()); n != 4 {
		t.Fatalf("%d requests for one login and three writes", n)
	}
	moved := base
	moved.URL = two.URL
	r.ask(moved).Write("DELETE", "/v1/decisions/1", nil)
	for i, c := range two.seen() {
		if strings.Contains(c.auth, "token-one") {
			t.Fatalf("request %d took the first address's token along: %+v", i, c)
		}
	}
	for name, change := range map[string]func(*Config){
		"machine": func(c *Config) { c.MachineID = "other" }, "password": func(c *Config) { c.Password = "new" },
		"certificate": func(c *Config) { c.Files.Cert, c.Files.Key = "/c", "/k" }, "client key": func(c *Config) { c.Files.Key = "/k2" },
		"CA": func(c *Config) { c.Files.CA = "/ca" },
	} {
		r := newRig(t)
		r.ask(base).Write("DELETE", "/v1/decisions/1", nil)
		before := len(one.seen())
		cfg := base
		change(&cfg)
		q := &Query{Client: r.Client, Config: cfg, ctx: context.Background(), info: orDiscard(nil), warn: orDiscard(nil)}
		q.Connect, q.Read = 2*time.Second, 2*time.Second
		q.Write("DELETE", "/v1/decisions/1", nil)
		if calls := one.seen()[before:]; len(calls) != 2 || calls[0].path != "/v1/watchers/login" {
			t.Errorf("%s changed: %+v", name, calls)
		}
	}
}

func TestChangedCredentialsDropBothCaches(t *testing.T) {
	l := newLAPI(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		if !login(w, r, "t") {
			io.WriteString(w, `[]`)
		}
	})
	base := Config{URL: l.URL, Key: "k", MachineID: "tm", Password: "pw"}
	for name, change := range map[string]func(*Config){
		"address": func(c *Config) { c.URL += "/x" }, "key": func(c *Config) { c.Key = "k2" }, "password": func(c *Config) { c.Password = "p2" },
		"client key": func(c *Config) { c.Files.Key = "/k" },
	} {
		r := newRig(t)
		r.ask(base)
		for _, name := range []string{DecisionsName, AlertsName} {
			os.WriteFile(filepath.Join(r.dir, name), []byte("{}"), 0o600)
		}
		r.ask(base)
		if len(names(t, r.dir, ".json")) != 2 {
			t.Fatal("dropped without a change")
		}
		cfg := base
		change(&cfg)
		r.ask(cfg)
		if left := names(t, r.dir, ".json"); len(left) != 0 {
			t.Errorf("%s changed, still there: %v", name, left)
		}
	}
}

func names(t *testing.T, dir, suffix string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), suffix) {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestRefusedTokenLogsInOnce(t *testing.T) {
	for name, good := range map[string]bool{"second token works": true, "always refused": false} {
		logins := 0
		l := newLAPI(t, func(w http.ResponseWriter, r *http.Request, _ int) {
			if r.URL.Path == "/v1/watchers/login" {
				logins++
			}
			if login(w, r, fmt.Sprintf("t%d", logins)) {
				return
			}
			if !good || r.Header.Get("Authorization") != "Bearer t2" {
				w.WriteHeader(401)
				return
			}
			io.WriteString(w, `[{"id": 4}]`)
		})
		cfg := Config{URL: l.URL, MachineID: "tm", Password: "pw", AlertLimit: 5}
		r := newRig(t)
		if ok := r.ask(cfg).Write("POST", "/v1/alerts", []byte("[]")); ok != good || logins != 2 || len(l.seen()) != 4 {
			t.Errorf("%s: write %v, %d logins, %d requests", name, ok, logins, len(l.seen()))
		}
		r, logins = newRig(t), 0
		rows, _, err := r.ask(cfg).Alerts(false)
		if (err == nil) != good || logins != 2 || (good && ids(rows) != "4") {
			t.Errorf("%s: alerts %v %v, %d logins", name, ids(rows), err, logins)
		}
	}
}

func TestTokenIsRenewedBeforeItExpires(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	for name, c := range map[string]struct {
		expire string
		later  time.Duration
		logins int
	}{
		"fresh": {now.Add(time.Hour).UTC().Format(time.RFC3339), 57 * time.Minute, 1}, "2 minutes left": {now.Add(time.Hour).UTC().Format(time.RFC3339), 58 * time.Minute, 2},
		"expired": {now.Add(-time.Hour).UTC().Format(time.RFC3339), 0, 2}, "no date": {"soon", 57 * time.Minute, 1}, "no date, later": {"soon", 58 * time.Minute, 2},
	} {
		logins := 0
		l := newLAPI(t, func(w http.ResponseWriter, r *http.Request, _ int) {
			if r.URL.Path == "/v1/watchers/login" {
				logins++
				fmt.Fprintf(w, `{"token": "t", "expire": %q}`, c.expire)
				return
			}
			io.WriteString(w, `{}`)
		})
		r := newRig(t)
		at := now
		r.Now = func() time.Time { return at }
		cfg := Config{URL: l.URL, MachineID: "tm", Password: "pw"}
		r.ask(cfg).Write("DELETE", "/v1/decisions/1", nil)
		at = now.Add(c.later)
		r.ask(cfg).Write("DELETE", "/v1/decisions/1", nil)
		if logins != c.logins {
			t.Errorf("%s: %d logins, want %d", name, logins, c.logins)
		}
	}
}

type capturing struct{ sent []*reach.Request }

func (c *capturing) Get(context.Context, string) (*reach.Response, error) { return nil, os.ErrClosed }
func (c *capturing) Send(_ context.Context, r *reach.Request) (*reach.Response, error) {
	c.sent = append(c.sent, r)
	return &reach.Response{Status: 200, Body: []byte(`{"token": "t"}`)}, nil
}

func TestCertificateGoesWithEveryRequest(t *testing.T) {
	for _, c := range []struct{ have, want reach.TLSFiles }{
		{reach.TLSFiles{Cert: "/c", Key: "/k", CA: "/ca"}, reach.TLSFiles{Cert: "/c", Key: "/k", CA: "/ca"}},
		{reach.TLSFiles{Cert: "/c", CA: "/ca"}, reach.TLSFiles{CA: "/ca"}}, {reach.TLSFiles{Key: "/k"}, reach.TLSFiles{}},
	} {
		out := &capturing{}
		r := newRig(t)
		r.Reach = &reach.Client{Getter: out}
		q := r.ask(Config{URL: "https://cs:8080/", Key: "k", MachineID: "tm", Password: "pw", Files: c.have, Connect: 3 * time.Second, Read: 4 * time.Second})
		q.Decisions(false)
		q.Alerts(false)
		q.Write("POST", "/v1/alerts", []byte("[]"))
		if len(out.sent) != 4 {
			t.Fatalf("%d requests", len(out.sent))
		}
		for _, s := range out.sent {
			if s.Files != c.want || s.Connect != 3*time.Second || s.Timeout != 4*time.Second || !s.Open || s.Insecure {
				t.Errorf("%s: %+v", s.URL, s)
			}
		}
	}
}

func TestOddCacheFilesAreNotUsed(t *testing.T) {
	f := Files{Dir: t.TempDir()}
	write := func(item string) *Doc {
		os.WriteFile(filepath.Join(f.Dir, DecisionsName), []byte(`{"fp": "p", "synced": 1, "items": {"1": `+item+`}}`), 0o600)
		return f.Read(DecisionsName)
	}
	if write(`{"id": 1}`) == nil {
		t.Fatal("a normal file is not read")
	}
	rows := (&Doc{Items: write(`{"id": 1}`).Items}).rows(time.Now())
	if d := write(`5`); d == nil || len(d.rows(time.Now())) != 0 || len(rows) != 1 {
		t.Error("a row that is not an object is served")
	}
	for name, item := range map[string]string{"lone surrogate": `"\ud800"`, "too deep": strings.Repeat("[", 600) + strings.Repeat("]", 600), "NaN": "NaN"} {
		if write(item) != nil {
			t.Errorf("%s: read", name)
		}
	}
}

func TestSecretsGoNowhereElse(t *testing.T) {
	other := newLAPI(t, say(`{}`))
	redirect := func(w http.ResponseWriter, r *http.Request, _ int) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}
	l := newLAPI(t, redirect)
	target := strings.Replace(l.URL, "http://", "http://urluser:urlpass@", 1)
	for _, cfg := range []Config{{URL: target, Key: "SECRETKEY"}, {URL: target, MachineID: "tm", Password: "SECRETPW"}} {
		r := newRig(t)
		_, _, err1 := r.ask(cfg).Decisions(false)
		_, _, err2 := r.ask(cfg).Alerts(false)
		r.ask(cfg).Write("POST", "/v1/alerts", []byte(`[]`))
		cfg.URL = "http://urluser:urlpass@127.0.0.1:1"
		_, _, err3 := r.ask(cfg).Alerts(false)
		text := r.logs.String() + fmt.Sprint(err1, err2, err3)
		l.set(func(w http.ResponseWriter, _ *http.Request, _ int) { w.WriteHeader(403) })
		cfg.URL = target
		_, _, err4 := r.ask(cfg).Decisions(false)
		_, _, err5 := r.ask(cfg).Alerts(false)
		text += r.logs.String() + fmt.Sprint(err4, err5)
		if !strings.Contains(text, "for url: http://***@127.0.0.1") {
			t.Errorf("the address is not in the log: %s", text)
		}
		l.set(redirect)
		for _, odd := range []string{"ftp://urluser:urlpass@cs.test", "http://urluser:urlpass@[cs", "urluser:urlpass@cs"} {
			cfg.URL = odd
			_, _, err := r.ask(cfg).Alerts(false)
			r.ask(cfg).Decisions(false)
			text += r.logs.String() + fmt.Sprint(err)
		}
		for _, secret := range []string{"SECRETKEY", "SECRETPW", "urluser", "urlpass"} {
			if strings.Contains(text, secret) {
				t.Errorf("%s in %s", secret, text)
			}
		}
	}
	if n := len(other.seen()); n != 0 {
		t.Errorf("%d requests followed the redirect", n)
	}
	if len(l.seen()) == 0 {
		t.Error("nothing was sent")
	}
}

func readDoc(t *testing.T, r *rig) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.dir, DecisionsName))
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

type brokenStore struct {
	Files
	broken atomic.Bool
}

func (b *brokenStore) Write(name string, d *Doc) error {
	if b.broken.Load() {
		return errors.New("no space left on device")
	}
	return b.Files.Write(name, d)
}

func TestFailedWriteKeepsTheDelta(t *testing.T) {
	l := newLAPI(t, say(three))
	r := newRig(t)
	store := &brokenStore{Files: Files{Dir: r.dir}}
	r.Store = store
	cfg := Config{URL: l.URL, Key: "k"}
	if rows, _, err := r.ask(cfg).Decisions(false); err != nil || ids(rows) != "1,2,3" {
		t.Fatal(ids(rows), err)
	}
	store.broken.Store(true)
	l.set(say(`{"new": [{"id": 4, "value": "192.0.2.4"}], "deleted": [{"id": 1}]}`))
	if rows, _, _ := r.ask(cfg).Decisions(false); ids(rows) != "2,3,4" {
		t.Fatal(ids(rows))
	}
	l.set(func(w http.ResponseWriter, _ *http.Request, _ int) { w.WriteHeader(500) })
	if rows, _, _ := r.ask(cfg).Decisions(false); ids(rows) != "2,3,4" {
		t.Errorf("LAPI down: %s, the delta is lost", ids(rows))
	}
	store.broken.Store(false)
	l.set(say(three))
	if rows, _, _ := r.ask(cfg).Decisions(false); ids(rows) != "1,2,3" {
		t.Error(ids(rows))
	}
	calls := l.seen()
	if last := calls[len(calls)-1].path; !strings.HasSuffix(last, "startup=true") {
		t.Errorf("no full sync after a lost write: %s", last)
	}
	r.ask(cfg).Decisions(false)
	calls = l.seen()
	if last := calls[len(calls)-1].path; strings.HasSuffix(last, "startup=true") {
		t.Error("still full syncs after a good write")
	}
	if !strings.Contains(r.logs.String(), "CrowdSec cache write failed: no space left on device") {
		t.Error(r.logs.String())
	}
}

func TestLostAnswerForcesAFullSync(t *testing.T) {
	for name, bad := range map[string]func(http.ResponseWriter, *http.Request, int){
		"not JSON": say("<html>"), "text": say(`"x"`), "cut": say(`{"new": [`), "nan": say(`{"new": [{"id": NaN}]}`),
		"too deep": say(strings.Repeat("[", 5000)), "server error": func(w http.ResponseWriter, _ *http.Request, _ int) { w.WriteHeader(502) },
		"hang up": func(w http.ResponseWriter, _ *http.Request, _ int) { c, _, _ := w.(http.Hijacker).Hijack(); c.Close() },
	} {
		l := newLAPI(t, say(three))
		r := newRig(t)
		cfg := Config{URL: l.URL, Key: "k"}
		r.ask(cfg).Decisions(false)
		l.set(bad)
		r.ask(cfg).Decisions(false)
		l.set(say(three))
		if rows, _, err := r.ask(cfg).Decisions(false); err != nil || ids(rows) != "1,2,3" {
			t.Errorf("%s: %s %v", name, ids(rows), err)
		}
		if calls := l.seen(); len(calls) != 3 || strings.HasSuffix(calls[1].path, "startup=true") || !strings.HasSuffix(calls[2].path, "startup=true") {
			t.Errorf("%s: %+v", name, calls)
		}
	}
}

func TestAnAnswerNobodyCanReadShowsTheKeptRowsAndSyncsInFull(t *testing.T) {
	for name, text := range map[string]string{"nan": `{"new": [{"id": NaN}]}`, "lone": `{"new": [{"id": 1, "v": "\ud800"}]}`, "cut": `{"new": [`} {
		l := newLAPI(t, say(three))
		r := newRig(t)
		cfg := Config{URL: l.URL, Key: "k"}
		r.ask(cfg).Decisions(false)
		if readDoc(t, r)["full_synced"] == nil {
			t.Fatal("no full sync time")
		}
		l.set(say(text))
		if rows, _, err := r.ask(cfg).Decisions(false); err != nil || ids(rows) != "1,2,3" {
			t.Errorf("%s: %v %v", name, ids(rows), err)
		}
		d := readDoc(t, r)
		if d["full_synced"] != nil || len(d["items"].(map[string]any)) != 3 {
			t.Errorf("%s: the next sync would ask for a delta that is gone: %v", name, d)
		}
	}
}

func TestDownLAPIDoesNotForceFullSyncs(t *testing.T) {
	l := newLAPI(t, say(three))
	r := newRig(t)
	cfg := Config{URL: l.URL, Key: "k"}
	r.ask(cfg).Decisions(false)
	getter := r.Reach
	r.Client.Reach = &reach.Client{Getter: refusing{}}
	if rows, stale, err := r.ask(cfg).Decisions(false); err != nil || stale != nil || ids(rows) != "1,2,3" {
		t.Fatal(ids(rows), stale, err)
	}
	r.Client.Reach = getter
	r.ask(cfg).Decisions(false)
	if calls := l.seen(); len(calls) != 2 || strings.HasSuffix(calls[1].path, "startup=true") {
		t.Errorf("%+v", calls)
	}
}

type refusing struct{}

func (refusing) Get(context.Context, string) (*reach.Response, error) { return nil, os.ErrClosed }
func (refusing) Send(context.Context, *reach.Request) (*reach.Response, error) {
	return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
}

func TestCallerLeavingDoesNotLoseTheAnswer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	l := newLAPI(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		cancel()
		time.Sleep(50 * time.Millisecond)
		io.WriteString(w, three)
	})
	r := newRig(t)
	q := r.Query(ctx, Config{URL: l.URL, Key: "k", Connect: time.Second, Read: 2 * time.Second}, nil, nil)
	if rows, _, err := q.Decisions(false); err != nil || ids(rows) != "1,2,3" {
		t.Fatal(ids(rows), err)
	}
	if len(readDoc(t, r)["items"].(map[string]any)) != 3 {
		t.Error("not stored")
	}
}

func TestBusyCacheIsServedWithoutPolling(t *testing.T) {
	l := newLAPI(t, say(three))
	r := newRig(t)
	cfg := Config{URL: l.URL, Key: "k", AlertLimit: 9}
	r.ask(cfg).Decisions(false)
	l.set(say(`[{"id": 7}]`))
	r.ask(cfg).Alerts(false)
	before := len(l.seen())
	var unlocks []func()
	for _, name := range []string{DecisionsName, AlertsName} {
		unlocks = append(unlocks, fileio.Lock(filepath.Join(r.dir, name)))
	}
	start := time.Now()
	rows, _, err := r.ask(cfg).Decisions(true)
	alerts, _, err2 := r.ask(cfg).Alerts(true)
	if err != nil || err2 != nil || ids(rows) != "1,2,3" || ids(alerts) != "7" || len(l.seen()) != before || time.Since(start) > time.Second {
		t.Errorf("%s %s %v %v, %d requests, %s", ids(rows), ids(alerts), err, err2, len(l.seen())-before, time.Since(start))
	}
	for _, u := range unlocks {
		u()
	}
}

func TestManyReadersPollOnceAndAgree(t *testing.T) {
	var polls atomic.Int32
	l := newLAPI(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		polls.Add(1)
		time.Sleep(100 * time.Millisecond)
		io.WriteString(w, three)
	})
	r := newRig(t)
	r.ask(Config{URL: l.URL, Key: "k"}).Decisions(false)
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			q := r.Query(context.Background(), Config{URL: l.URL, Key: "k", Connect: time.Second, Read: 2 * time.Second}, nil, nil)
			if rows, _, err := q.Decisions(false); err != nil || len(rows) != 3 {
				t.Errorf("%s %v", ids(rows), err)
			}
		}()
	}
	wg.Wait()
	if n := polls.Load(); n > 4 {
		t.Errorf("%d polls for 20 readers at once", n)
	}
}

func TestHostileAnswers(t *testing.T) {
	for name, text := range map[string]string{
		"rows of any type": `{"new": [1, "x", null, [2], {"id": {"a": 1}, "until": 5, "value": []}, {"id": "x", "duration": {}}], "deleted": [3, {"id": []}, {"value": {}}, {"value": "x", "type": [1]}]}`,
		"many units":       `{"new": [{"id": 1, "duration": "` + strings.Repeat("9", 60) + `h"}]}`,
	} {
		l := newLAPI(t, say(text))
		r := newRig(t)
		q := r.ask(Config{URL: l.URL, Key: "k"})
		if _, _, err := q.Decisions(false); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		l.set(say(`[1, "x", {"id": "z"}, {"id": 2.5}, {"id": [1]}, {"id": 1}]`))
		if _, _, err := r.ask(Config{URL: l.URL, Key: "k", AlertLimit: 2}).Alerts(false); err != nil {
			t.Errorf("%s alerts: %v", name, err)
		}
		if _, _, err := r.ask(Config{URL: l.URL, Key: "k", AlertLimit: 2}).Alerts(false); err != nil {
			t.Errorf("%s alerts again: %v", name, err)
		}
	}
	big := newLAPI(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		chunk := []byte(strings.Repeat(" ", 1<<20))
		for range 70 {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	})
	r := newRig(t)
	if _, _, err := r.ask(Config{URL: big.URL, Key: "k"}).Decisions(false); err == nil || !strings.Contains(err.Error(), "response too large") {
		t.Errorf("70 MiB: %v", err)
	}
}

func TestWalkIsBounded(t *testing.T) {
	page := func(from int) string {
		var b strings.Builder
		for i := range pageSize {
			fmt.Fprintf(&b, `,{"id": %d, "pad": "%s"}`, from+i, strings.Repeat("x", 2000))
		}
		return "[" + b.String()[1:] + "]"
	}
	var pages atomic.Int32
	l := newLAPI(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		if strings.HasPrefix(r.URL.Path, "/v1/decisions/stream") {
			w.WriteHeader(404)
			return
		}
		io.WriteString(w, page(1+int(pages.Add(1)-1)*pageSize))
	})
	r := newRig(t)
	rows, _, err := r.ask(Config{URL: l.URL, Key: "k"}).Decisions(false)
	served := int(pages.Load())
	if err != nil || len(rows) != (served-1)*pageSize || served > 36 || served < 30 {
		t.Errorf("%d rows from %d pages: %v", len(rows), served, err)
	}
	before := len(l.seen())
	l.set(say(`[]`))
	r.ask(Config{URL: l.URL, Key: "k"}).Decisions(false)
	if calls := l.seen()[before:]; len(calls) != 1 || !strings.HasPrefix(calls[0].path, "/v1/decisions?") {
		t.Errorf("asked for the stream again: %+v", calls)
	}
	l.set(say(three))
	r.ask(Config{URL: l.URL + "/", Key: "other"}).Decisions(false)
	calls := l.seen()
	if last := calls[len(calls)-1].path; !strings.Contains(last, "stream") {
		t.Errorf("a new key does not try the stream: %s", last)
	}
}

func TestCacheFileOnlyRegular(t *testing.T) {
	dir := t.TempDir()
	f := Files{Dir: dir}
	d := &Doc{Print: "p", Items: NewTable(0), Synced: time.Now(), Ready: true}
	d.Items.Set("1", yamlrt.Map{{Key: "id", Value: int64(1)}})
	if err := f.Write(DecisionsName, d); err != nil {
		t.Fatal(err)
	}
	if got := f.Read(DecisionsName); got == nil || got.Items.Len() != 1 {
		t.Fatal(got)
	}
	path := filepath.Join(dir, DecisionsName)
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode %o", st.Mode().Perm())
	}
	os.Remove(path)
	if err := mkfifo(path); err != nil {
		t.Skip(err)
	}
	done := make(chan *Doc, 1)
	go func() { done <- f.Read(DecisionsName) }()
	select {
	case got := <-done:
		if got != nil {
			t.Error("read a pipe")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("waits on a pipe")
	}
}

func TestAWriteLAPITookCountsAlsoWithAnOddAnswer(t *testing.T) {
	r := newRig(t)
	for text, want := range map[string]bool{`{"nbDeleted": "1"}`: true, `[NaN]`: true, `["\ud800"]`: true, "<html>": false, "": false} {
		l := newLAPI(t, say(text))
		if got := r.ask(Config{URL: l.URL, Key: "k"}).Write("DELETE", "/v1/decisions/1", nil); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
}

func TestALoginInTheAddressDoesNotReplaceTheMachineToken(t *testing.T) {
	l := newLAPI(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		if !login(w, r, "machine-token") {
			io.WriteString(w, `{"nbDeleted": "1"}`)
		}
	})
	r := newRig(t)
	cfg := Config{URL: strings.Replace(l.URL, "http://", "http://someone:else@", 1), MachineID: "tm", Password: "pw"}
	if !r.ask(cfg).Write("DELETE", "/v1/decisions/1", nil) {
		t.Fatalf("refused: %s", r.logs)
	}
	seen := l.seen()
	if last := seen[len(seen)-1]; last.auth != "Bearer machine-token" {
		t.Errorf("the change was sent with %q", last.auth)
	}
}
