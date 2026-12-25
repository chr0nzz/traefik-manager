package middlewaresapi

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/mwtemplates"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

const testKey = "tm_mw_key_0123456789abcdef"

type bench struct {
	do   func(method, path, body string) *httptest.ResponseRecorder
	dir  string
	logs strings.Builder
}

func newBench(t *testing.T, edit func(*API)) *bench {
	t.Helper()
	b := &bench{dir: t.TempDir()}
	sum := sha256.Sum256([]byte(testKey))
	path := filepath.Join(b.dir, "manager.yml")
	os.WriteFile(path, []byte("setup_complete: true\nauth_enabled: true\npassword_hash: x\napi_keys:\n- {id: k1, name: t, hash: 'sha256:"+
		hex.EncodeToString(sum[:])+"', preview: x, created_at: ''}\n"), 0o600)
	getenv := func(k string) string { return map[string]string{"SETTINGS_PATH": path}[k] }
	store := &settings.Store{Path: path, Env: func(k string) (string, bool) { v := getenv(k); return v, v != "" }, Secrets: &auth.Secrets{ConfigDir: b.dir, Getenv: getenv}}
	api := &API{Settings: store}
	if edit != nil {
		edit(api)
	}
	out := log.New(&b.logs, "", 0)
	g, err := gate.New(gate.Config{AppDir: b.dir, SecretKey: []byte("mw-secret-key-0123456789abcdef012"), Getenv: getenv, LocaleDir: viewtest.LocaleDir(t),
		Handlers: api.Handlers(), Rates: &auth.RateStore{ConfigDir: b.dir}, Info: out, Warn: out, Error: out})
	if err != nil {
		t.Fatal(err)
	}
	b.do = func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Api-Key", testKey)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return w
	}
	return b
}

func (b *bench) file(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(b.dir, "templates.yml")
	if content != "" {
		os.WriteFile(p, []byte(content), 0o600)
	}
	return p
}

func TestTemplateSavesAreRefusedWhenTheFileCannotBeRead(t *testing.T) {
	const secret = "basicAuth: {users: ['admin:hash-of-a-password']}"
	for name, content := range map[string]string{"broken": "templates:\n- {id: a, name: b, yaml: \"" + secret + "\"\n", "list": "- {id: a}\n"} {
		b := newBench(t, nil)
		p := b.file(t, content)
		for _, c := range [][3]string{{"POST", "", `{"name": "x"}`}, {"PUT", "/a", `{"name": "x"}`}, {"DELETE", "/a", ""}} {
			w := b.do(c[0], "/api/mw/templates"+c[1], c[2])
			if w.Code != 409 || !strings.Contains(w.Body.String(), "templates.yml could not be parsed, so nothing was saved") || !strings.Contains(w.Body.String(), `"message"`) {
				t.Errorf("%s %s: %d %s", name, c[0], w.Code, w.Body)
			}
			if strings.Contains(w.Body.String()+b.logs.String(), "hash-of") || strings.Contains(w.Body.String(), b.dir) {
				t.Errorf("%s %s: a template or the folder is in the answer or the log", name, c[0])
			}
		}
		if w := b.do("GET", "/api/mw/templates", ""); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"templates": []}` && strings.TrimSpace(w.Body.String()) != `{"templates":[]}` {
			t.Errorf("%s: list %d %s", name, w.Code, w.Body)
		}
		if raw, _ := os.ReadFile(p); string(raw) != content {
			t.Errorf("%s: the file changed", name)
		}
	}
}

func TestOddTemplateBodies(t *testing.T) {
	b := newBench(t, nil)
	const two = `{"templates": [{"id": "a", "name": "one", "yaml": "x"}]}`
	p := b.file(t, two)
	for _, c := range []struct {
		method, path, body, text string
		code                     int
	}{
		{"POST", "", `[1]`, "Invalid request body", 400}, {"POST", "", `"x"`, "Invalid request body", 400}, {"POST", "", `true`, "Invalid request body", 400}, {"POST", "", `7`, "Invalid request body", 400},
		{"PUT", "/a", `["name"]`, "Invalid request body", 400}, {"PUT", "/a", `"name"`, "Invalid request body", 400},
		{"PUT", "/a", `{"name": ""}`, "name is required", 400}, {"PUT", "/a", `{"name": " \u00a0 ", "yaml": "y"}`, "name is required", 400}, {"PUT", "/gone", `{"name": ""}`, "Template not found", 404},
	} {
		if w := b.do(c.method, "/api/mw/templates"+c.path, c.body); w.Code != c.code || !strings.Contains(w.Body.String(), c.text) {
			t.Errorf("%s %s %s: %d %s", c.method, c.path, c.body, w.Code, w.Body)
		}
	}
	if raw, _ := os.ReadFile(p); string(raw) != two {
		t.Errorf("the file changed to %s", raw)
	}
}

func TestTemplatesSavedAtTheSameTimeAreAllKept(t *testing.T) {
	b := newBench(t, nil)
	other := mwtemplates.Store{Path: filepath.Join(b.dir, "templates.yml"), Info: log.New(io.Discard, "", 0), Warn: log.New(io.Discard, "", 0)}
	failed := make(chan error, 20)
	for i := range 20 {
		go func() {
			_, err := other.Create(fmt.Sprintf("other%d", i), "")
			failed <- err
		}()
	}
	for i := range 20 {
		if w := b.do("POST", "/api/mw/templates", fmt.Sprintf(`{"name": "page%d"}`, i)); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	for range 20 {
		if err := <-failed; err != nil {
			t.Fatal(err)
		}
	}
	list := b.do("GET", "/api/mw/templates", "").Body.String()
	for i := range 20 {
		for _, who := range []string{"page", "other"} {
			if !strings.Contains(list, fmt.Sprintf(`"%s%d"`, who, i)) {
				t.Errorf("%s%d lost", who, i)
			}
		}
	}
}
