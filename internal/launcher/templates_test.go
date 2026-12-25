package launcher

import (
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"
)

func TestTemplatesBecomeJSONAtTheStart(t *testing.T) {
	const old = "templates:\n- {id: a, name: one, yaml: 'x: 1'}\n"
	const broken = "templates: [\n"
	for _, text := range []string{old, broken} {
		dir := t.TempDir()
		t.Setenv("SETTINGS_PATH", filepath.Join(dir, "manager.yml"))
		path := filepath.Join(dir, "templates.yml")
		os.WriteFile(path, []byte(text), 0o644)
		goHandlers(&Config{AppDir: t.TempDir()}, log.New(io.Discard, "", 0))
		got, _ := os.ReadFile(path)
		kept, _ := os.ReadFile(path + ".before-json")
		if text == broken {
			if string(got) != broken || len(kept) != 0 {
				t.Errorf("a broken file became %q, kept %q", got, kept)
			}
			continue
		}
		st, _ := os.Stat(path)
		if !json.Valid(got) || string(kept) != old || st.Mode().Perm() != 0o600 {
			t.Errorf("%q mode %o, kept %q", got, st.Mode().Perm(), kept)
		}
	}
}
