package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

func TestSavedPathProblemMatchesV1(t *testing.T) {
	raw, err := os.ReadFile("testdata/paths.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Tree  [][]string `json:"tree"`
		Cases []struct {
			Kind  string `json:"kind"`
			Value string `json:"value"`
			Text  string `json:"text"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range v.Tree {
		p := filepath.Join(root, e[1])
		switch e[0] {
		case "dir":
			err = os.MkdirAll(p, 0o755)
		case "file":
			err = os.WriteFile(p, nil, 0o644)
		default:
			err = os.Symlink(e[2], p)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	env := PathEnv{SettingsPath: filepath.Join(root, "config", "manager.yml"), BackupDir: filepath.Join(root, "backups"),
		AppDir: filepath.Join(root, "app"), Getenv: func(string) string { return "" }}
	problems := 0
	for _, c := range v.Cases {
		spec := SavedPathProblem(c.Kind, strings.ReplaceAll(c.Value, "<R>", root), env)
		got := ""
		if spec != nil {
			problems++
			got = strings.ReplaceAll(i18n.Render(spec, nil), root, "<R>")
		}
		if got != c.Text {
			t.Errorf("%s %q: got %q want %q", c.Kind, c.Value, got, c.Text)
		}
	}
	if problems < 20 {
		t.Fatalf("only %d refusals", problems)
	}
}

func TestSavedPathMatchingTheEnvIsAccepted(t *testing.T) {
	env := PathEnv{SettingsPath: "/x/manager.yml", AppDir: "/app", Getenv: func(k string) string {
		if k == "STATIC_CONFIG_PATH" {
			return " /proc/self/environ "
		}
		return ""
	}}
	if SavedPathProblem("static", "/proc/self/environ", env) != nil {
		t.Error("the env value must be accepted")
	}
	if SavedPathProblem("log", "/proc/self/environ", env) == nil {
		t.Error("only the matching kind's env value is accepted")
	}
}
