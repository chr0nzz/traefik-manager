package agentrole

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/acmestore"
	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routes"
)

const (
	keptRoute = "# mine\nhttp:\n  routers:\n    keep:\n      rule: Host(`keep.example.test`) # why\n      service: keep\n  services:\n    keep:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.1:80\n"
	oldBackup = ".20250101_000000.bak"
	private   = "PRIVATE-CONTENT"
)

func lay(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func text(t *testing.T, parts ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(parts...))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func names(dir string) []string {
	entries, _ := os.ReadDir(dir)
	out := []string{}
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func body(kv ...any) string {
	m := map[string]any{}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func (a *inside) saveConfig(name, content string) *httptest.ResponseRecorder {
	return a.ask("POST", "/api/configs", body("name", name, "content", content), mainKey)
}

func (a *inside) saveRaw(id, content string, more ...any) *httptest.ResponseRecorder {
	return a.ask("POST", "/api/routes/"+id+"/raw", body(append([]any{"content", content}, more...)...), mainKey)
}

func expect(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status || codeOf(w) != code {
		t.Fatalf("%d %s, want %d %q", w.Code, w.Body, status, code)
	}
}

type listing struct {
	Files      []configFile
	Single     bool
	Unreadable []struct{ Name, Code, Error string }
}

func (a *inside) listed(t *testing.T) listing {
	t.Helper()
	w := a.ask("GET", "/api/configs", "", mainKey)
	var l listing
	if err := json.Unmarshal(w.Body.Bytes(), &l); err != nil || w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return l
}

func TestLinksOnlyLeadToConfigFiles(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{
		"acme/acme.json": `{"x":"` + private + `"}`, "acme/store.yml": private, "config/real.yml": keptRoute, "shared/ok.yaml": keptRoute,
		"other/passwd": private, "other/key.pem": private, "backups/api_keys.json": "[]", "backups/backups/old.yml": private, "backups/git-repo/x.yml": private,
	})
	a := within(t, dir, "ACME_JSON_PATH="+filepath.Join(dir, "acme/acme.json")+","+filepath.Join(dir, "acme/store.yml"))
	bad := map[string]string{"direct": "acme/acme.json", "named": "acme/store.yml", "passwd": "other/passwd", "pem": "other/key.pem", "keys": "backups/api_keys.json",
		"backup": "backups/backups/old.yml", "clone": "backups/git-repo/x.yml", "nowhere": "other/none.yml"}
	for name, target := range bad {
		if err := os.Symlink(filepath.Join(dir, target), filepath.Join(dir, "config", name+".yml")); err != nil {
			t.Fatal(err)
		}
		lay(t, dir, map[string]string{"backups/backups/" + name + ".yml" + oldBackup: "http: {}\n"})
	}
	os.Symlink(filepath.Join(dir, "shared/ok.yaml"), filepath.Join(dir, "config", "good.yml"))
	os.Symlink("good.yml", filepath.Join(dir, "config", "twice.yml"))

	l := a.listed(t)
	var read, missed []string
	for _, f := range l.Files {
		read = append(read, f.Name)
	}
	for _, f := range l.Unreadable {
		missed = append(missed, strings.TrimSuffix(f.Name, ".yml"))
		if f.Code != "file_unreadable" || !strings.Contains(f.Error, "it is a link to a file") {
			t.Errorf("%s has no reason: %+v", f.Name, f)
		}
	}
	if !slices.Equal(read, []string{"good.yml", "real.yml", "twice.yml"}) || len(missed) != len(bad) {
		t.Fatalf("read %v, not read %v", read, missed)
	}
	for name, target := range bad {
		if !slices.Contains(missed, name) {
			t.Errorf("%s is left out silently", name)
		}
		if w := a.saveConfig(name+".yml", "http: {}\n"); w.Code != 409 || codeOf(w) != "write_failed" {
			t.Errorf("save through %s: %d %s", name, w.Code, w.Body)
		}
		if w := a.ask("POST", "/api/restore/"+name+".yml"+oldBackup, "", mainKey); w.Code != 409 || codeOf(w) != "restore_failed" {
			t.Errorf("restore through %s: %d %s", name, w.Code, w.Body)
		}
		if w := a.saveRaw(name+".yml::keep", keptRoute); w.Code != 409 {
			t.Errorf("raw save through %s: %d %s", name, w.Code, w.Body)
		}
		if w := a.ask("GET", "/api/routes/"+name+".yml::keep/raw", "", mainKey); w.Code == 200 || strings.Contains(w.Body.String(), private) {
			t.Errorf("raw read through %s: %d %s", name, w.Code, w.Body)
		}
		if to, _ := os.Readlink(filepath.Join(dir, "config", name+".yml")); to != filepath.Join(dir, target) {
			t.Errorf("%s now leads to %q", name, to)
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "other/none.yml")); err == nil {
		t.Error("a file was made where a link leads nowhere")
	}
	for _, name := range []string{"acme/store.yml", "other/passwd", "other/key.pem", "backups/backups/old.yml", "backups/git-repo/x.yml"} {
		if got := text(t, dir, name); got != private {
			t.Errorf("%s holds %q", name, got)
		}
	}
	if w := a.ask("POST", "/api/backup/create", "", mainKey); w.Code != 500 || !strings.Contains(w.Body.String(), "passwd.yml") || !strings.Contains(w.Body.String(), "named.yml") {
		t.Errorf("backup: %d %s", w.Code, w.Body)
	}
	for _, name := range names(filepath.Join(dir, "backups/backups")) {
		if name != "old.yml" && strings.Contains(text(t, dir, "backups/backups", name), private) {
			t.Errorf("%s holds a file that is no config file", name)
		}
	}
	if w := a.saveConfig("twice.yml", "http: {}\n"); w.Code != 200 || text(t, dir, "shared/ok.yaml") != "http: {}\n" {
		t.Errorf("save through a good link: %d %s", w.Code, w.Body)
	}
	if to, _ := os.Readlink(filepath.Join(dir, "config/twice.yml")); to != "good.yml" {
		t.Errorf("the link is gone: %q", to)
	}
}

func TestPipesAndLargeFilesAreListedAndKept(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"config/ok.yml": keptRoute, "backups/backups/x": ""})
	large := filepath.Join(dir, "config/large.yml")
	os.WriteFile(large, nil, 0o644)
	os.Truncate(large, maxConfigFile+1)
	static, bak := filepath.Join(dir, "traefik.yml"), filepath.Join(dir, "backups/backups/ok.yml"+oldBackup)
	for _, path := range []string{filepath.Join(dir, "config/pipe.yml"), static, bak} {
		if err := syscall.Mkfifo(path, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := within(t, dir, "STATIC_CONFIG_PATH="+static)
	done := make(chan struct{})
	go func() {
		defer close(done)
		l := a.listed(t)
		if len(l.Files) != 1 || len(l.Unreadable) != 2 || l.Unreadable[0].Name != "large.yml" || l.Unreadable[1].Name != "pipe.yml" {
			t.Errorf("%+v", l.Unreadable)
		}
		for _, name := range []string{"pipe.yml", "large.yml"} {
			if w := a.saveConfig(name, "http: {}\n"); w.Code != 500 || codeOf(w) != "backup_failed_nothing_written" {
				t.Errorf("save over %s: %d %s", name, w.Code, w.Body)
			}
		}
		if w := a.ask("GET", "/api/static", "", mainKey); codeOf(w) != "static_config_unreadable" {
			t.Errorf("static: %d %s", w.Code, w.Body)
		}
		if w := a.ask("GET", "/api/traefik/plugins", "", mainKey); codeOf(w) != "static_config_unreadable" {
			t.Errorf("plugins: %d %s", w.Code, w.Body)
		}
		if w := a.ask("POST", "/api/static", body("content", "a: 1\n"), mainKey); codeOf(w) != "backup_failed_nothing_written" {
			t.Errorf("static save: %d %s", w.Code, w.Body)
		}
		if w := a.ask("POST", "/api/restore/ok.yml"+oldBackup, "", mainKey); codeOf(w) != "backup_unreadable" {
			t.Errorf("restore: %d %s", w.Code, w.Body)
		}
		if w := a.ask("GET", "/api/routes/keep/raw", "", mainKey); w.Code != 200 {
			t.Errorf("raw: %d %s", w.Code, w.Body)
		}
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("a pipe blocks the agent")
	}
	if info, err := os.Stat(large); err != nil || info.Size() != maxConfigFile+1 || text(t, dir, "config/ok.yml") != keptRoute {
		t.Errorf("a file changed: %v %v", info, err)
	}
}

func TestATooLargeSaveIsRefused(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"config/ok.yml": keptRoute, "backups/backups/ok.yml" + oldBackup: strings.Repeat("#", maxConfigFile+1)})
	a := within(t, dir, "TMA_MAX_BODY_MB=64")
	expect(t, a.saveConfig("ok.yml", strings.Repeat("#", maxConfigFile+1)), 413, "write_failed")
	expect(t, a.ask("POST", "/api/restore/ok.yml"+oldBackup, "", mainKey), 413, "restore_failed")
	if text(t, dir, "config/ok.yml") != keptRoute || len(names(filepath.Join(dir, "backups/backups"))) != 1 {
		t.Error("something was written")
	}
}

