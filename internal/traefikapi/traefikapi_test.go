package traefikapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/jsonin"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

func resp(body string, header map[string]string) *reach.Response {
	h := http.Header{}
	for k, v := range header {
		h[http.CanonicalHeaderKey(k)] = append(h[http.CanonicalHeaderKey(k)], v)
	}
	return &reach.Response{Status: 200, Body: []byte(body), Header: h}
}

func TestNextPageLikeV1(t *testing.T) {
	for _, c := range []struct {
		raw  []string
		page int64
		want int64
	}{
		{[]string{"2"}, 1, 2}, {[]string{"1"}, 1, 0}, {nil, 1, 0}, {[]string{"0003"}, 2, 3},
		{[]string{" 2"}, 1, 0}, {[]string{"two"}, 1, 0}, {[]string{"2", "3"}, 1, 0},
		{[]string{"\xb2"}, 1, 0}, {[]string{"1\xb9"}, 1, 0}, {[]string{"\xb3\xb3"}, 1, 0},
		{[]string{"99999999999999999999"}, 1, math.MaxInt64}, {[]string{"\xb2x"}, 1, 0}, {[]string{"-4"}, 1, 0},
	} {
		h := http.Header{}
		for _, v := range c.raw {
			h.Add("X-Next-Page", v)
		}
		if got, _ := NextPage(&reach.Response{Header: h}, c.page); got != c.want {
			t.Errorf("%q page %d: got %d, want %d", c.raw, c.page, got, c.want)
		}
	}
}

func TestDecodeReadsOrSaysWhy(t *testing.T) {
	deep := strings.Repeat("[", 600) + strings.Repeat("]", 600)
	for _, c := range []struct {
		body   string
		header map[string]string
		want   string
		err    error
	}{
		{`[1]`, nil, "[1]", nil},
		{`<html>`, nil, "", jsonin.ErrNotJSON},
		{``, nil, "", jsonin.ErrNotJSON},
		{`[1`, nil, "", jsonin.ErrNotJSON},
		{`[NaN]`, nil, "", jsonin.ErrNotFinite},
		{`[Infinity`, nil, "", jsonin.ErrNotJSON},
		{`[1e400]`, nil, "", jsonin.ErrNotFinite},
		{"\ufeff[1]", nil, "[1]", nil},
		{"[\x001\x00]\x00", nil, "[1]", nil},
		{`["\ud800"]`, nil, "", jsonin.ErrSurrogate},
		{`["\ud83d\ude00"]`, nil, "[\U0001f600]", nil},
		{deep, nil, "", jsonin.ErrTooDeep},
		{"[\"\u00e9\"]", map[string]string{"Content-Type": "text/plain"}, "[\u00e9]", nil},
		{"[\"\xe9\"]", map[string]string{"Content-Type": "application/json; charset=latin-1"}, "[\u00e9]", nil},
		{"[\"\u00e9\"]", map[string]string{"Content-Type": "application/json; charset=\"UTF-8\""}, "[\u00e9]", nil},
		{"[\"\xff\"]", nil, "", jsonin.ErrNotJSON},
		{`{"a": 1, "a": 2}`, nil, "[{a 2}]", nil},
	} {
		got, err := Decode(resp(c.body, c.header))
		if !errors.Is(err, c.err) || got.None != (c.err != nil) || c.err == nil && fmt.Sprint(got.Value) != c.want {
			t.Errorf("%q %v: got %+v, %v; want %s, %v", c.body, c.header, got, err, c.want, c.err)
		}
	}
}

type logBuf struct{ bytes.Buffer }

func client(t *testing.T, yml string, env map[string]string) (*Client, *logBuf) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.yml")
	if err := os.WriteFile(path, []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	getenv := func(k string) string { return env[k] }
	logs := &logBuf{}
	l := log.New(logs, "", 0)
	store := &settings.Store{Path: path, Env: lookup, Catalogs: i18n.Load(t.TempDir()), Info: l, Warn: l, Error: l,
		Secrets: &auth.Secrets{ConfigDir: dir, Getenv: getenv, Logger: l}}
	return &Client{Settings: store, Reach: reach.Default(), Getenv: getenv, Warn: l, Error: l}, logs
}

func TestRedirectIsNotFollowedAndCredentialsStayWithTheirAddress(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere.Add(1)
		w.Write([]byte(`[{"stolen": true}]`))
	}))
	defer other.Close()
	var sawAuth atomic.Value
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth.Store(r.Header.Get("Authorization"))
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	defer api.Close()
	c, logs := client(t, "traefik_api_url: "+api.URL+"\ntraefik_api_user: admin\ntraefik_api_password: TOPSECRETPW\n", nil)
	var complete []bool
	res := c.GetAll(context.Background(), "/api/http/routers", &complete)
	if !res.None || len(complete) != 1 {
		t.Fatalf("got %+v, complete %v", res, complete)
	}
	if elsewhere.Load() != 0 {
		t.Fatal("the redirect was followed")
	}
	if a, _ := sawAuth.Load().(string); !strings.HasPrefix(a, "Basic ") {
		t.Fatalf("configured API did not get the credentials: %q", a)
	}
	if strings.Contains(logs.String(), "TOPSECRETPW") || strings.Contains(logs.String(), "YWRtaW46VE9QU0VDUkVUUFc") {
		t.Fatalf("credentials logged: %s", logs.String())
	}
	if !strings.Contains(logs.String(), "redirects are not followed") {
		t.Fatalf("no redirect warning: %s", logs.String())
	}
}

