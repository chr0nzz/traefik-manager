package configpaths

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type globCase struct {
	Tree  []map[string]string `json:"tree"`
	Found map[string][]string `json:"found"`
}

func globCases(t *testing.T) []globCase {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "glob.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var cases []globCase
	if err := json.NewDecoder(zr).Decode(&cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

func TestScanFindsWhatPythonFinds(t *testing.T) {
	patterns, found, bad := 0, 0, 0
	for _, c := range globCases(t) {
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range c.Tree {
			switch {
			case e["dir"] != "":
				err = os.MkdirAll(root+"/"+e["dir"], 0o755)
			case e["file"] != "":
				if p := root + "/" + e["file"]; !isDir(p) {
					err = os.WriteFile(p, nil, 0o644)
				}
			default:
				if _, there := os.Lstat(root + "/" + e["link"]); there != nil {
					err = os.Symlink(root+"/"+e["to"], root+"/"+e["link"])
				}
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		t.Chdir(root)
		for pattern, want := range c.Found {
			patterns++
			got, ok := Current(env(map[string]string{"CONFIG_DIR": strings.ReplaceAll(pattern, "<T>", root), "SETTINGS_PATH": "/none/manager.yml"}))
			for i := range got.Paths {
				got.Paths[i] = strings.ReplaceAll(got.Paths[i], root, "<T>")
			}
			if len(want) == 0 {
				want = []string{join(pattern, "dynamic.yml")}
			} else {
				found++
			}
			if !ok || !slices.Equal(got.Paths, want) {
				if bad++; bad <= 15 {
					t.Errorf("%q on %v:\n got %q\nwant %q", pattern, c.Tree, got.Paths, want)
				}
			}
		}
	}
	if patterns < 7000 || found < 1000 || bad > 0 {
		t.Errorf("%d of %d patterns differ, %d with files", bad, patterns, found)
	}
}

func TestALinkLoopListsEachFileOnce(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "sub", "deep"), 0o755)
	os.WriteFile(filepath.Join(dir, "a.yml"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "sub", "deep", "b.yml"), nil, 0o644)
	os.Symlink(dir, filepath.Join(dir, "sub", "up"))
	os.Symlink("deep", filepath.Join(dir, "sub", "again"))
	got, ok := Current(env(map[string]string{"CONFIG_DIR": dir}))
	want := []string{dir + "/a.yml", dir + "/sub/again/b.yml", dir + "/sub/deep/b.yml"}
	if !ok || !slices.Equal(got.Paths, want) {
		t.Fatalf("%v %v", got.Paths, ok)
	}
}

func TestLinksThatMultiplyEndSoonAndAreNotGivenAsWhole(t *testing.T) {
	dir := t.TempDir()
	name := func(i int) string { return filepath.Join(dir, "d"+string(rune('A'+i))) }
	for i := range 40 {
		os.Mkdir(name(i), 0o755)
		for _, n := range []string{"x", "y", "z"} {
			if i > 0 {
				os.Symlink(name(i-1), filepath.Join(name(i), n))
			}
		}
	}
	start := time.Now()
	if _, ok := Current(env(map[string]string{"CONFIG_DIR": dir})); ok {
		t.Error("a list that is not whole is given as whole")
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("took %v", d)
	}
}