type meddling struct {
	backupsArea
	times int
	work  func()
}

func (m *meddling) before(was *fileio.Content, name string) error {
	err := m.backupsArea.before(was, name)
	if m.times > 0 {
		m.times--
		m.work()
	}
	return err
}

func TestAFileChangedDuringTheSaveIsNotLost(t *testing.T) {
	for _, times := range []int{1, writeAttempts} {
		dir := t.TempDir()
		lay(t, dir, map[string]string{"config/x.yml": "a: 0\n"})
		a := within(t, dir)
		n := 0
		a.backups = &meddling{a.backups, times, func() {
			n++
			lay(t, dir, map[string]string{"config/x.yml": fmt.Sprintf("other: %d\n", n)})
		}}
		w := a.saveConfig("x.yml", "a: 1\n")
		saved := ""
		for _, name := range names(filepath.Join(dir, "backups/backups")) {
			saved += text(t, dir, "backups/backups", name)
		}
		if times == 1 {
			if w.Code != 200 || text(t, dir, "config/x.yml") != "a: 1\n" || !strings.Contains(saved, "other: 1") {
				t.Errorf("one change: %d %s, saved %q", w.Code, w.Body, saved)
			}
			continue
		}
		if w.Code != 409 || text(t, dir, "config/x.yml") != fmt.Sprintf("other: %d\n", writeAttempts) {
			t.Errorf("always changing: %d %s, now %q", w.Code, w.Body, text(t, dir, "config/x.yml"))
		}
	}
}