func TestPagesAreFollowedOnTheConfiguredAddressOnly(t *testing.T) {
	var paths []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.RequestURI())
		if r.URL.Query().Get("page") == "" {
			w.Header().Set("X-Next-Page", "2")
			w.Write([]byte(`[1]`))
			return
		}
		w.Write([]byte(`[2]`))
	}))
	defer api.Close()
	c, _ := client(t, "traefik_api_url: "+api.URL+"\n", nil)
	res := c.GetAll(context.Background(), "/api/tcp/routers", nil)
	if res.None || len(res.Value.([]any)) != 2 {
		t.Fatalf("got %+v", res)
	}
	if strings.Join(paths, " ") != "/api/tcp/routers?per_page=1000 /api/tcp/routers?per_page=1000&page=2" {
		t.Fatalf("requests %v", paths)
	}
}

func TestAddressesThatWorkedInV1AreCalled(t *testing.T) {
	var asked []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ := r.BasicAuth()
		asked = append(asked, r.Host+" "+r.URL.RequestURI()+" "+user+":"+pass)
		w.Write([]byte(`{"a": 1}`))
	}))
	defer api.Close()
	_, port, _ := strings.Cut(strings.TrimPrefix(api.URL, "http://"), ":")
	for yml, want := range map[string]string{
		"traefik_api_url: http://u:p@127.0.0.1:PORT\n":                                               "127.0.0.1:PORT /api/version u:p",
		"traefik_api_url: http://u%40x:p@s@127.0.0.1:PORT\n":                                         "127.0.0.1:PORT /api/version u@x:p@s",
		"traefik_api_url: http://u:p@127.0.0.1:PORT\ntraefik_api_user: a\ntraefik_api_password: b\n": "127.0.0.1:PORT /api/version a:b",
		"traefik_api_url: http://LocalHost:PORT/Sub\n":                                               "localhost:PORT /Sub/api/version :",
		"traefik_api_url: 'http://127.0.0.1:PORT/a%20b'\n":                                           "127.0.0.1:PORT /a%20b/api/version :",
		"traefik_api_url: 'http://127.0.0.1:PORT?x=1'\n":                                             "127.0.0.1:PORT /?x=1/api/version :",
		"traefik_api_url: ftp://x\n":                                                                 "",
		"traefik_api_url: 'http://127.0.0.1:PORT\\@x'\n":                                             "",
		"traefik_api_url: 'http://127.1:PORT'\n":                                                     "",
		"traefik_api_url: 'http://0x7f000001:PORT'\n":                                                "",
		"traefik_api_url: 'http://u:p/x@127.0.0.1:PORT'\n":                                           "",
		"traefik_api_user: 5\ntraefik_api_url: x\n":                                                  "",
	} {
		asked = nil
		c, logs := client(t, strings.ReplaceAll(yml, "PORT", port), map[string]string{"TRAEFIK_API_URL": "gopher://x"})
		res := c.Get(context.Background(), "/api/version")
		got := strings.Join(asked, ", ")
		if got != strings.ReplaceAll(want, "PORT", port) || res.None != (want == "") {
			t.Errorf("%q: asked %q, want %q; %+v", yml, got, want, res)
		}
		if strings.Contains(logs.String(), "p@") || strings.Contains(logs.String(), "p/x") {
			t.Errorf("%q: the login is logged: %s", yml, logs)
		}
	}
}

func TestOversizedAnswerCountsAsNone(t *testing.T) {
	big := bytes.Repeat([]byte(" "), reach.MaxBody+1)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(big) }))
	defer api.Close()
	c, logs := client(t, "traefik_api_url: "+api.URL+"\n", nil)
	if got := c.Get(context.Background(), "/api/version"); !got.None || !strings.Contains(logs.String(), "too large") {
		t.Fatalf("got %+v, %s", got, logs)
	}
}

func TestEveryRedirectStatusIsWarned(t *testing.T) {
	for _, code := range []int{300, 308, 399} {
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
		c, logs := client(t, "traefik_api_url: "+api.URL+"\n", nil)
		res := c.Get(context.Background(), "/api/version")
		api.Close()
		if !res.None || !strings.Contains(logs.String(), "answered HTTP "+strconv.Itoa(code)) {
			t.Fatalf("%d: %+v %q", code, res, logs.String())
		}
	}
}
