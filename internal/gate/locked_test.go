package gate

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/policy"
)

type breaksTheFile struct {
	sentinel
	path string
}

func (b breaksTheFile) Decide(*Call) bool {
	os.WriteFile(b.path, []byte("auth_enabled: false\nx: [\n"), 0o600)
	return false
}

func lockedGate(t *testing.T, text string, handler func(path string) Handler) *Gate {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.yml")
	os.WriteFile(path, []byte(text), 0o600)
	handlers := map[string]Handler{}
	for _, p := range policy.Default().All() {
		handlers[p.Endpoint] = handler(path)
	}
	env := map[string]string{"SETTINGS_PATH": path, "AUTH_ENABLED": "false"}
	g, err := New(Config{AppDir: dir, SecretKey: []byte(strings.Repeat("k", 64)), Getenv: func(k string) string { return env[k] },
		Handlers: handlers, Rates: &auth.RateStore{ConfigDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func ask(g *Gate, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func TestAFileThatBreaksDuringARequestDoesNotReachV1(t *testing.T) {
	g := lockedGate(t, "auth_enabled: false\n", func(path string) Handler { return breaksTheFile{path: path} })
	if w := ask(g, "/api/routes"); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "line 3") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestTheReasonIsShownWithoutTheFolder(t *testing.T) {
	for text, want := range map[string]string{
		string(bytes.Repeat([]byte("#"), 16<<20+1)):                "it is larger than 16 MB",
		"password_hash: hunter2\npassword_hash: hunter3\n":         `line 2: the key \"password_hash\" is given twice`,
		`{"auth_enabled": true, "auth_enabled": false}`:            `the key \"auth_enabled\" is given twice`,
		"{\"auth_enabled\": true,\n\"auth_enabled\": false}\n\n\n": `the key \"auth_enabled\" is given twice`,
	} {
		g := lockedGate(t, text, func(string) Handler { return sentinel{} })
		w := ask(g, "/api/routes")
		body := w.Body.String()
		if w.Code != http.StatusServiceUnavailable || !strings.Contains(body, want) || !strings.Contains(strings.ReplaceAll(body, " ", ""), `"code":"settings_unreadable"`) || w.Header().Get(PolicyHeader) != "" || strings.Contains(body, "hunter") || strings.Contains(body, "/tmp") {
			t.Errorf("%.40q: %d %s", text, w.Code, body)
		}
	}
}

func TestTheLockedPageHasThePolicy(t *testing.T) {
	g := lockedGate(t, "x: [\n", func(string) Handler { return sentinel{} })
	if w := ask(g, "/"); w.Code != 503 || !strings.Contains(w.Body.String(), "manager.yml") || w.Header().Get(PolicyHeader) != ContentPolicy {
		t.Errorf("%d %q %s", w.Code, w.Header().Get(PolicyHeader), w.Body)
	}
}
