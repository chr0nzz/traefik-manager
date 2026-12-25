package agentrole

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/acmestore"
)

func madeUpStore(names ...string) string {
	var certs []map[string]any
	for _, name := range names {
		certs = append(certs, map[string]any{"domain": map[string]any{"main": name}, "key": "made-up-private-key"})
	}
	b, _ := json.Marshal(map[string]any{"le": map[string]any{"Account": map[string]any{"PrivateKey": "made-up-private-key"}, "Certificates": certs}})
	return string(b)
}

func selected(names ...string) string {
	var out []map[string]string
	for _, name := range names {
		out = append(out, map[string]string{"resolver": "le", "main": name})
	}
	b, _ := json.Marshal(map[string]any{"certs": out})
	return string(b)
}

func selectedCerts(names ...string) []acmestore.Wanted {
	var out []acmestore.Wanted
	for _, name := range names {
		out = append(out, acmestore.Wanted{Resolver: "le", Main: name})
	}
	return out
}

func withStores(t *testing.T, files map[string]string, more ...string) (*inside, string) {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for name, content := range files {
		path := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(name, ".json") {
			paths = append(paths, path)
		}
	}
	env := append(append([]string{}, more...), "ACME_JSON_PATH="+strings.Join(paths, ","), "RESTART_METHOD=poison-pill", "SIGNAL_FILE_PATH="+filepath.Join(dir, "signal"))
	return within(t, dir, env...), dir
}

func (a *inside) certStore() *certs { return a.certs.(*certs) }

func modeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestADeletedCertificateKeepsTheFileAndItsMode(t *testing.T) {
	a, dir := withStores(t, map[string]string{"acme.json": madeUpStore("a.test", "b.test")})
	path := filepath.Join(dir, "acme.json")
	os.Chmod(path, 0o640)
	before, _ := os.Stat(path)
	w := a.ask("POST", "/api/traefik/certs/delete", selected("a.test"), mainKey)
	var got struct {
		OK      bool
		Removed int
		Backup  string
	}
	json.Unmarshal(w.Body.Bytes(), &got)
	if w.Code != 200 || !got.OK || got.Removed != 1 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	after, _ := os.Stat(path)
	if !os.SameFile(before, after) || after.Mode().Perm() != 0o600 {
		t.Errorf("another file, or mode %v", after.Mode())
	}
	backup := filepath.Join(dir, "backups/backups", got.Backup)
	if modeOf(t, backup) != 0o600 || text(t, dir, "backups/backups/"+got.Backup) != madeUpStore("a.test", "b.test") {
		t.Error("the backup is not the old store with mode 0600")
	}
	_, at := splitBackupName(got.Backup)
	if d := time.Since(at); d < -5*time.Second || d > time.Minute {
		t.Errorf("the backup name is not UTC: %s", got.Backup)
	}
	if now := text(t, dir, "acme.json"); strings.Contains(now, "a.test") || !strings.Contains(now, "b.test") {
		t.Error(now)
	}
	if strings.Contains(a.out.String()+w.Body.String(), "made-up-private-key") {
		t.Error("a private key left the store")
	}
}

