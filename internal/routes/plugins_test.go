package routes

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestStaticPluginsSayWhatIsWrongWithAFile(t *testing.T) {
	const plugins = "experimental: {plugins: {b: {moduleName: x/y, version: 1.0}}}\n"
	dir := t.TempDir()
	pipe := filepath.Join(dir, "pipe.yml")
	syscall.Mkfifo(pipe, 0o600)
	for name, c := range map[string]struct{ text, want string }{
		"pipe.yml":    {"", "it cannot be opened as a file"},
		"gone.yml":    {"", "it cannot be opened as a file"},
		"bytes.yml":   {"a: \xff\n", "the file is not UTF-8 text"},
		"control.yml": {"a: 1\nb: \x01\n", "line 2: character U+0001 is not allowed"},
		"large.yml":   {"a: 1\n#" + strings.Repeat("x", MaxFileBytes), TooLarge},
		"bomb.yml":    {laughs(9), TooLarge},
		"twice.yml":   {plugins + "a: 1\na: 2\n", "line 3: the key \"a\" is given twice"},
		"bom.yml":     {"\ufeff" + plugins, ""},
		"deep.yml":    {plugins + "a: " + strings.Repeat("[", 200) + strings.Repeat("]", 200) + "\n", ""},
		"tag.yml":     {plugins + "a: !x y\n", ""},
	} {
		p := filepath.Join(dir, name)
		if c.text != "" {
			os.WriteFile(p, []byte(c.text), 0o600)
		}
		list, problem := StaticPlugins(p)
		if problem != c.want || len(list) != 1 && c.want == "" {
			t.Errorf("%s: %v %q, want %q", name, list, problem, c.want)
		}
	}
}

func TestStaticPluginsKeepsAnAnchoredTrue(t *testing.T) {
	p := filepath.Join(t.TempDir(), "traefik.yml")
	os.WriteFile(p, []byte("experimental:\n  plugins:\n    b: {settings: &x true}\n    a: {settings: *x}\n"), 0o600)
	list, err := StaticPlugins(p)
	if err != "" || len(list) != 2 || list[0].(map[string]any)["name"] != "b" || list[0].(map[string]any)["settings"] != true || list[1].(map[string]any)["settings"] != true {
		t.Errorf("%v %v", list, err)
	}
}
