package settings

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

func TestOIDCVariablesCountUntilTheFileNamesAValue(t *testing.T) {
	env := map[string]string{"OIDC_ENABLED": "true", "OIDC_PROVIDER_URL": "https://id.example.test", "OIDC_CLIENT_ID": "from-env", "OIDC_CLIENT_SECRET": "env-secret",
		"OIDC_DISPLAY_NAME": "Example", "OIDC_ALLOWED_EMAILS": "a@b.test", "OIDC_ALLOWED_GROUPS": "admins", "OIDC_GROUPS_CLAIM": "roles",
		"OIDC_ALLOW_ANY_AUTHENTICATED": "yes", "OIDC_AUTO_LOGIN": "1"}
	want := map[string]any{"oidc_enabled": true, "oidc_provider_url": "https://id.example.test", "oidc_client_id": "from-env", "oidc_client_secret": "env-secret",
		"oidc_display_name": "Example", "oidc_allowed_emails": "a@b.test", "oidc_allowed_groups": "admins", "oidc_groups_claim": "roles",
		"oidc_allow_any_authenticated": true, "oidc_auto_login": true}
	read := func(text string, env map[string]string) map[string]any {
		t.Helper()
		dir := t.TempDir()
		path := filepath.Join(dir, "manager.yml")
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		s := &Store{Path: path, Env: func(k string) (string, bool) { v, ok := env[k]; return v, ok },
			Secrets: &auth.Secrets{ConfigDir: dir, Getenv: func(k string) string { return env[k] }}}
		got := s.Load()
		out := map[string]any{}
		for k := range want {
			out[k], _ = got.Get(k)
		}
		return out
	}
	const base = "setup_complete: true\npassword_hash: x\n"
	for k, v := range read(base, env) {
		if v != want[k] {
			t.Errorf("%s is %v from the environment, want %v", k, v, want[k])
		}
	}
	file := read(base+"oidc_enabled: false\noidc_client_id: tm\noidc_allow_any_authenticated: false\n", env)
	if file["oidc_enabled"] != false || file["oidc_client_id"] != "tm" || file["oidc_allow_any_authenticated"] != false {
		t.Errorf("the environment wins over the file: %v", file)
	}
	for word, on := range map[string]bool{"1": true, "TRUE": true, "on": true, "0": false, "no": false, "off": false, "maybe": false, "": false} {
		got := read(base, map[string]string{"OIDC_ALLOW_ANY_AUTHENTICATED": word})
		if got["oidc_allow_any_authenticated"] != on {
			t.Errorf("OIDC_ALLOW_ANY_AUTHENTICATED=%q is %v", word, got["oidc_allow_any_authenticated"])
		}
	}
}
