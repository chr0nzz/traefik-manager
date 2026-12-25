package backupsapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
)

func (r *rig) commit(repo string, change func(dir string)) string {
	r.t.Helper()
	dir := r.dir + "/backups/" + repo
	if _, err := os.Stat(dir); err != nil {
		os.MkdirAll(dir, 0o755)
		git(r.t, dir, "init", "--quiet", "-b", "main")
	}
	change(dir)
	git(r.t, dir, "add", "-A")
	git(r.t, dir, "commit", "--quiet", "--allow-empty", "-m", "x")
	return git(r.t, dir, "rev-parse", "HEAD")
}

func files(pairs ...string) func(string) {
	return func(dir string) {
		os.RemoveAll(dir + "/dynamic")
		os.RemoveAll(dir + "/static")
		for i := 0; i < len(pairs); i += 2 {
			os.MkdirAll(filepath.Dir(filepath.Join(dir, pairs[i])), 0o755)
			os.WriteFile(filepath.Join(dir, pairs[i]), []byte(pairs[i+1]), 0o644)
		}
	}
}

func (r *rig) baks() int {
	found, _ := filepath.Glob(r.dir + "/backups/*.bak")
	return len(found)
}

const restorePath = "/api/backup/git/restore/"

func TestGitRestoreWritesTheExactBytesOfTheCommit(t *testing.T) {
	r := newRig(t, "", map[string]string{"CONFIG_PATHS": "<CFG>/dynamic.yml,<CFG>/b.yml", "STATIC_CONFIG_PATH": "<CFG>/traefik.yml"})
	r.write("b.yml", "b: now\n")
	r.write("traefik.yml", "log: {}\n")
	old := r.commit(gitbackup.HostRepo, files("dynamic/dynamic.yml", "a: 1\r\n\n", "static/traefik.yml", "api: {}\n# caf\xe9\n"))
	r.commit(gitbackup.HostRepo, files("dynamic/dynamic.yml", "a: 2\n", "dynamic/b.yml", "b: 2\n"))
	code, _, body := r.do("POST", restorePath+old, "")
	want(t, body, code, 200)
	want(t, "dynamic.yml", r.read("dynamic.yml"), "a: 1\r\n\n")
	want(t, "a file the commit does not hold", r.read("b.yml"), "b: now\n")
	want(t, "traefik.yml", r.read("traefik.yml"), "api: {}\n# caf\xe9\n")
	want(t, "backups", r.baks(), 3)
}