func TestBackupNamesAreUTCInEveryTimeZone(t *testing.T) {
	if os.Getenv("TZ") != "Asia/Tokyo" {
		child := exec.Command(os.Args[0], "-test.run", "^"+t.Name()+"$", "-test.v")
		child.Env = append(os.Environ(), "TZ=Asia/Tokyo")
		if out, err := child.CombinedOutput(); err != nil || !strings.Contains(string(out), "--- PASS: "+t.Name()) {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	if _, offset := time.Now().Zone(); offset != 9*3600 {
		t.Fatalf("the time zone was not used: %d", offset)
	}
	a, _ := withStores(t, map[string]string{"acme.json": madeUpStore("a.test")})
	w := a.ask("POST", "/api/traefik/certs/delete", selected("a.test"), mainKey)
	var got struct{ Backup string }
	json.Unmarshal(w.Body.Bytes(), &got)
	if _, at := splitBackupName(got.Backup); time.Since(at).Abs() > time.Minute {
		t.Errorf("%s", w.Body)
	}
}

func TestAnInvalidOrReadOnlySecondStoreChangesNothing(t *testing.T) {
	for name, spoil := range map[string]func(string){
		"broken":    func(p string) { os.WriteFile(p, []byte("{"), 0o600) },
		"not UTF-8": func(p string) { os.WriteFile(p, []byte("{\"a\":\"\xff\"}"), 0o600) },
		"a folder":  func(p string) { os.Remove(p); os.Mkdir(p, 0o755) },
		"a pipe":    func(p string) { os.Remove(p); syscall.Mkfifo(p, 0o600) },
		"read-only": func(p string) { os.Chmod(p, 0o400) },
	} {
		if name == "read-only" && os.Geteuid() == 0 {
			continue
		}
		dir := t.TempDir()
		one, two := filepath.Join(dir, "1.json"), filepath.Join(dir, "2.json")
		os.WriteFile(one, []byte(madeUpStore("a.test")), 0o600)
		os.WriteFile(two, []byte(madeUpStore("a.test")), 0o600)
		spoil(two)
		a := within(t, dir, "ACME_JSON_PATH="+one+","+two, "RESTART_METHOD=poison-pill", "SIGNAL_FILE_PATH="+filepath.Join(dir, "signal"))
		w := a.ask("POST", "/api/traefik/certs/delete", selected("a.test"), mainKey)
		if name == "a folder" {
			if w.Code != 200 {
				t.Errorf("%s holds no store and stops the others: %d %s", name, w.Code, w.Body)
			}
			continue
		}
		if w.Code < 400 || text(t, dir, "1.json") != madeUpStore("a.test") {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
		if _, err := os.Stat(filepath.Join(dir, "signal")); err == nil {
			t.Errorf("%s: restarted", name)
		}
	}
}

func TestDeletesAtTheSameTimeKeepBoth(t *testing.T) {
	a, dir := withStores(t, map[string]string{"acme.json": madeUpStore("a.test", "b.test", "c.test")})
	var wg sync.WaitGroup
	for _, name := range []string{"a.test", "b.test"} {
		wg.Go(func() {
			if w := a.ask("POST", "/api/traefik/certs/delete", selected(name), mainKey); w.Code != 200 {
				t.Errorf("%s: %d %s", name, w.Code, w.Body)
			}
		})
	}
	wg.Wait()
	if now := text(t, dir, "acme.json"); strings.Contains(now, "a.test") || strings.Contains(now, "b.test") || !strings.Contains(now, "c.test") {
		t.Error(now)
	}
	if list, _ := filepath.Glob(filepath.Join(dir, "backups/backups/*.bak")); len(list) != 2 {
		t.Errorf("%v", list)
	}
}

func TestAStoreTraefikChangedIsPlannedAgain(t *testing.T) {
	a, dir := withStores(t, map[string]string{"acme.json": madeUpStore("a.test")})
	s, path := a.certStore(), filepath.Join(dir, "acme.json")
	pick := selectedCerts("a.test")
	plan, err := planRemoval(path, pick)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(path, []byte(madeUpStore("a.test", "renewed.test")), 0o600)
	if _, err := s.commit(plan, "acme.json"); !changedMeanwhile(err) || !strings.Contains(text(t, dir, "acme.json"), "renewed.test") {
		t.Fatalf("a changed store was written over: %v", err)
	}
	if n, saved, err := s.apply(plan, "acme.json", pick); n != 1 || saved == "" || err != nil {
		t.Fatalf("%d %q %v", n, saved, err)
	}
	if now := text(t, dir, "acme.json"); strings.Contains(now, `"a.test"`) || !strings.Contains(now, "renewed.test") {
		t.Error(now)
	}
}

func TestARemovalThatStopsHalfwaySaysSo(t *testing.T) {
	dir := t.TempDir()
	one, two := filepath.Join(dir, "1.json"), filepath.Join(dir, "2.json")
	for _, p := range []string{one, two} {
		os.WriteFile(p, []byte(madeUpStore("a.test")), 0o600)
	}
	a := within(t, dir, "ACME_JSON_PATH="+one+","+two, "RESTART_METHOD=poison-pill", "SIGNAL_FILE_PATH="+filepath.Join(dir, "signal"))
	at := time.Now().Truncate(time.Second).Add(990 * time.Millisecond)
	a.certStore().store.Now = func() time.Time { return at }
	lay(t, dir, map[string]string{"backups/backups/2.json." + at.UTC().Format(backupTime) + ".bak": ""})
	w := a.ask("POST", "/api/traefik/certs/delete", selected("a.test"), mainKey)
	body := w.Body.String()
	if w.Code != 500 || codeOf(w) != "certs_partial" || !strings.Contains(body, `"removed":1`) || !strings.Contains(body, `"partial":true`) || !strings.Contains(body, `"restarted":true`) {
		t.Fatalf("%d %s", w.Code, body)
	}
	if items, _ := a.events.since(0); len(items) != 1 || items[0].Kind != "certs" {
		t.Errorf("%+v", items)
	}
}

func TestARestoredStoreIsWrittenInPlace(t *testing.T) {
	a, dir := withStores(t, map[string]string{"acme.json": madeUpStore("now.test", "more.test"), "backups/backups/acme.json" + oldBackup: madeUpStore("old.test")})
	path := filepath.Join(dir, "acme.json")
	before, _ := os.Stat(path)
	if w := a.ask("POST", "/api/restore/acme.json"+oldBackup, "", mainKey); w.Code != 200 || !strings.Contains(w.Body.String(), `"restarted":true`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	after, _ := os.Stat(path)
	if !os.SameFile(before, after) || after.Mode().Perm() != 0o600 || text(t, dir, "acme.json") != madeUpStore("old.test") {
		t.Error("not written in place, or another content or mode")
	}
	list, _ := filepath.Glob(filepath.Join(dir, "backups/backups/acme.json.*.bak"))
	saved := 0
	for _, p := range list {
		if b, _ := os.ReadFile(p); string(b) == madeUpStore("now.test", "more.test") && modeOf(t, p) == 0o600 {
			saved++
		}
	}
	if saved != 1 {
		t.Errorf("the replaced store was not saved once with mode 0600: %v", list)
	}
}

func TestABackupThatIsNoStoreIsNeverRestored(t *testing.T) {
	for _, bad := range []string{"{", "[]", "null", `"x"`, "le: {}", "{} {}", "{\"a\":\"\xff\"}", "\xef\xbb\xbf{}"} {
		a, dir := withStores(t, map[string]string{"acme.json": madeUpStore("now.test"), "backups/backups/acme.json" + oldBackup: bad})
		expect(t, a.ask("POST", "/api/restore/acme.json"+oldBackup, "", mainKey), 400, "backup_not_json")
		list, _ := os.ReadDir(filepath.Join(dir, "backups/backups"))
		if text(t, dir, "acme.json") != madeUpStore("now.test") || len(list) != 1 {
			t.Errorf("%q changed something", bad)
		}
		if a.restart.(*restart).limits.all != nil {
			t.Errorf("%q used up a restart", bad)
		}
	}
}

func TestNoBackupNoRestore(t *testing.T) {
	a, dir := withStores(t, map[string]string{"acme.json": madeUpStore("now.test")})
	os.WriteFile(filepath.Join(dir, "backups"), nil, 0o600)
	w := httptest.NewRecorder()
	a.certStore().restoreStore(w, &call{Request: httptest.NewRequest("POST", "/", nil)}, filepath.Join(dir, "acme.json"), []byte(madeUpStore("old.test")))
	expect(t, w, http.StatusInternalServerError, "backup_failed_nothing_restored")
	if text(t, dir, "acme.json") != madeUpStore("now.test") {
		t.Error("restored without a backup")
	}
	if items, _ := a.events.since(0); len(items) != 1 || items[0].Kind != "backup" {
		t.Errorf("%+v", items)
	}
	if len(a.restart.(*restart).limits.all) != 0 {
		t.Error("a failed restore used up a restart")
	}
}

func TestCertificateChangesShareTheRestartLimit(t *testing.T) {
	a, _ := withStores(t, map[string]string{"acme.json": madeUpStore("a.test", "b.test"), "backups/backups/acme.json" + oldBackup: "{}"}, "TMA_RESTART_LIMIT=1")
	if w := a.ask("POST", "/api/traefik/certs/delete", selected("a.test"), mainKey); w.Code != 200 {
		t.Fatal(w.Body)
	}
	for _, path := range []string{"/api/traefik/certs/delete", "/api/restore/acme.json" + oldBackup, "/api/static/restart"} {
		expect(t, a.ask("POST", path, selected("b.test"), mainKey), 429, "restart_rate_limited")
	}
}

func TestStoresThatCannotBeReadAreNamed(t *testing.T) {
	dir := t.TempDir()
	pipe, big := filepath.Join(dir, "pipe.json"), filepath.Join(dir, "big.json")
	syscall.Mkfifo(pipe, 0o600)
	os.WriteFile(big, nil, 0o600)
	os.Truncate(big, 33<<20)
	a := within(t, dir, "ACME_JSON_PATH="+pipe+","+big, "RESTART_METHOD=poison-pill")
	begin := time.Now()
	body := a.ask("GET", "/api/traefik/certs", "", mainKey).Body.String()
	if !strings.Contains(body, "not found at "+pipe) || !strings.Contains(body, "big.json is too large") || time.Since(begin) > 5*time.Second {
		t.Error(body)
	}
	if body := a.ask("GET", "/api/traefik/certs/status", "", mainKey).Body.String(); !strings.Contains(body, fmt.Sprintf(`"paths":[%q]`, big)) {
		t.Error(body)
	}
}

func TestAnEmptyNameSelectsNothing(t *testing.T) {
	store := `{"le":{"Certificates":[{"key":"x"},{"domain":{"main":""}},{"domain":{"main":"a.test"}}]}}`
	a, dir := withStores(t, map[string]string{"acme.json": store})
	expect(t, a.ask("POST", "/api/traefik/certs/delete", selected(""), mainKey), 404, "no_matching_cert")
	if text(t, dir, "acme.json") != store {
		t.Error("certificates without a name were removed")
	}
}

func TestStoreChangesWaitForTheLock(t *testing.T) {
	for path, body := range map[string]string{"/api/traefik/certs/delete": selected("a.test"), "/api/restore/acme.json" + oldBackup: ""} {
		old := madeUpStore("a.test", "b.test")
		a, dir := withStores(t, map[string]string{"acme.json": old, "backups/backups/acme.json" + oldBackup: "{}"})
		unlock := a.certStore().lock()
		done := make(chan int, 1)
		go func() { done <- a.ask("POST", path, body, mainKey).Code }()
		select {
		case code := <-done:
			t.Errorf("%s did not wait: %d", path, code)
			unlock()
			continue
		case <-time.After(300 * time.Millisecond):
		}
		if text(t, dir, "acme.json") != old {
			t.Errorf("%s wrote without the lock", path)
		}
		unlock()
		if code := <-done; code != 200 {
			t.Errorf("%s: %d", path, code)
		}
	}
}
