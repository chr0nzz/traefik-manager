package pypath

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRealpathMatchesPython(t *testing.T) {
	raw, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Tree  [][]string `json:"tree"`
		Cases []struct {
			Query string `json:"query"`
			Want  string `json:"want"`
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
			err = os.Mkdir(p, 0o755)
		case "file":
			err = os.WriteFile(p, nil, 0o644)
		default:
			err = os.Symlink(strings.ReplaceAll(e[2], "<R>", root), p)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(v.Cases) < 20 {
		t.Fatalf("only %d cases", len(v.Cases))
	}
	for _, c := range v.Cases {
		got := Realpath(root + "/" + c.Query)
		if strings.HasPrefix(got, root) {
			got = "<R>" + strings.TrimPrefix(got, root)
		}
		if got != c.Want {
			t.Errorf("%s: got %q want %q", c.Query, got, c.Want)
		}
	}
}