func TestSavesLeaveNothingInTheConfigFolder(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"config/x.yml": keptRoute, "config/traefik.yml": "a: 1\n", "backups/backups/x.yml" + oldBackup: keptRoute})
	a := within(t, dir, "STATIC_CONFIG_PATH="+filepath.Join(dir, "config/traefik.yml"))
	for i, w := range []*httptest.ResponseRecorder{a.saveConfig("x.yml", keptRoute+"# more\n"), a.saveRaw("keep", strings.Replace(keptRoute, "# mine\n", "", 1)),
		a.ask("POST", "/api/static", body("content", "a: 2\n"), mainKey), a.ask("POST", "/api/restore/x.yml"+oldBackup, "", mainKey), a.ask("POST", "/api/backup/create", "", mainKey)} {
		if w.Code != 200 {
			t.Fatalf("%d: %d %s", i, w.Code, w.Body)
		}
	}
	if got := names(filepath.Join(dir, "config")); !slices.Equal(got, []string{"traefik.yml", "x.yml"}) {
		t.Errorf("the config folder holds %v", got)
	}
}

func TestParallelSavesKeepOneWholeFile(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"config/x.yml": ""})
	a := within(t, dir, "TMA_RATE_LIMIT=0")
	content := func(i int) string {
		return strings.Repeat(fmt.Sprintf("k%d: v\n", i), 1) + strings.Repeat("# x\n", 2000*i)
	}
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			if w := a.saveConfig("x.yml", content(i)); w.Code != 200 {
				t.Errorf("%d %s", w.Code, w.Body)
			}
		})
		wg.Go(func() { a.listed(t) })
	}
	wg.Wait()
	got := text(t, dir, "config/x.yml")
	if !slices.ContainsFunc([]int{0, 1, 2, 3}, func(i int) bool { return got == content(i) }) {
		t.Errorf("a mixed file of %d bytes", len(got))
	}
	if n := len(names(filepath.Join(dir, "backups/backups"))); n != 4 {
		t.Errorf("%d backups", n)
	}
}

