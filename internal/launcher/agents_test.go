package launcher

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTheAgentsFileIsConvertedAtTheStart(t *testing.T) {
	const agent = "- {id: a1, name: edge, url: 'http://a1:8090', api_key: hand-written}\n"
	for name, c := range map[string]struct {
		manager, agents string
		stored, backup  bool
		log             string
	}{
		"yaml with a plain secret": {"setup_complete: true\n", "agents:\n" + agent, true, true, "were re-encrypted in agents.yml"},
		"agents in manager.yml":    {"setup_complete: true\nagents:\n" + agent, "", true, false, "Migrated 1 agent(s)"},
		"broken":                   {"setup_complete: true\n", "agents: [\n", false, false, "Could not store"},
		"none":                     {"setup_complete: true\n", "", false, false, ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("SETTINGS_PATH", filepath.Join(dir, "manager.yml"))
			t.Setenv("OTP_ENCRYPTION_KEY", "")
			os.WriteFile(filepath.Join(dir, "manager.yml"), []byte(c.manager), 0o600)
			file := filepath.Join(dir, "agents.yml")
			if c.agents != "" {
				os.WriteFile(file, []byte(c.agents), 0o644)
			}
			var logs bytes.Buffer
			handlers := goHandlers(&Config{AppDir: t.TempDir()}, log.New(&logs, "", 0)).handlers
			for _, h := range []string{"api_agents_list", "api_agents_create", "api_agents_update", "api_agents_delete", "api_agents_rotate_key", "api_agents_health",
				"api_agent_routes", "api_agent_cert_resolvers", "api_agents_proxy"} {
				if handlers[h] == nil {
					t.Errorf("%s is not registered", h)
				}
			}
			got, _ := os.ReadFile(file)
			kept, err := os.ReadFile(file + ".before-json")
			notes, _ := os.ReadFile(filepath.Join(dir, "notifications.yml"))
			if strings.HasPrefix(string(got), "{") != c.stored || (err == nil) != c.backup || !strings.Contains(logs.String(), c.log) {
				t.Errorf("file %q, backup %v, log %q", got, err == nil, logs.String())
			}
			if !c.stored && string(got) != c.agents {
				t.Errorf("the file changed: %q", got)
			}
			if strings.Contains(string(got)+string(kept)+logs.String()+string(notes), "hand-written") {
				t.Error("the secret is still in clear")
			}
			if told := strings.Contains(string(notes), "A secret was written to"); told != c.backup {
				t.Errorf("notification %v: %s", told, notes)
			}
		})
	}
}

func TestAProxiedWriteStartsTheGitPushOfTheAgent(t *testing.T) {
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok": true, "files": []}`)
	}))
	defer agent.Close()
	const key = "tm_launcher_key_0123456789"
	sum := sha256.Sum256([]byte(key))
	front, dir, logs := handOffFront(t, "setup_complete: true\npassword_hash: x\nauth_enabled: true\napi_keys: [{name: a, hash: 'sha256:"+hex.EncodeToString(sum[:])+"', preview: tm_a}]\n"+
		"git_backup_enabled: true\ngit_backup_auto_push: true\ngit_backup_repo: 'https://127.0.0.1:1/x.git'\n"+
		"agents:\n- {id: a1, name: edge, url: '"+agent.URL+"', api_key: k, git_host_backup: true}\n")
	req, _ := http.NewRequest("POST", front.URL+"/api/agents/proxy/a1/configs", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Api-Key", key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	for range 100 {
		if notes, _ := os.ReadFile(filepath.Join(dir, "notifications.yml")); strings.Contains(string(notes), "Git backup failed") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	notes, _ := os.ReadFile(filepath.Join(dir, "notifications.yml"))
	t.Fatalf("no push was tried (answer %d)\n%s\n%s", resp.StatusCode, logs, notes)
}

func TestAStaticSaveOnAnAgentGetsTheWarningsOfTheHost(t *testing.T) {
	asked := 0
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok": true}`)
	}))
	defer agent.Close()
	const key = "tm_static_agent_key_0123456789"
	sum := sha256.Sum256([]byte(key))
	front, _, logs := handOffFront(t, "setup_complete: true\npassword_hash: x\nauth_enabled: true\napi_keys: [{name: a, hash: 'sha256:"+hex.EncodeToString(sum[:])+"', preview: tm_a}]\n"+
		"agents:\n- {id: a1, name: edge, url: '"+agent.URL+"', api_key: k}\n")
	send := func(body string) string {
		req, _ := http.NewRequest("POST", front.URL+"/api/agents/proxy/a1/static", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Api-Key", key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	clash := `{"content": "entryPoints:\n  a:\n    address: ':443'\n    http3: {}\n  b:\n    address: ':443/udp'\n"}`
	if got := send(clash); !strings.HasPrefix(got, `{"ok": true, "warnings": ["a serves HTTP/3 on UDP port 443`) || asked != 1 {
		t.Errorf("%s, agent asked %d times\n%s", got, asked, logs)
	}
	if got := send(`{"content": "a: ["}`); got != `{"ok": true}` || asked != 2 {
		t.Errorf("a text only the agent can judge: %s, agent asked %d times", got, asked)
	}
}
