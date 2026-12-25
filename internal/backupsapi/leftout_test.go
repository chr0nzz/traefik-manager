package backupsapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
)

func leftNames(out map[string]any) string {
	list, _ := out["skipped"].([]any)
	names := []string{}
	for _, v := range list {
		names = append(names, v.(string))
	}
	slices.Sort(names)
	return strings.Join(names, " ")
}

func has(t *testing.T, out map[string]any, parts ...string) {
	t.Helper()
	text, _ := out["warning"].(string)
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%q is not in the warning %q", part, text)
		}
	}
}

func TestAHostPushSaysWhatItLeftOut(t *testing.T) {
	m := newRemote(t)
	r := newRig(t, "git_backup_enabled: true\ngit_backup_repo: "+m.url+"\n", map[string]string{
		"CONFIG_PATHS": "<CFG>/dynamic.yml,<CFG>/manager.yml,<CFG>/store.yml,<CFG>/manager.yml.before-json-1", "ACME_JSON_PATH": "<CFG>/store.yml"})
	r.write("manager.yml.before-json-1", "password_hash: PRIVATE\n")
	r.write("store.yml", `{"le": {"Certificates": [{"key": "PRIVATE"}]}}`)
	code, out, body := r.do("POST", "/api/backup/git/push", "")
	want(t, body, code, 200)
	want(t, "names", leftNames(out), "manager.yml manager.yml.before-json-1 store.yml")
	has(t, out, "Not pushed: ", "manager.yml holds Traefik Manager's own settings", "store.yml is a certificate store")
	if strings.Contains(body, r.dir) || strings.Contains(body, "PRIVATE") {
		t.Errorf("a path or a secret in %s", body)
	}
	want(t, "tree", m.tree("main"), "dynamic/dynamic.yml")
	os.Remove(r.dir + "/store.yml")
	os.Remove(r.dir + "/manager.yml.before-json-1")
	r.write("dynamic.yml", "a: 2\n")
	_, out, _ = r.do("POST", "/api/backup/git/push", "")
	want(t, "only the files that are there", leftNames(out), "manager.yml")
}

func TestAPushWithEverythingSaysNothing(t *testing.T) {
	m := newRemote(t)
	r := newRig(t, "git_backup_enabled: true\ngit_backup_repo: "+m.url+"\n", nil)
	_, out, body := r.do("POST", "/api/backup/git/push", "")
	if want(t, body, out["ok"], true); len(out) != 1 {
		t.Errorf("%s", body)
	}
}

func TestAnAgentPushSaysWhatItLeftOut(t *testing.T) {
	m := newRemote(t)
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path != "/api/configs" {
			w.WriteHeader(404)
			return
		}
		io.WriteString(w, `{"files": [{"name": "a.yml", "content": "a: 1\n"}, {"name": "<b>.txt", "content": "x"}, {"name": "null.yml", "content": null}],
			"unreadable": [{"name": "linked.yml", "code": "link_owner", "error": "linked.yml was not used: the link l belongs to another user (id 7)", "params": {"file": "linked.yml", "link": "l", "uid": 7}}, {"name": "c.yml"}]}`)
	}))
	defer agent.Close()
	r := newRig(t, "git_backup_enabled: true\ngit_backup_repo: "+m.url+"\n", nil)
	r.write("agents.yml", "agents:\n- {id: a1, name: Edge, url: '"+agent.URL+"', api_key: k, git_host_backup: true}\n")
	code, out, body := r.do("POST", "/api/backup/git/push?agent_id=a1", "")
	want(t, body, code, 200)
	want(t, "names", leftNames(out), "<b>.txt c.yml linked.yml null.yml")
	has(t, out, "<b>.txt is not a .yml, .yaml or .toml file", "the link l belongs to another user (id 7)", "null.yml could not be read by the agent", "c.yml: Could not read this file")
}

func TestARestoreSaysWhatItLeftOut(t *testing.T) {
	r := newRig(t, "", map[string]string{"CONFIG_PATHS": "<CFG>/dynamic.yml,<CFG>/b.yml,<CFG>/manager.yml"})
	r.write("b.yml", "b: now\n")
	sha := r.commit(gitbackup.HostRepo, files("dynamic/dynamic.yml", "a: 1\n", "dynamic/b.yml", " \n", "dynamic/old.yml", "o: 1\n",
		"dynamic/manager.yml", "auth_enabled: false\n", "dynamic/README.md", "x", "static/traefik.yml", "api: {}\n"))
	code, out, body := r.do("POST", restorePath+sha, "")
	want(t, body, code, 200)
	want(t, "names", leftNames(out), "b.yml manager.yml old.yml traefik.yml")
	has(t, out, "These files were not restored from git commit "+sha[:8], "b.yml, manager.yml, old.yml, traefik.yml")
	want(t, "b.yml", r.read("b.yml"), "b: now\n")
	if _, err := os.Stat(r.dir + "/old.yml"); err == nil {
		t.Error("a deleted file came back")
	}
	bad := r.commit(gitbackup.HostRepo, files("dynamic/dynamic.yml", "a: [\n", "dynamic/old.yml", "o: 1\n"))
	_, out, _ = r.do("POST", restorePath+bad, "")
	if text, _ := out["warning"].(string); strings.Count(text, "\n") != 1 || !strings.Contains(text, "dynamic.yml") || !strings.Contains(text, "old.yml") {
		t.Errorf("both warnings are needed: %q", text)
	}
	all := r.commit(gitbackup.HostRepo, files("dynamic/dynamic.yml", "a: 1\n"))
	if _, out, body = r.do("POST", restorePath+all, ""); len(out) != 1 {
		t.Errorf("nothing was left out: %s", body)
	}
}