func TestGitRestoreThatFindsNothingChangesNothing(t *testing.T) {
	r := newRig(t, "", nil)
	code, _, _ := r.do("POST", restorePath+"0123abcd", "")
	want(t, "no clone", code, 400)
	other := r.commit(gitbackup.HostRepo, files("dynamic/other.yml", "x: 1\n"))
	empty := r.commit(gitbackup.HostRepo, files("dynamic/dynamic.yml", " \n"))
	link := r.commit(gitbackup.HostRepo, func(dir string) {
		os.Remove(dir + "/dynamic/dynamic.yml")
		os.Symlink("/etc/passwd", dir+"/dynamic/dynamic.yml")
	})
	for name, sha := range map[string]string{"unknown": "0123abcd", "other files": other, "empty file": empty, "link": link} {
		code, out, _ := r.do("POST", restorePath+sha, "")
		if code != 404 || out["error"] == nil {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	want(t, "config", r.read("dynamic.yml"), "http: {}\n")
	want(t, "backups", r.baks(), 0)
	if s := r.read("notifications.yml"); strings.Contains(s, "Restored from") {
		t.Errorf("reported as restored: %s", s)
	}
}

func TestGitRestoreNeverWritesOwnFilesOrStores(t *testing.T) {
	r := newRig(t, "", map[string]string{"CONFIG_PATHS": "<CFG>/dynamic.yml,<CFG>/manager.yml,<CFG>/link.yml,<CFG>/key.yml,<CFG>/program.yml,<CFG>/store.yml", "ACME_JSON_PATH": "<CFG>/store.yml"})
	os.Symlink(r.dir+"/manager.yml", r.dir+"/link.yml")
	os.Symlink(r.dir+"/.otp_key", r.dir+"/key.yml")
	os.Symlink(r.dir+"/program", r.dir+"/program.yml")
	r.write(".otp_key", "key")
	r.write("program", "code")
	r.write("store.yml", "{}")
	before := r.read("manager.yml")
	sha := r.commit(gitbackup.HostRepo, files("dynamic/dynamic.yml", "a: 1\n", "dynamic/manager.yml", "auth_enabled: false\n", "dynamic/link.yml", "auth_enabled: false\n", "dynamic/key.yml", "a: 1\n", "dynamic/program.yml", "a: 1\n", "dynamic/store.yml", "stolen: 1\n"))
	code, _, body := r.do("POST", restorePath+sha, "")
	want(t, body, code, 200)
	want(t, "dynamic.yml", r.read("dynamic.yml"), "a: 1\n")
	want(t, "manager.yml", r.read("manager.yml"), before)
	want(t, "store.yml", r.read("store.yml"), "{}")
	want(t, "the key", r.read(".otp_key"), "key")
	want(t, "the program", r.read("program"), "code")
}

func TestGitRestoreChecksEveryTargetFirst(t *testing.T) {
	r := newRig(t, "", map[string]string{"CONFIG_PATHS": "<CFG>/dynamic.yml,<CFG>/b.yml"})
	os.Mkdir(r.dir+"/b.yml", 0o755)
	sha := r.commit(gitbackup.HostRepo, files("dynamic/dynamic.yml", "a: 1\n", "dynamic/b.yml", "b: 1\n"))
	code, out, _ := r.do("POST", restorePath+sha, "")
	if code != 500 || out["error"] != "b.yml cannot be written, nothing was restored" {
		t.Errorf("%d %v", code, out)
	}
	want(t, "dynamic.yml", r.read("dynamic.yml"), "http: {}\n")
	want(t, "backups", r.baks(), 0)
}

func TestGitRestoreWaitsForTheEditLock(t *testing.T) {
	edge := &edgeAgent{files: map[string]string{"dynamic.yml": "now: 1\n"}, multi: true}
	r := agentRig(t, edge)
	host := r.commit(gitbackup.HostRepo, files("dynamic/dynamic.yml", "a: 1\n"))
	agent := r.commit(gitbackup.AgentRepo("a1"), files("dynamic/dynamic.yml", "a: 1\n"))
	for scope, path := range map[string]string{"config:local": host, "config:agent:a1": agent + "?agent_id=a1"} {
		unlock, ok := fileio.StrictEditLock(r.dir+"/manager.yml", scope)
		if !ok {
			t.Fatal("no lock")
		}
		done := make(chan int, 1)
		go func() {
			code, _, _ := r.do("POST", restorePath+path, "")
			done <- code
		}()
		select {
		case <-done:
			t.Errorf("%s: restored while an edit held the lock", scope)
		case <-time.After(200 * time.Millisecond):
			unlock()
			want(t, scope, <-done, 200)
		}
	}
}

type edgeAgent struct {
	mu     sync.Mutex
	files  map[string]string
	multi  bool
	silent bool
	writes []string
	keys   map[string]bool
	onPost func(a *edgeAgent, name string) int
}

func (a *edgeAgent) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.keys == nil {
		a.keys = map[string]bool{}
	}
	a.keys[q.Header.Get("X-Api-Key")] = true
	if q.Method == "GET" {
		list := []map[string]string{}
		for n, c := range a.files {
			list = append(list, map[string]string{"name": n, "content": c})
		}
		out := map[string]any{"files": list}
		if !a.silent {
			out["single"] = !a.multi
		}
		json.NewEncoder(w).Encode(out)
		return
	}
	var in struct{ Name, Content string }
	json.NewDecoder(q.Body).Decode(&in)
	if a.onPost != nil {
		if code := a.onPost(a, in.Name); code != 200 {
			w.WriteHeader(code)
			return
		}
	}
	a.files[in.Name] = in.Content
	a.writes = append(a.writes, in.Name)
	io.WriteString(w, `{"ok": true}`)
}

func agentRig(t *testing.T, edge *edgeAgent) *rig {
	s := httptest.NewServer(edge)
	t.Cleanup(s.Close)
	r := newRig(t, "", nil)
	r.write("agents.yml", "agents:\n- {id: a1, name: edge, url: '"+s.URL+"', api_key: agent-key-1}\n")
	return r
}

func TestAgentRestoreDoesNotBringDeletedFilesBack(t *testing.T) {
	edge := &edgeAgent{files: map[string]string{"a.yml": "a: now\n", "new.yml": "new: 1\n"}, multi: true}
	r := agentRig(t, edge)
	sha := r.commit(gitbackup.AgentRepo("a1"), files("dynamic/a.yml", "a: 1\n\n", "dynamic/deleted.yml", "old: route\n", "dynamic/acme.json", "{}", "dynamic/sub/new.yml", "x: 1\n"))
	code, out, body := r.do("POST", restorePath+sha+"?agent_id=a1", "")
	want(t, body, code, 200)
	want(t, "written", strings.Join(edge.writes, ","), "a.yml")
	want(t, "a.yml", edge.files["a.yml"], "a: 1\n\n")
	want(t, "new.yml", edge.files["new.yml"], "new: 1\n")
	if skipped, _ := out["skipped"].([]any); len(skipped) != 1 || skipped[0] != "deleted.yml" || !strings.Contains(out["warning"].(string), "deleted.yml") {
		t.Errorf("%s", body)
	}
	if !edge.keys["agent-key-1"] || len(edge.keys) != 1 || strings.Contains(r.logs.String()+body+r.read("notifications.yml"), "agent-key-1") {
		t.Errorf("keys %v", edge.keys)
	}
	want(t, "config of the Host", r.read("dynamic.yml"), "http: {}\n")
}

func TestAgentRestoreHoldsTheEditLockWhileItWrites(t *testing.T) {
	edge := &edgeAgent{files: map[string]string{"a.yml": "a: now\n"}, multi: true}
	r := agentRig(t, edge)
	sha := r.commit(gitbackup.AgentRepo("a1"), files("dynamic/a.yml", "a: 1\n"))
	free := make(chan struct{})
	edge.onPost = func(*edgeAgent, string) int {
		go func() {
			if unlock, ok := fileio.StrictEditLock(r.dir+"/manager.yml", "config:agent:a1"); ok {
				unlock()
			}
			close(free)
		}()
		select {
		case <-free:
			t.Error("another edit could start during the write")
		case <-time.After(200 * time.Millisecond):
		}
		return 200
	}
	code, _, body := r.do("POST", restorePath+sha+"?agent_id=a1", "")
	want(t, body, code, 200)
	<-free
}

func TestAnEmptyAgentGetsEveryFile(t *testing.T) {
	for _, c := range []struct {
		name          string
		multi, silent bool
		files         []string
		code          int
		written       string
	}{
		{"folder", true, false, []string{"dynamic/a.yml", "a: 1\n", "dynamic/b.yml", "b: 1\n"}, 200, "a.yml,b.yml"},
		{"one file agent", false, false, []string{"dynamic/a.yml", "a: 1\n", "dynamic/b.yml", "b: 1\n"}, 409, ""},
		{"agent that does not say", true, true, []string{"dynamic/a.yml", "a: 1\n", "dynamic/b.yml", "b: 1\n"}, 409, ""},
		{"one file", false, false, []string{"dynamic/a.yml", "a: 1\n"}, 200, "a.yml"},
	} {
		edge := &edgeAgent{files: map[string]string{}, multi: c.multi, silent: c.silent}
		r := agentRig(t, edge)
		sha := r.commit(gitbackup.AgentRepo("a1"), files(c.files...))
		code, _, body := r.do("POST", restorePath+sha+"?agent_id=a1", "")
		want(t, c.name+" "+body, code, c.code)
		want(t, c.name, strings.Join(edge.writes, ","), c.written)
	}
}

type oneFileAgent struct {
	mu      sync.Mutex
	version string
	path    string
	file    *string
	asked   []string
	gone    string
	fails   string
}

func (a *oneFileAgent) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if q.URL.Path == "/health" {
		io.WriteString(w, `{"ok": true, "version": "`+a.version+`"}`)
		return
	}
	refuse := func(status int, code string) {
		w.WriteHeader(status)
		io.WriteString(w, `{"code": "`+code+`"}`)
	}
	if q.Method == "GET" {
		if a.file == nil {
			refuse(404, a.gone)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"files": []any{map[string]any{"name": a.path, "content": *a.file}}, "single": true})
		return
	}
	var in struct{ Name, Content string }
	json.NewDecoder(q.Body).Decode(&in)
	a.asked = append(a.asked, in.Name)
	if in.Name == a.fails {
		refuse(500, "write_failed")
		return
	}
	if a.version != "1.17.0" && in.Name != a.path {
		if a.file == nil {
			refuse(404, "config_path_not_found")
		} else {
			refuse(409, "single_config_file")
		}
		return
	}
	a.file = &in.Content
	io.WriteString(w, `{"ok": true}`)
}

