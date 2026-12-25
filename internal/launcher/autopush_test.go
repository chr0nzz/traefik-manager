package launcher

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func runGit(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return string(out), err
}

func gitRemote(t *testing.T) (repo, address string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("HOME", t.TempDir())
	path, err := runGit(t, "/", "--exec-path")
	backend := filepath.Join(strings.TrimSpace(path), "git-http-backend")
	if _, serr := os.Stat(backend); err != nil || serr != nil {
		t.Skip("git-http-backend is not installed")
	}
	root := t.TempDir()
	repo = root + "/r.git"
	for _, args := range [][]string{{"init", "--quiet", "--bare", "-b", "main", repo}, {"--git-dir", repo, "config", "http.receivepack", "true"}} {
		if _, err := runGit(t, root, args...); err != nil {
			t.Fatal(err)
		}
	}
	s := httptest.NewServer(&cgi.Handler{Path: backend, Env: append(os.Environ(), "GIT_PROJECT_ROOT="+root, "GIT_HTTP_EXPORT_ALL=1")})
	t.Cleanup(s.Close)
	return repo, s.URL + "/r.git"
}

type agentFiles struct {
	mu    sync.Mutex
	files map[string]string
}

func (a *agentFiles) get(name string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.files[name]
}

func (a *agentFiles) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path != "/api/configs":
		w.WriteHeader(404)
	case r.Method == "POST":
		var in struct{ Name, Content string }
		json.NewDecoder(r.Body).Decode(&in)
		a.files[in.Name] = in.Content
		io.WriteString(w, `{"ok": true}`)
	default:
		list := []map[string]string{}
		for name, content := range a.files {
			list = append(list, map[string]string{"name": name, "content": content})
		}
		json.NewEncoder(w).Encode(map[string]any{"files": list, "single": false})
	}
}

type pushStep struct {
	action, method, path string
	form                 url.Values
	json                 map[string]any
}

func TestEditsWithAutoPushStayInGoAndPushTheSavedFile(t *testing.T) {
	const key = "tm_autopush_key_0123456789"
	const start = "http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n    old: {rule: Host(`o`), service: old}\n  services:\n" +
		"    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n    old: {loadBalancer: {servers: [{url: 'http://o'}]}}\n"
	for _, agent := range []string{"", "a1"} {
		t.Run("agent="+agent, func(t *testing.T) {
			repo, address := gitRemote(t)
			t.Setenv("BACKUP_DIR", filepath.Join(t.TempDir(), "backups"))
			remote := &agentFiles{files: map[string]string{"dynamic.yml": start}}
			edge := httptest.NewServer(remote)
			defer edge.Close()
			sum := sha256.Sum256([]byte(key))
			front, dir, logs := handOffFront(t, "setup_complete: true\nauth_enabled: true\npassword_hash: x\napi_keys: [{name: a, hash: 'sha256:"+hex.EncodeToString(sum[:])+"', preview: tm_a}]\n"+
				"git_backup_enabled: true\ngit_backup_auto_push: true\ngit_backup_repo: '"+address+"'\nagents:\n- {id: a1, name: edge, url: '"+edge.URL+"', api_key: k, git_host_backup: true}\n")
			local := filepath.Join(dir, "dynamic.yml")
			os.WriteFile(local, []byte(start), 0o644)
			branch, id, saved := "main", "", func() string { b, _ := os.ReadFile(local); return string(b) }
			if agent != "" {
				branch, id, saved = "edge", "dynamic.yml::", func() string { return remote.get("dynamic.yml") }
			}
			form := func(pairs ...string) url.Values {
				v := url.Values{"agent_id": {agent}}
				for i := 0; i < len(pairs); i += 2 {
					v.Set(pairs[i], pairs[i+1])
				}
				return v
			}
			steps := []pushStep{
				{action: "route save", method: "POST", path: "/save", form: form("serviceName", "fresh", "subdomain", "fresh.example.test", "targetIp", "10.0.0.5", "targetPort", "80", "protocol", "http", "scheme", "http", "configFile", "dynamic.yml")},
				{action: "route toggle", method: "POST", path: "/api/routes/" + id + "web/toggle", json: map[string]any{"enable": false, "agent_id": agent}},
				{action: "route delete", method: "POST", path: "/delete/" + id + "old", form: form("configFile", "dynamic.yml")},
				{action: "middleware save", method: "POST", path: "/save-middleware", form: form("middlewareName", "strip", "middlewareContent", "compress: {}", "configFile", "dynamic.yml")},
				{action: "middleware delete", method: "POST", path: "/delete-middleware/strip", form: form("configFile", "dynamic.yml")},
				{action: "service save", method: "POST", path: "/api/services", json: map[string]any{"name": "pool", "type": "loadBalancer", "children": []any{map[string]any{"kind": "address", "address": "http://10.0.0.9:80"}}, "agent_id": agent, "configFile": "dynamic.yml"}},
				{action: "service delete", method: "DELETE", path: "/api/services/pool?agent_id=" + agent},
				{action: "tls options save", method: "POST", path: "/api/tls-options", json: map[string]any{"name": "modern", "minVersion": "VersionTLS13", "server": agent}},
			}
			if agent == "" {
				steps = append(steps, pushStep{action: "route raw save", method: "POST", path: "/api/routes/fresh/raw", json: map[string]any{"content": "http:\n  routers:\n    fresh:\n      rule: Host(`raw.example.test`)\n      service: fresh-service\n"}})
			}
			for _, s := range steps {
				before := saved()
				body, ctype := s.form.Encode(), "application/x-www-form-urlencoded"
				if s.form == nil {
					raw, _ := json.Marshal(s.json)
					body, ctype = string(raw), "application/json"
				}
				req, _ := http.NewRequest(s.method, front.URL+s.path, strings.NewReader(body))
				req.Header.Set("Content-Type", ctype)
				req.Header.Set("X-Api-Key", key)
				req.Header.Set("X-Requested-With", "fetch")
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				got, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if resp.StatusCode != 200 || !strings.Contains(string(got), `"ok":true`) {
					t.Fatalf("%s: %d %s", s.action, resp.StatusCode, got)
				}
				if saved() == before {
					t.Fatalf("%s changed nothing", s.action)
				}
				message, content := "", ""
				for range 200 {
					message, _ = runGit(t, "/", "--git-dir", repo, "log", "-1", "--format=%s", branch)
					content, _ = runGit(t, "/", "--git-dir", repo, "show", branch+":dynamic/dynamic.yml")
					if strings.HasPrefix(message, "traefik-manager: "+s.action+" at ") && content == saved() {
						break
					}
					time.Sleep(25 * time.Millisecond)
				}
				if !strings.HasPrefix(message, "traefik-manager: "+s.action+" at ") || content != saved() {
					t.Fatalf("%s: pushed as %q\n%s\nsaved\n%s\nlogs\n%s", s.action, message, content, saved(), logs)
				}
			}
			missing := func() []string {
				notes, _ := os.ReadFile(filepath.Join(dir, "notifications.yml"))
				var out []string
				for _, s := range steps {
					label := s.action
					if agent != "" {
						label = "edge: " + label
					}
					if !strings.Contains(string(notes), "Git backup pushed ("+label+")") {
						out = append(out, label)
					}
				}
				return out
			}
			for range 100 {
				if len(missing()) == 0 {
					return
				}
				time.Sleep(25 * time.Millisecond)
			}
			t.Errorf("not reported: %q", missing())
		})
	}
}