func startIn(t *testing.T, dir, prepare string, extra ...string) *running {
	t.Helper()
	port := freePort(t)
	r := &running{t: t, url: "http://127.0.0.1:" + port, dir: dir, out: &safeBuffer{}, done: make(chan struct{})}
	r.cmd = exec.Command("/bin/sh", "-c", prepare, program(t, "v2"))
	r.cmd.Dir = dir
	r.cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=/dev/null", "TMA_API_KEY=" + mainKey, "TMA_PORT=" + port,
		"CONFIG_PATH=" + filepath.Join(dir, "config"), "BACKUP_DIR=" + filepath.Join(dir, "backups"), "TRAEFIK_API_URL=http://127.0.0.1:1"}, extra...)
	r.cmd.Stderr = r.out
	if err := r.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { r.cmd.Wait(); close(r.done) }()
	t.Cleanup(func() { r.cmd.Process.Kill(); <-r.done })
	for range 200 {
		if reached(r.url + "/health") {
			return r
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the agent did not start: %s", r.out)
	return nil
}

func TestAFullDiskKeepsTheOldFile(t *testing.T) {
	dir := t.TempDir()
	small, large := "a: 1\n", "a: 2\n"+strings.Repeat("# filling\n", 2000)
	lay(t, dir, map[string]string{"config/x.yml": small, "config/large.yml": large, "fixed/traefik.yml": small})
	if os.Geteuid() != 0 {
		os.Chmod(filepath.Join(dir, "fixed"), 0o555)
		t.Cleanup(func() { os.Chmod(filepath.Join(dir, "fixed"), 0o755) })
	}
	r := startIn(t, dir, `ulimit -f 4 && exec "$0"`, "STATIC_CONFIG_PATH="+filepath.Join(dir, "fixed/traefik.yml"))
	if a := r.main("POST", "/api/configs", body("name", "x.yml", "content", large)); a.status != 500 || field(t, a.body, "code") != "write_failed" {
		t.Errorf("a new file that does not fit: %+v", a)
	}
	if a := r.main("POST", "/api/configs", body("name", "large.yml", "content", small)); a.status != 500 || field(t, a.body, "code") != "backup_failed_nothing_written" {
		t.Errorf("a backup that does not fit: %+v", a)
	}
	if a := r.main("POST", "/api/static", body("content", large)); a.status != 500 || field(t, a.body, "code") != "write_failed" {
		t.Errorf("written in place: %+v", a)
	}
	if text(t, dir, "config/x.yml") != small || text(t, dir, "config/large.yml") != large || text(t, dir, "fixed/traefik.yml") != small {
		t.Errorf("a file was damaged: %q %q", text(t, dir, "config/x.yml"), text(t, dir, "fixed/traefik.yml"))
	}
	if got := names(filepath.Join(dir, "config")); !slices.Equal(got, []string{"large.yml", "x.yml"}) {
		t.Errorf("left behind: %v", got)
	}
	for _, name := range names(filepath.Join(dir, "backups/backups")) {
		if strings.HasPrefix(name, "large.yml") {
			t.Errorf("half a backup: %s", name)
		}
	}
}

func TestABindMountedFileIsWrittenInPlace(t *testing.T) {
	if err := exec.Command("unshare", "-rm", "true").Run(); err != nil {
		t.Skip("no user namespaces here")
	}
	dir := t.TempDir()
	lay(t, dir, map[string]string{"real/routes.yml": keptRoute, "config/routes.yml": "", "config/other.yml": "a: 1\n"})
	r := startIn(t, dir, `exec unshare -rm /bin/sh -c 'mount --bind real/routes.yml config/routes.yml && exec "$0"' "$0"`)
	if a := r.main("POST", "/api/configs", body("name", "routes.yml", "content", keptRoute+"# saved\n")); a.status != 200 {
		t.Fatalf("%+v %s", a, r.out)
	}
	if text(t, dir, "real/routes.yml") != keptRoute+"# saved\n" {
		t.Error("the mounted file was not written")
	}
	if a := r.main("POST", "/api/routes/keep/raw", body("content", strings.Replace(keptRoute, "10.0.0.1", "10.0.0.2", 1))); a.status != 200 {
		t.Fatalf("%+v", a)
	}
	if got := text(t, dir, "real/routes.yml"); !strings.Contains(got, "10.0.0.2") || !strings.Contains(got, "# saved") {
		t.Errorf("raw save:\n%s", got)
	}
	if got := names(filepath.Join(dir, "config")); !slices.Equal(got, []string{"other.yml", "routes.yml"}) {
		t.Errorf("the watched folder holds %v", got)
	}
}

func TestOneConfigFileTakesOnlyItsOwnName(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"config/routes.yml": keptRoute, "config/other.yml": keptRoute, "backups/backups/other.yml" + oldBackup: "http: {}\n", "backups/backups/routes.yml" + oldBackup: "http: {}\n"})
	path := filepath.Join(dir, "config/routes.yml")
	a := within(t, dir)
	a.cfg.ConfigPath = path
	for _, name := range []string{"dynamic.yml", "other.yml", "", "ROUTES.yml", "../routes.yml", "/etc/routes.yml", "routes.yml/", "routes.yml\x00", "%72outes.yml"} {
		w := a.saveConfig(name, "http: {}\n")
		expect(t, w, 409, "single_config_file")
		if !strings.Contains(w.Body.String(), `"file":"routes.yml"`) {
			t.Errorf("%s", w.Body)
		}
	}
	expect(t, a.ask("GET", "/api/routes/other.yml::keep/raw", "", mainKey), 409, "single_config_file")
	expect(t, a.saveRaw("other.yml::keep", keptRoute), 409, "single_config_file")
	expect(t, a.ask("POST", "/api/restore/other.yml"+oldBackup, "", mainKey), 400, "no_config_match")
	if text(t, path) != keptRoute || text(t, dir, "config/other.yml") != keptRoute || len(names(filepath.Join(dir, "backups/backups"))) != 2 || len(names(filepath.Join(dir, "config"))) != 2 {
		t.Fatal("a refused request changed something")
	}
	if l := a.listed(t); !l.Single || len(l.Files) != 1 || l.Files[0].Name != "routes.yml" {
		t.Errorf("%+v", l)
	}
	expect(t, a.saveRaw("routes.yml::keep", strings.Replace(keptRoute, "keep.example", "moved.example", 1)), 200, "")
	if !strings.Contains(text(t, path), "moved.example") {
		t.Error("the raw save went elsewhere")
	}
	expect(t, a.ask("POST", "/api/restore/routes.yml"+oldBackup, "", mainKey), 200, "")
	if text(t, path) != "http: {}\n" {
		t.Error("the restore went elsewhere")
	}
	os.Remove(path)
	expect(t, a.saveConfig("other.yml", "http: {}\n"), 404, "config_path_not_found")
	expect(t, a.saveConfig("routes.yml", "http: {}\n"), 200, "")
}

