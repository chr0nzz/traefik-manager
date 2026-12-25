package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func keyCall(a *App, method, path, key, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("X-Api-Key", key)
	rec := httptest.NewRecorder()
	a.authMiddleware(http.HandlerFunc(a.router)).ServeHTTP(rec, req)
	return rec
}

func keyApp(t *testing.T, dir string) *App {
	t.Helper()
	a := &App{cfg: &Config{APIKey: "main-key", BackupDir: dir}, keys: newKeyStore(dir)}
	t.Cleanup(func() { settleKeyStore(a.keys) })
	return a
}

func TestAKeyFileThatCannotBeReadIsKept(t *testing.T) {
	dir := t.TempDir()
	id, raw, err := newKeyStore(dir).create("phone")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "api_keys.json")
	before, _ := os.ReadFile(path)
	if err := os.Rename(path, path+".kept"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	a := keyApp(t, dir)
	if rec := keyCall(a, "GET", "/api/keys", raw, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("extra key: %d", rec.Code)
	}
	for _, c := range [][3]string{{"GET", "/api/keys", ""}, {"POST", "/api/keys", `{"name":"new"}`}, {"DELETE", "/api/keys/" + id, ""}} {
		rec := keyCall(a, c[0], c[1], "main-key", c[2])
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "keys_unreadable") {
			t.Fatalf("%s %s: %d %s", c[0], c[1], rec.Code, rec.Body)
		}
	}
	a.keys.saveLastUsed()
	if st, err := os.Stat(path); err != nil || !st.IsDir() {
		t.Fatalf("the file was replaced: %v", err)
	}
	os.Remove(path)
	os.Rename(path+".kept", path)
	if rec := keyCall(a, "GET", "/api/keys", "main-key", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), id) {
		t.Fatalf("after the repair: %d %s", rec.Code, rec.Body)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatal("the file changed")
	}
	if rec := keyCall(a, "GET", "/api/keys", raw, ""); rec.Code != http.StatusOK {
		t.Fatalf("extra key after the repair: %d", rec.Code)
	}
}

func TestAKeyIsOnlyGoneOrMadeWhenTheFileSaysSo(t *testing.T) {
	dir := t.TempDir()
	a := keyApp(t, dir)
	id, raw, err := a.keys.create("phone")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "api_keys.json")
	os.Rename(path, path+".kept")
	if err := os.MkdirAll(filepath.Join(path, "busy"), 0o700); err != nil {
		t.Fatal(err)
	}
	if rec := keyCall(a, "DELETE", "/api/keys/"+id, "main-key", ""); rec.Code != http.StatusInternalServerError {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if rec := keyCall(a, "POST", "/api/keys", "main-key", `{"name":"new"}`); rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), `"key"`) {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if n := len(a.keys.current()); n != 1 || !a.keys.validate(raw) {
		t.Fatalf("%d keys", n)
	}
	os.RemoveAll(path)
	os.Rename(path+".kept", path)
	if rec := keyCall(a, "DELETE", "/api/keys/"+id, "main-key", ""); rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if a.keys.validate(raw) || newKeyStore(dir).validate(raw) {
		t.Fatal("the deleted key works")
	}
}

func TestOnlyTheMainKeyChangesKeys(t *testing.T) {
	a := keyApp(t, t.TempDir())
	id, raw, err := a.keys.create("extra")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range [][3]string{{"POST", "/api/keys", `{"name":"new"}`}, {"DELETE", "/api/keys/" + id, ""}} {
		rec := keyCall(a, c[0], c[1], raw, c[2])
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "main_key_required") {
			t.Fatalf("%s: %d %s", c[0], rec.Code, rec.Body)
		}
	}
	if rec := keyCall(a, "GET", "/api/keys", raw, ""); rec.Code != http.StatusOK {
		t.Fatalf("list: %d", rec.Code)
	}
	if rec := keyCall(a, "POST", "/api/keys", "main-key", `{"name":"new"}`); rec.Code != http.StatusOK {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if rec := keyCall(a, "DELETE", "/api/keys/"+id, "main-key", ""); rec.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
}

func lockedKeyFile(t *testing.T) (*App, string, string, []byte) {
	t.Helper()
	dir := t.TempDir()
	_, raw, err := newKeyStore(dir).create("phone")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "api_keys.json")
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(path)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return keyApp(t, dir), path, raw, text
}

func TestExtraKeysWorkAgainWithoutARestart(t *testing.T) {
	a, path, raw, text := lockedKeyFile(t)
	ask := func(key string) int { return keyCall(a, "GET", "/api/keys", key, "").Code }
	due := func() { a.keys.tried = time.Now().Add(-keyFileRetry) }
	os.Remove(path)
	for _, part := range [][]byte{nil, text[:len(text)/2]} {
		if part != nil {
			os.WriteFile(path, part, 0o600)
		}
		due()
		if got := ask(raw); got != http.StatusUnauthorized {
			t.Fatalf("before the file is whole: %d", got)
		}
		if got, _ := os.ReadFile(path); string(got) != string(part) {
			t.Fatalf("the file changed: %q", got)
		}
	}
	os.WriteFile(path, text, 0o600)
	due()
	if got := ask("wrong"); got != http.StatusUnauthorized {
		t.Fatalf("wrong key: %d", got)
	}
	if got := ask(raw); got != http.StatusOK {
		t.Fatalf("extra key: %d", got)
	}
}

func TestTheKeyFileIsTriedOnceInAFewSeconds(t *testing.T) {
	a, path, raw, text := lockedKeyFile(t)
	first := time.Now().Add(-keyFileRetry / 2)
	a.keys.tried = first
	os.Remove(path)
	os.WriteFile(path, text, 0o600)
	var all sync.WaitGroup
	for range 50 {
		all.Go(func() {
			if a.keys.validate("wrong") || a.keys.validate(raw) {
				t.Error("tried too soon")
			}
		})
	}
	all.Wait()
	if !a.keys.tried.Equal(first) {
		t.Fatal("wrong keys moved the next try")
	}
	a.keys.tried = first.Add(-keyFileRetry)
	for range 50 {
		all.Go(func() {
			a.keys.validate("wrong")
			if !a.keys.validate(raw) {
				t.Error("the extra key does not work")
			}
		})
	}
	all.Wait()
}