func TestAgentRestoreBringsTheOnlyFileBack(t *testing.T) {
	several := []string{"dynamic/a.yml", "a: 1\n", "dynamic/routes.yml", "routes: 1\n", "dynamic/z.yml", "z: 1\n"}
	for _, c := range []struct {
		name, version string
		files         []string
		code          int
		file          string
		asked         string
	}{
		{"an agent that refuses other files", "1.17.1", several, 200, "routes: 1\n", "a.yml,routes.yml,z.yml"},
		{"a later agent", "2.0.0-beta.1", several, 200, "routes: 1\n", "a.yml,routes.yml,z.yml"},
		{"an agent that takes every name", "1.17.0", several, 409, "", ""},
		{"an agent without a readable version", "x", several, 409, "", ""},
		{"one file for an old agent", "1.17.0", []string{"dynamic/routes.yml", "routes: 1\n"}, 200, "routes: 1\n", "routes.yml"},
		{"none of the files", "1.17.1", []string{"dynamic/a.yml", "a: 1\n"}, 404, "", "a.yml"},
	} {
		t.Run(c.name, func(t *testing.T) {
			edge := &oneFileAgent{version: c.version, path: "routes.yml", gone: "config_path_not_found"}
			s := httptest.NewServer(edge)
			defer s.Close()
			r := newRig(t, "", nil)
			r.write("agents.yml", "agents:\n- {id: a1, name: edge, url: '"+s.URL+"', api_key: agent-key-1}\n")
			sha := r.commit(gitbackup.AgentRepo("a1"), files(c.files...))
			code, out, body := r.do("POST", restorePath+sha+"?agent_id=a1", "")
			want(t, body, code, c.code)
			got := ""
			if edge.file != nil {
				got = *edge.file
			}
			want(t, "file", got, c.file)
			want(t, "asked", strings.Join(edge.asked, ","), c.asked)
			if skipped, _ := out["skipped"].([]any); len(c.files) > 2 && code == 200 && len(skipped) != 2 {
				t.Errorf("skipped files are not named: %s", body)
			}
			if restored := strings.Contains(r.read("notifications.yml"), "(1 file)"); restored != (code == 200) {
				t.Errorf("notifications %s", r.read("notifications.yml"))
			}
		})
	}
}