func TestAnUnreadableFileIsListedAndNeverReplaced(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	dir := t.TempDir()
	lay(t, dir, map[string]string{"config/dynamic.yml": keptRoute, "config/locked.yml": keptRoute, "backups/backups/locked.yml" + oldBackup: "http: {}\n"})
	locked := filepath.Join(dir, "config/locked.yml")
	os.Chmod(locked, 0o200)
	a := within(t, dir)
	server := httptest.NewServer(a)
	defer server.Close()
	client := agentcfg.Client{Reach: reach.NewClient(func(string) string { return "" }), Agent: &agentcfg.Agent{ID: "a1", Name: "edge", URL: server.URL, APIKey: mainKey}}
	l, ok := client.List(t.Context(), routes.NewBudget())
	if !ok || len(l.Files) != 1 || l.Files[0][0] != "dynamic.yml" || !l.Known || l.Single {
		t.Fatalf("a v2 host reads %+v %v", l, ok)
	}
	if err := client.Write(t.Context(), routes.AgentWrite{Name: "locked.yml", Content: "http: {}\n"}, nil); err == nil {
		t.Error("a v2 host that takes the file for a missing one replaces it")
	}
	expect(t, a.saveConfig("locked.yml", "http: {}\n"), 500, "backup_failed_nothing_written")
	expect(t, a.ask("POST", "/api/restore/locked.yml"+oldBackup, "", mainKey), 500, "backup_failed_nothing_restored")
	expect(t, a.saveRaw("locked.yml::keep", keptRoute), 409, "raw_file_unreadable")
	expect(t, a.saveConfig("new.yml", "http: {}\n"), 200, "")
	if u := a.listed(t).Unreadable; len(u) != 1 || u[0].Name != "locked.yml" || !strings.Contains(u[0].Error, "permission denied") {
		t.Errorf("%+v", u)
	}
	os.Chmod(locked, 0o600)
	if text(t, locked) != keptRoute {
		t.Error("the file was replaced")
	}
	expect(t, a.saveConfig("locked.yml", "http: {}\n"), 200, "")
	if l := a.listed(t); len(l.Unreadable) != 0 {
		t.Errorf("%+v", l.Unreadable)
	}
	if strings.Contains(a.ask("GET", "/api/configs", "", mainKey).Body.String(), "unreadable") {
		t.Error("the list differs from v1 without a reason")
	}
}

