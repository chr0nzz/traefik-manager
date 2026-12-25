package agentsapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

func startWithExtraKey(t *testing.T, source string) string {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "agent")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Dir = filepath.Join("..", "..", source)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", source, err, out)
	}
	sum := sha256.Sum256([]byte(agentKey))
	store := `[{"id":"tm","name":"this host","key_hash":"` + hex.EncodeToString(sum[:]) + `","created_at":"2025-12-01T10:00:00Z"},` +
		`{"id":"other","name":"phone","key_hash":"00","created_at":"2025-12-01T10:00:00Z"}]`
	if err := os.WriteFile(filepath.Join(dir, "api_keys.json"), []byte(store), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(filepath.Join(dir, "config"), 0o755)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := fmt.Sprint(ln.Addr().(*net.TCPAddr).Port)
	ln.Close()
	cmd := exec.Command(bin)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "TMA_API_KEY=the-main-key-of-the-agent", "TMA_PORT=" + port, "CONFIG_PATH=" + filepath.Join(dir, "config"),
		"BACKUP_DIR=" + dir, "TRAEFIK_API_URL=http://127.0.0.1:1", "GIT_CONFIG_GLOBAL=/dev/null"}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	url := "http://127.0.0.1:" + port
	for range 200 {
		if resp, err := http.Get(url + "/health"); err == nil {
			resp.Body.Close()
			return url
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the agent did not start")
	return ""
}

func (r *rig) signedIn(t *testing.T, method, path, body, lang string) *httptest.ResponseRecorder {
	t.Helper()
	cookie, err := auth.NewSessionCodec([]byte("agents-secret-key-0123456789abcdef01")).Encode(
		auth.Session{"authenticated": true, "epoch": json.Number("2"), "last_active": float64(time.Now().Unix()), "csrf_token": "tok"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	req := r.request(method, path, body, "application/json")
	req.Header.Del("X-Api-Key")
	req.Header.Set("Cookie", auth.SessionCookieName+"="+cookie)
	req.Header.Set("X-CSRF-Token", "tok")
	req.Header.Set("X-Requested-With", "fetch")
	req.Header.Set("Accept-Language", lang)
	w := httptest.NewRecorder()
	r.gate.ServeHTTP(w, req)
	return w
}

func TestAHostConnectedWithAnExtraKey(t *testing.T) {
	const keys = "/api/agents/proxy/a1/keys"
	create := `{"name":"new","confirm_password":"` + password + `"}`
	for _, source := range []string{"contract/agent-v1", "cmd/tma"} {
		t.Run(source, func(t *testing.T) {
			r := newRig(t, startWithExtraKey(t, source))
			if w := r.signedIn(t, "GET", "/api/agents/a1/health", "", "en"); w.Code != 200 || !strings.Contains(w.Body.String(), `"ok":true`) {
				t.Errorf("health: %d %s", w.Code, w.Body)
			}
			if w := r.signedIn(t, "GET", keys, "", "en"); w.Code != 200 || !strings.Contains(w.Body.String(), "phone") || strings.Contains(w.Body.String(), "hash") {
				t.Errorf("list: %d %s", w.Code, w.Body)
			}
			made, gone := r.signedIn(t, "POST", keys, create, "en"), r.signedIn(t, "DELETE", keys+"/other", "", "en")
			if source == "contract/agent-v1" {
				if made.Code != 200 || gone.Code != 200 {
					t.Errorf("an answer of a 1.x agent is not passed on: %d %s, %d %s", made.Code, made.Body, gone.Code, gone.Body)
				}
				return
			}
			for name, w := range map[string]*httptest.ResponseRecorder{"create": made, "delete": gone} {
				if w.Code != 403 || !strings.Contains(w.Body.String(), `"code":"main_key_required"`) || !strings.Contains(w.Body.String(), "TMA_API_KEY") {
					t.Errorf("%s: %d %s", name, w.Code, w.Body)
				}
			}
			if w := r.signedIn(t, "GET", keys, "", "en"); strings.Count(w.Body.String(), `"id"`) != 2 {
				t.Errorf("the keys changed: %s", w.Body)
			}
			if w := r.do("GET", keys, ""); w.Code != 403 || strings.Contains(w.Body.String(), "main_key_required") {
				t.Errorf("a TM API key: %d %s", w.Code, w.Body)
			}
		})
	}
}
