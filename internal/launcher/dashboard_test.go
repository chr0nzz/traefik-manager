package launcher

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheDashboardFileIsConvertedAtTheStart(t *testing.T) {
	for name, c := range map[string]struct {
		content string
		stored  string
		backup  bool
		log     string
	}{
		"yaml":   {"custom_groups: [{name: :x}]\n", "{\n  \"custom_groups\": [\n    {\n      \"name\": \":x\"\n    }\n  ]\n}\n", true, "Kept the old"},
		"broken": {"custom_groups: [\n", "custom_groups: [\n", false, "Could not store"},
	} {
		dir := t.TempDir()
		t.Setenv("SETTINGS_PATH", filepath.Join(dir, "manager.yml"))
		file := filepath.Join(dir, "dashboard.yml")
		os.WriteFile(file, []byte(c.content), 0o644)
		var logs bytes.Buffer
		handlers := goHandlers(&Config{AppDir: t.TempDir()}, log.New(&logs, "", 0)).handlers
		if handlers["dashboard_config_post"] == nil || handlers["api_htpasswd"] == nil {
			t.Fatal("handlers are not registered")
		}
		got, _ := os.ReadFile(file)
		_, err := os.Stat(file + ".before-json")
		if string(got) != c.stored || (err == nil) != c.backup || !strings.Contains(logs.String(), c.log) {
			t.Errorf("%s: %q, backup %v, log %q", name, got, err == nil, logs.String())
		}
	}
}
