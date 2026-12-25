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
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

func TestIndexAndManifestComeFromGo(t *testing.T) {
	sum := sha256.Sum256([]byte("tm_wiring_key"))
	static := filepath.Join(t.TempDir(), "traefik.yml")
	os.WriteFile(static, []byte("certificatesResolvers:\n  own: {}\n  ' dns ': {}\n  '': {}\n"), 0o600)
	t.Setenv("STATIC_CONFIG_PATH", static)
	t.Setenv("CROWDSEC_LAPI_URL", "")
	front, _, _ := handOffFront(t, "setup_complete: true\nauth_enabled: true\npassword_hash: x\ndefault_language: fr\ndomains: [pages.example]\n"+
		"cert_resolver: 'le, own'\ncrowdsec_api_key: k\napi_keys:\n- {id: k1, name: a, hash: 'sha256:"+
		hex.EncodeToString(sum[:])+"', preview: tm_w, created_at: '2025-12-01 10:00'}\n")
	codec := auth.NewSessionCodec([]byte(strings.Repeat("k", 64)))
	cookie, err := codec.Encode(auth.Session{"_flashes": []any{[]any{"error", "A <message>"}}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) (*http.Response, string) {
		req, _ := http.NewRequest("GET", front.URL+path, nil)
		req.Header.Set("X-Api-Key", "tm_wiring_key")
		req.AddCookie(&http.Cookie{Name: "session", Value: cookie})
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	resp, body := get("/fr/")
	for _, part := range []string{`<html lang="fr" dir="ltr"`, `const availableDomains = ["pages.example"];`, "</html>",
		`const availableCertResolvers = ["le","own","dns"];`, "window._hostCsEnabled = false ;", "<span>A &lt;message&gt;</span>"} {
		if !strings.Contains(strings.Join(strings.Fields(body), " "), part) {
			t.Errorf("%d: the page has no %s: %.300s", resp.StatusCode, part, body)
		}
	}
	if resp.Header.Get("X-Frame-Options") != "DENY" || len(resp.Cookies()) != 1 {
		t.Fatalf("headers %v", resp.Header)
	}
	if after, err := codec.Decode(resp.Cookies()[0].Value, time.Now()); err != nil || after.Has("_flashes") || len(after.Str("csrf_token")) != 64 {
		t.Errorf("session afterwards %v %v", after, err)
	}
	if resp, body := get("/static/manifest.json"); resp.Header.Get("Content-Type") != "application/manifest+json" || !strings.Contains(body, `"start_url":"/"`) {
		t.Errorf("%d %v %s", resp.StatusCode, resp.Header, body)
	}
}
