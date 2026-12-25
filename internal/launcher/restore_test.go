package launcher

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestTheCertificateStoreIsRestoredByGo(t *testing.T) {
	sum := sha256.Sum256([]byte("tm_restore_key"))
	work := t.TempDir()
	store, signal, backup := filepath.Join(work, "acme.json"), filepath.Join(work, "signals", "r.sig"), "acme.json.20260101_000000.bak"
	os.WriteFile(store, []byte(`{"le": {}}`), 0o600)
	os.MkdirAll(filepath.Join(work, "backups"), 0o755)
	os.WriteFile(filepath.Join(work, "backups", backup), []byte(`{"old": {}}`), 0o600)
	t.Setenv("ACME_JSON_PATH", store)
	t.Setenv("BACKUP_DIR", filepath.Join(work, "backups"))
	t.Setenv("RESTART_METHOD", "poison-pill")
	t.Setenv("SIGNAL_FILE_PATH", signal)
	front, _, logs := handOffFront(t, "setup_complete: true\nauth_enabled: true\npassword_hash: x\napi_keys:\n- {id: k1, name: a, hash: 'sha256:"+
		hex.EncodeToString(sum[:])+"', preview: tm_r, created_at: '2025-12-01 10:00'}\n")
	req, _ := http.NewRequest("POST", front.URL+"/api/restore/"+backup, nil)
	req.Header.Set("X-Api-Key", "tm_restore_key")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if want := "{\"restart_error\":\"\",\"restarted\":true,\"success\":true}\n"; resp.StatusCode != 200 || string(body) != want {
		t.Fatalf("%d %s\n%s", resp.StatusCode, body, logs)
	}
	if b, _ := os.ReadFile(store); string(b) != `{"old": {}}` {
		t.Errorf("store %q", b)
	}
	if _, err := os.Stat(signal); err != nil {
		t.Error("Traefik was not asked to restart")
	}
}
