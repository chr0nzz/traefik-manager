package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const storeText = `{"le":{"Certificates":[]}}`

func targetsApp(t *testing.T) (*App, string) {
	t.Helper()
	dir := t.TempDir()
	a := &App{cfg: &Config{ConfigPath: dir, BackupDir: t.TempDir(), ACMEJSONPath: filepath.Join(dir, "store.yml") + "," + filepath.Join(dir, "acme.json"), RestartMethod: "poison-pill", SignalFilePath: filepath.Join(t.TempDir(), "sig")}}
	for name, text := range map[string]string{"store.yml": storeText, "acme.json": storeText, "routes.yml": "http: {}\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return a, dir
}

func send(a *App, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	a.router(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

func keptStores(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{"store.yml", "acme.json"} {
		if got, _ := os.ReadFile(filepath.Join(dir, name)); string(got) != storeText {
			t.Fatalf("%s changed: %q", name, got)
		}
	}
}

func TestOnlyListedConfigFilesAreEditedOrRestored(t *testing.T) {
	a, dir := targetsApp(t)
	route := `{"content":"http:\n  routers:\n    x:\n      rule: PathPrefix('/')\n      service: s\n  services:\n    s:\n      loadBalancer:\n        servers:\n          - url: http://a\n"}`
	for _, name := range []string{"acme.json", "store.yml", "notes.txt", "missing.yml"} {
		if rec := send(a, "POST", "/api/routes/"+name+"::x/raw", route); rec.Code != http.StatusBadRequest {
			t.Fatalf("raw save %s: %d %s", name, rec.Code, rec.Body)
		}
		if rec := send(a, "GET", "/api/routes/"+name+"::x/raw", ""); rec.Code != http.StatusBadRequest {
			t.Fatalf("raw read %s: %d", name, rec.Code)
		}
	}
	if rec := send(a, "POST", "/api/configs", `{"name":"store.yml","content":"http: {}"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("save: %d", rec.Code)
	}
	if rec := send(a, "POST", "/api/routes/routes.yml::x/raw", route); rec.Code != http.StatusOK {
		t.Fatalf("raw save: %d %s", rec.Code, rec.Body)
	}
	keptStores(t, dir)
	for _, name := range []string{"notes.txt", "missing.yml"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Fatalf("%s was made", name)
		}
	}
}

func TestAStoreBackupMustHoldAStore(t *testing.T) {
	a, dir := targetsApp(t)
	os.MkdirAll(a.backupDir(), 0o755)
	for i, text := range []string{"not json", "[]", "null", `"text"`, "5"} {
		name := "acme.json.20260101_00000" + string(rune('0'+i)) + ".bak"
		os.WriteFile(filepath.Join(a.backupDir(), name), []byte(text), 0o600)
		if rec := send(a, "POST", "/api/restore/"+name, ""); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", text, rec.Code, rec.Body)
		}
	}
	keptStores(t, dir)
	outside := filepath.Join(t.TempDir(), "outside")
	os.WriteFile(outside, []byte("http: {}"), 0o600)
	link := filepath.Join(a.backupDir(), "routes.yml.20260101_000000.bak")
	os.Symlink(outside, link)
	if rec := send(a, "POST", "/api/restore/routes.yml.20260101_000000.bak", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("link: %d", rec.Code)
	}
	if rec := send(a, "POST", "/api/backup/delete/routes.yml.20260101_000000.bak", ""); rec.Code != http.StatusOK {
		t.Fatalf("delete: %d", rec.Code)
	}
	if _, err := os.Lstat(link); err == nil {
		t.Fatal("the link is still there")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal(err)
	}
}

func TestACommitRestoresPlainConfigFilesOnly(t *testing.T) {
	a, dir := targetsApp(t)
	repo := a.gitRepoDir()
	os.MkdirAll(filepath.Join(repo, "dynamic"), 0o755)
	os.WriteFile(filepath.Join(repo, "dynamic", "store.yml"), []byte("http: {}\n"), 0o600)
	os.WriteFile(filepath.Join(repo, "dynamic", "routes.yml"), []byte("tcp: {}\n"), 0o600)
	os.Symlink("other.yml", filepath.Join(repo, "dynamic", "linked.yml"))
	os.WriteFile(filepath.Join(repo, "dynamic", "shared.yml"), []byte("udp: {}\n"), 0o600)
	shared := filepath.Join(t.TempDir(), "shared.yml")
	os.WriteFile(shared, []byte("http: {}\n"), 0o600)
	os.Symlink(shared, filepath.Join(dir, "shared.yml"))
	var sha string
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@localhost", "commit", "-qm", "x"}, {"rev-parse", "HEAD"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		sha = strings.TrimSpace(string(out))
	}
	rec := send(a, "POST", "/api/backup/git/restore/"+sha, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"skipped":["linked.yml","store.yml"]`) {
		t.Fatalf("names: %s", rec.Body)
	}
	if st, err := os.Lstat(filepath.Join(dir, "shared.yml")); err != nil || !st.Mode().IsRegular() {
		t.Fatalf("still a link: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "shared.yml")); strings.TrimSpace(string(got)) != "udp: {}" {
		t.Fatalf("restored: %q", got)
	}
	if got, _ := os.ReadFile(shared); string(got) != "http: {}\n" {
		t.Fatalf("the file elsewhere changed: %q", got)
	}
	keptStores(t, dir)
	if got, _ := os.ReadFile(filepath.Join(dir, "routes.yml")); string(got) != "tcp: {}\n" && string(got) != "tcp: {}" {
		t.Fatalf("routes.yml: %q", got)
	}
	if _, err := os.Lstat(filepath.Join(dir, "linked.yml")); err == nil {
		t.Fatal("a link of the commit was restored")
	}
}

func TestABackupTakesThePlaceOfALinkButNotOfAPrivateFile(t *testing.T) {
	a, dir := targetsApp(t)
	os.MkdirAll(a.backupDir(), 0o755)
	shared := filepath.Join(t.TempDir(), "shared.yml")
	keys := filepath.Join(a.cfg.BackupDir, "api_keys.json")
	for link, target := range map[string]string{"shared.yml": shared, "keys.yml": keys, "certs.yml": filepath.Join(dir, "acme.json")} {
		if link != "certs.yml" {
			os.WriteFile(target, []byte("kept"), 0o600)
		}
		os.Symlink(target, filepath.Join(dir, link))
		name := link + ".20260101_000000.bak"
		os.WriteFile(filepath.Join(a.backupDir(), name), []byte("http: {}\n"), 0o600)
		want := http.StatusBadRequest
		if link == "shared.yml" {
			want = http.StatusOK
		}
		if rec := send(a, "POST", "/api/restore/"+name, ""); rec.Code != want {
			t.Fatalf("%s: %d %s", link, rec.Code, rec.Body)
		}
	}
	keptStores(t, dir)
	if got, _ := os.ReadFile(keys); string(got) != "kept" {
		t.Fatalf("keys: %q", got)
	}
	if got, _ := os.ReadFile(shared); string(got) != "kept" {
		t.Fatalf("the file elsewhere changed: %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "shared.yml")); string(got) != "http: {}\n" {
		t.Fatalf("restored: %q", got)
	}
	if st, _ := os.Lstat(filepath.Join(dir, "shared.yml")); !st.Mode().IsRegular() {
		t.Fatal("still a link")
	}
}

func TestAFileIsOverwrittenInPlaceButNotThroughALink(t *testing.T) {
	dir := t.TempDir()
	file, link, folder := filepath.Join(dir, "a.yml"), filepath.Join(dir, "link.yml"), filepath.Join(dir, "folder.yml")
	os.WriteFile(file, []byte("a longer text"), 0o600)
	os.Symlink(file, link)
	os.MkdirAll(filepath.Join(folder, "x"), 0o755)
	if err := overwrite(link, []byte("b")); err == nil {
		t.Fatal("written through a link")
	}
	if err := atomicWrite(folder, []byte("b")); err == nil {
		t.Fatal("a folder was written")
	}
	if got, _ := os.ReadFile(file); string(got) != "a longer text" {
		t.Fatalf("changed: %q", got)
	}
	if err := overwrite(file, []byte("b")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); string(got) != "b" {
		t.Fatalf("got %q", got)
	}
}
