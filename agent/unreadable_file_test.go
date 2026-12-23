package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAConfigFileThatCannotBeReadIsNotReplaced(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	dir, backups := t.TempDir(), t.TempDir()
	path := filepath.Join(dir, "dynamic.yml")
	if err := os.WriteFile(path, []byte("http: {routers: {a: {}}}\n"), 0o200); err != nil {
		t.Fatal(err)
	}
	a := &App{cfg: &Config{ConfigPath: dir, BackupDir: backups}}
	post := func(name string) int {
		w := httptest.NewRecorder()
		a.configsWriteHandler(w, httptest.NewRequest("POST", "/api/configs", strings.NewReader(`{"name": "`+name+`", "content": "http: {}"}`)))
		return w.Code
	}
	if code := post("dynamic.yml"); code != 500 {
		t.Errorf("answered %d", code)
	}
	os.Chmod(path, 0o600)
	if b, _ := os.ReadFile(path); string(b) != "http: {routers: {a: {}}}\n" {
		t.Errorf("the file was replaced: %q", b)
	}
	if code := post("new.yml"); code != 200 {
		t.Errorf("a new file answered %d", code)
	}
	if code := post("dynamic.yml"); code != 200 {
		t.Errorf("a readable file answered %d", code)
	}
}