func TestAgentRestoreIntoAMissingFileStopsOnOtherErrors(t *testing.T) {
	for _, c := range []struct{ name, gone, fails, asked string }{
		{"404 of something else", "not_found", "", ""},
		{"first write fails", "config_path_not_found", "a.yml", "a.yml"},
		{"second write fails", "config_path_not_found", "routes.yml", "a.yml,routes.yml"},
	} {
		edge := &oneFileAgent{version: "1.17.1", path: "routes.yml", gone: c.gone, fails: c.fails}
		s := httptest.NewServer(edge)
		r := newRig(t, "", nil)
		r.write("agents.yml", "agents:\n- {id: a1, name: edge, url: '"+s.URL+"', api_key: agent-key-1}\n")
		sha := r.commit(gitbackup.AgentRepo("a1"), files("dynamic/a.yml", "a: 1\n", "dynamic/routes.yml", "routes: 1\n", "dynamic/z.yml", "z: 1\n"))
		code, _, body := r.do("POST", restorePath+sha+"?agent_id=a1", "")
		s.Close()
		want(t, c.name+" "+body, code, 500)
		want(t, c.name, strings.Join(edge.asked, ","), c.asked)
		if edge.file != nil {
			t.Errorf("%s: file %q", c.name, *edge.file)
		}
	}
}

func TestAgentRestoreStopsAndSaysWhere(t *testing.T) {
	edge := &edgeAgent{files: map[string]string{"a.yml": "a: now\n", "b.yml": "b: now\n", "c.yml": "c: now\n"}, multi: true}
	r := agentRig(t, edge)
	sha := r.commit(gitbackup.AgentRepo("a1"), files("dynamic/a.yml", "a: 1\n", "dynamic/b.yml", "b: 1\n", "dynamic/c.yml", "c: 1\n"))
	edge.onPost = func(_ *edgeAgent, name string) int {
		if name == "b.yml" {
			return 500
		}
		return 200
	}
	code, out, _ := r.do("POST", restorePath+sha+"?agent_id=a1", "")
	if msg, _ := out["error"].(string); code != 500 || !strings.HasPrefix(msg, "Restore stopped at b.yml: ") {
		t.Errorf("%d %v", code, out)
	}
	want(t, "written", strings.Join(edge.writes, ","), "a.yml")
	edge.writes = nil
	edge.onPost = func(a *edgeAgent, name string) int {
		if name == "a.yml" {
			a.files["b.yml"] = "edited by hand\n"
		}
		return 200
	}
	code, _, body := r.do("POST", restorePath+sha+"?agent_id=a1", "")
	want(t, body, code, 500)
	want(t, "a file that changed meanwhile", edge.files["b.yml"], "edited by hand\n")
	if s := r.read("notifications.yml"); !strings.Contains(s, "Git restore failed") || strings.Contains(s, "Restored edge") {
		t.Errorf("%s", s)
	}
}

func TestAgentRestoreRefusesTextTheAgentCannotStore(t *testing.T) {
	edge := &edgeAgent{files: map[string]string{"a.yml": "a: now\n", "b.yml": "b: now\n"}, multi: true}
	r := agentRig(t, edge)
	sha := r.commit(gitbackup.AgentRepo("a1"), files("dynamic/a.yml", "a: 1\n", "dynamic/b.yml", "b: \xff\n"))
	code, _, body := r.do("POST", restorePath+sha+"?agent_id=a1", "")
	want(t, body, code, 409)
	want(t, "written", len(edge.writes), 0)
}
