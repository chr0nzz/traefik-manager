package launcher

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStaticConfigIsSavedByGo(t *testing.T) {
	sum := sha256.Sum256([]byte("tm_wiring_key"))
	file := filepath.Join(t.TempDir(), "traefik.yml")
	os.WriteFile(file, []byte("log: {}\n"), 0o644)
	t.Setenv("STATIC_CONFIG_PATH", file)
	t.Setenv("BACKUP_DIR", filepath.Join(t.TempDir(), "backups"))
	front, _, logs := handOffFront(t, "setup_complete: true\nauth_enabled: true\npassword_hash: x\napi_keys:\n- {id: k1, name: a, hash: 'sha256:"+
		hex.EncodeToString(sum[:])+"', preview: tm_w, created_at: '2025-12-01 10:00'}\n")
	send := func(path, body string) (int, string) {
		req, _ := http.NewRequest("POST", front.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Api-Key", "tm_wiring_key")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, body := send("/api/static/config", `{"content": "api: {}"}`); code != 200 || body != "{\"ok\":true}\n" {
		t.Fatalf("%d %s", code, body)
	}
	if b, _ := os.ReadFile(file); string(b) != "api: {}" || !strings.Contains(logs.String(), "Static config saved by") {
		t.Fatalf("file %q, log %s", b, logs.String())
	}
	if code, body := send("/api/static/section", `{"action": "set", "section": "log", "data": {"level": "INFO"}}`); code != 200 || !strings.Contains(body, `log:\n  level: INFO`) {
		t.Fatalf("%d %s", code, body)
	}
}
