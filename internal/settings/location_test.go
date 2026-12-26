package settings

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestOnlyOnePlaceDecidesTheFileNames(t *testing.T) {
	name := regexp.MustCompile(`"(/app/config/)?(manager|agents|dashboard|notifications|templates)\.(yml|json)"`)
	lists := map[string]bool{"settings/paths.go": true, "launcher/trusted.go": true, "i18n/filename.go": true, "ownfile/v1form/v1form.go": true}
	for _, root := range []string{"..", "../../cmd"} {
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			rel := strings.TrimPrefix(filepath.ToSlash(path), "../")
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || lists[rel] ||
				strings.HasPrefix(rel, "viewtest/") || strings.HasPrefix(rel, "agentcorpus/") || strings.Contains(rel, "corpus") {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for i, line := range strings.Split(string(b), "\n") {
				if name.MatchString(line) {
					t.Errorf("%s:%d names the file itself, use DefaultPath or OwnFile: %s", rel, i+1, strings.TrimSpace(line))
				}
			}
			return nil
		})
	}
}

func TestBothNamesOfTheOwnFilesAreProtected(t *testing.T) {
	dir := t.TempDir()
	for _, used := range []string{"manager.yml", "manager.json", "other.json"} {
		e := PathEnv{SettingsPath: filepath.Join(dir, used), AppDir: t.TempDir(), Getenv: func(string) string { return "" }}
		for _, name := range append([]string{"manager"}, OwnNames...) {
			for _, end := range []string{".yml", ".json", ".yml.before-json", ".json.before-json", ".json.tmp.1.7", ".json.corrupt-1"} {
				if !e.IsOwnState(filepath.Join(dir, name+end)) {
					t.Errorf("with %s in use: %s%s can be read and written", used, name, end)
				}
			}
		}
	}
}