func TestCreateBackupNamesEveryFileItMissed(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"config/ok.yml": "a: 1\n", "other/secret": private})
	for i := range missedShown + 2 {
		os.Symlink(filepath.Join(dir, "other/secret"), filepath.Join(dir, "config", fmt.Sprintf("bad%02d.yml", i)))
	}
	a := within(t, dir)
	w := a.ask("POST", "/api/backup/create", "", mainKey)
	expect(t, w, 500, "backup_failed")
	for _, want := range []string{"1 of 13 files saved", "bad00.yml", "bad09.yml", "and 2 more"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("%q is missing in %s", want, w.Body)
		}
	}
	if got := names(filepath.Join(dir, "backups/backups")); len(got) != 1 || !strings.HasPrefix(got[0], "ok.yml.") {
		t.Errorf("%v", got)
	}
}

func TestBackupsKeepModeNameAndUTCTime(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"config/x.yml": "a: 1\n"})
	path := filepath.Join(dir, "config/x.yml")
	os.Chmod(path, 0o640)
	a := within(t, dir)
	a.backups.(*backups).now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	expect(t, a.saveConfig("x.yml", "a: 2\n"), 200, "")
	bak := filepath.Join(dir, "backups/backups/x.yml.20260102_030405.bak")
	for _, p := range []string{path, bak} {
		if info, err := os.Stat(p); err != nil || info.Mode().Perm() != 0o640 {
			t.Errorf("%s: %v %v", p, info, err)
		}
	}
	os.Remove(path)
	expect(t, a.ask("POST", "/api/restore/"+filepath.Base(bak), "", mainKey), 200, "")
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o640 || text(t, path) != "a: 1\n" {
		t.Errorf("a file that came back: %v %v", info, err)
	}
	if utcNow().Location() != time.UTC {
		t.Error("backup names are not in UTC")
	}
	was, err := a.readContent(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", ".", "..", "a/b", `a\b`, "a..b", "a\x00"} {
		if a.backups.before(was, name) == nil {
			t.Errorf("a backup called %q", name)
		}
	}
}

