package notifyapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/authapi"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

const base = "setup_complete: true\nauth_enabled: false\nauth_external_ack: true\npassword_hash: x\n"

type rig struct {
	t    *testing.T
	dir  string
	api  *API
	gate *gate.Gate
	logs *bytes.Buffer
	mu   sync.Mutex
}

type lockedWriter struct{ r *rig }

func (w lockedWriter) Write(p []byte) (int, error) {
	w.r.mu.Lock()
	defer w.r.mu.Unlock()
	return w.r.logs.Write(p)
}

func newRig(t *testing.T, yaml string) *rig {
	t.Helper()
	r := &rig{t: t, dir: t.TempDir(), logs: &bytes.Buffer{}}
	path := filepath.Join(r.dir, "manager.yml")
	os.WriteFile(path, []byte(base+yaml), 0o600)
	env := map[string]string{"SETTINGS_PATH": path, "SECRET_KEY": "notify-secret-key-0123456789abcdef01", "OTP_ENCRYPTION_KEY": "H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E="}
	getenv := func(k string) string { return env[k] }
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	loc := viewtest.LocaleDir(t)
	out := log.New(lockedWriter{r}, "", 0)
	store := &settings.Store{Path: path, Env: lookup, Secrets: &auth.Secrets{ConfigDir: r.dir, Getenv: getenv}, Catalogs: i18n.Load(loc)}
	notes := &notify.Store{Path: filepath.Join(r.dir, "notifications.yml"), Settings: store, Catalogs: store.Catalogs, Sender: notify.NewSender(), Warn: out, Async: func(f func()) { f() }}
	r.api = &API{Settings: store, Notify: notes, Random: authapi.CryptoRandom{}}
	g, err := gate.New(gate.Config{AppDir: r.dir, SecretKey: []byte(env["SECRET_KEY"]), Getenv: getenv, LocaleDir: loc, Handlers: r.api.Handlers(),
		Rates: &auth.RateStore{ConfigDir: r.dir}, Info: out, Warn: out, Error: out})
	if err != nil {
		t.Fatal(err)
	}
	r.gate = g
	return r
}

func (r *rig) do(method, path string, body any) (int, map[string]any) {
	r.t.Helper()
	w := r.raw(method, path, body)
	var v map[string]any
	json.Unmarshal(w.Body.Bytes(), &v)
	return w.Code, v
}

func (r *rig) raw(method, path string, body any) *httptest.ResponseRecorder {
	token := strings.Repeat("c", 64)
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, "http://localhost/api/notifications"+path, bytes.NewReader(raw))
	req.RemoteAddr = "127.0.0.1:4242"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", token)
	ck, err := auth.NewSessionCodec([]byte("notify-secret-key-0123456789abcdef01")).Encode(auth.Session{"csrf_token": token}, r.api.now())
	if err != nil {
		r.t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: "session", Value: ck})
	w := httptest.NewRecorder()
	r.gate.ServeHTTP(w, req)
	return w
}

func (r *rig) file(name string) string {
	b, _ := os.ReadFile(filepath.Join(r.dir, name))
	return string(b)
}

func (r *rig) write(name, text string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func TestAFileWithoutReadPermissionIsNeverWrittenOver(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	r := newRig(t, "")
	r.write("notifications.yml", `[{"id": 1, "msg": "keep", "ts": "x"}]`)
	path := filepath.Join(r.dir, "notifications.yml")
	os.Chmod(path, 0)
	for _, c := range []struct {
		path string
		body any
		want int
	}{{"/clear", nil, 503}, {"/delete", map[string]any{"ts": "x"}, 503}, {"/delete", map[string]any{"id": 1}, 404}} {
		if code, v := r.do("POST", c.path, c.body); code != c.want || v["ok"] != false {
			t.Errorf("%s %v: %d %v", c.path, c.body, code, v)
		}
	}
	if code, v := r.do("POST", "/log", map[string]any{"message": "m"}); code != 200 || v["stored"] != false {
		t.Errorf("log: %d %v", code, v)
	}
	os.Chmod(path, 0o600)
	if got := r.file("notifications.yml"); !strings.Contains(got, "keep") {
		t.Fatalf("written over: %s", got)
	}
}

func TestAFailedDeleteIsNotReportedAsDone(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes everywhere")
	}
	r := newRig(t, "")
	r.write("notifications.yml", `[{"id": 1, "msg": "keep", "ts": "x"}]`)
	r.write("notifications.yml.lock", "")
	os.Chmod(filepath.Join(r.dir, "notifications.yml"), 0o400)
	os.Chmod(r.dir, 0o500)
	defer os.Chmod(r.dir, 0o700)
	for path, body := range map[string]any{"/clear": nil, "/delete": map[string]any{"ts": "x"}} {
		if code, v := r.do("POST", path, body); code != 503 || v["ok"] != false {
			t.Errorf("%s: %d %v", path, code, v)
		}
	}
	if code, v := r.do("POST", "/delete", map[string]any{"id": 1}); code != 404 || v["ok"] != false {
		t.Errorf("a delete that was not stored answers %d %v", code, v)
	}
}

func TestAnEmptyMessageIDDoesNotShowTheCatalogHeader(t *testing.T) {
	r := newRig(t, "default_language: de\n")
	r.write("notifications.yml", `[{"id": 1, "at": 1, "ts": "x", "msg": "stored", "i18n": {"id": ""}}]`)
	w := r.raw("GET", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"msg":"stored"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestParallelWritesKeepEveryNotification(t *testing.T) {
	r := newRig(t, "")
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.do("POST", "/log", map[string]any{"message": fmt.Sprintf("m%d", i)})
		}()
	}
	wg.Wait()
	_, v := r.do("GET", "/state", nil)
	if v["count"] != 40.0 || v["unread"] != 40.0 {
		t.Fatalf("%v", v)
	}
}