func TestDeletingABackupStaysInItsFolder(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"config/x.yml": "a: 1\n", "backups/keep.bak": "x", "backups/backups/x.yml" + oldBackup: "x"})
	os.Symlink(filepath.Join(dir, "config/x.yml"), filepath.Join(dir, "backups/backups/link.bak"))
	a := within(t, dir)
	for _, name := range []string{"..%2Fkeep.bak", "..%5Ckeep.bak", "x.yml", "", "%2E%2E", "x%00.bak"} {
		expect(t, a.ask("POST", "/api/backup/delete/"+name, "", mainKey), 400, "invalid_file_name")
	}
	expect(t, a.ask("POST", "/api/restore/link.bak", "", mainKey), 404, "backup_unreadable")
	expect(t, a.ask("POST", "/api/backup/delete/link.bak", "", mainKey), 200, "")
	if text(t, dir, "config/x.yml") != "a: 1\n" || text(t, dir, "backups/keep.bak") != "x" {
		t.Error("a file outside the folder is gone")
	}
}

func TestRestoringAStoreGoesToTheCertificates(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"acme/acme.json": "{}", "backups/backups/acme.json" + oldBackup: `{"old":{}}`})
	a := within(t, dir, "ACME_JSON_PATH="+filepath.Join(dir, "acme/acme.json"))
	area := &fakeCerts{certsArea: a.certs}
	a.certs = area
	a.ask("POST", "/api/restore/acme.json"+oldBackup, "", mainKey)
	if area.path != filepath.Join(dir, "acme/acme.json") || string(area.data) != `{"old":{}}` || text(t, dir, "acme/acme.json") != "{}" {
		t.Errorf("%q %q", area.path, area.data)
	}
	if acmestore.BackupKeys(a.stores())[area.path] != "acme.json" {
		t.Error("key")
	}
}

type fakeCerts struct {
	certsArea
	path string
	data []byte
}

func (f *fakeCerts) restoreStore(w http.ResponseWriter, c *call, path string, data []byte) {
	f.path, f.data = path, data
	reply(w, map[string]any{"ok": true})
}

func reached(url string) bool {
	resp, err := http.Get(url)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

func TestABackupOfTwoStoresIsNotGuessed(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"one/acme.json": "{}", "two/acme.json": "{}", "backups/backups/acme.json" + oldBackup: "{}"})
	a := within(t, dir, "ACME_JSON_PATH="+filepath.Join(dir, "one/acme.json")+","+filepath.Join(dir, "two/acme.json"))
	expect(t, a.ask("POST", "/api/restore/acme.json"+oldBackup, "", mainKey), 409, "acme_store_ambiguous")
}

func TestAStoreIsKnownThroughALink(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"real/store.yml": private})
	os.Symlink(filepath.Join(dir, "real/store.yml"), filepath.Join(dir, "acme.yml"))
	a := within(t, dir, "ACME_JSON_PATH="+filepath.Join(dir, "acme.yml"))
	os.Symlink(filepath.Join(dir, "real/store.yml"), filepath.Join(dir, "config/x.yml"))
	if l := a.listed(t); len(l.Files) != 0 || len(l.Unreadable) != 1 {
		t.Errorf("%+v", l)
	}
}
