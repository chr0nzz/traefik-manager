package configpaths

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func env(m map[string]string) Env {
	return Env{Lookup: func(k string) (string, bool) { v, ok := m[k]; return v, ok }, AppDir: "/app"}
}

func TestSingleAndListForms(t *testing.T) {
	for _, c := range []struct {
		env  map[string]string
		want []string
		ok   bool
	}{
		{map[string]string{}, []string{"/app/config/dynamic.yml"}, true},
		{map[string]string{"CONFIG_PATH": ""}, []string{""}, true},
		{map[string]string{"CONFIG_PATH": " /x.yml"}, []string{" /x.yml"}, true},
		{map[string]string{"CONFIG_PATHS": " /a.yml , ,/b.yml,/a.yml "}, []string{"/a.yml", "/b.yml", "/a.yml"}, true},
		{map[string]string{"CONFIG_PATHS": "  ", "CONFIG_PATH": "/c.yml"}, []string{"/c.yml"}, true},
		{map[string]string{"CONFIG_PATHS": ",", "CONFIG_PATH": "/c.yml"}, []string{"/c.yml"}, true},
		{map[string]string{"CONFIG_DIR": "rel"}, []string{"rel/dynamic.yml"}, true},
		{map[string]string{"CONFIG_DIR": "/nope/*"}, []string{"/nope/*/dynamic.yml"}, true},
		{map[string]string{"CONFIG_DIR": "/nope/../nope"}, []string{"/nope/../nope/dynamic.yml"}, true},
		{map[string]string{"CONFIG_DIR": "/nope//b"}, []string{"/nope//b/dynamic.yml"}, true},
	} {
		got, ok := Current(env(c.env))
		if ok != c.ok || (ok && !reflect.DeepEqual(got.Paths, c.want)) {
			t.Errorf("%v: got %v %v, want %v %v", c.env, got.Paths, ok, c.want, c.ok)
		}
	}
}

func TestDirectoryScan(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "dyn")
	for _, p := range []string{"a.yml", "b.yaml", ".h.yml", "x.txt", "sub/c.yml", ".hid/d.yml", "up.YML"} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		os.WriteFile(filepath.Join(dir, p), nil, 0o644)
	}
	os.WriteFile(filepath.Join(root, "manager.yml"), nil, 0o600)
	e := map[string]string{"CONFIG_DIR": " " + dir + "/ ", "SETTINGS_PATH": filepath.Join(dir, "sub", "manager.yml")}
	os.WriteFile(filepath.Join(dir, "sub", "manager.yml"), nil, 0o600)
	got, ok := Current(env(e))
	want := []string{dir + "/a.yml", dir + "/b.yaml", dir + "/sub/c.yml"}
	if !ok || !got.DirSet || !reflect.DeepEqual(got.Paths, want) {
		t.Fatalf("got %v %v", got, ok)
	}
	os.WriteFile(filepath.Join(dir, "sub", "\xff.yml"), nil, 0o644)
	if got, ok := Current(env(e)); !ok || len(got.Paths) != 4 {
		t.Fatalf("a file name that is not UTF-8 is left out: %q %v", got.Paths, ok)
	}
	empty := filepath.Join(root, "empty")
	os.Mkdir(empty, 0o755)
	got, ok = Current(env(map[string]string{"CONFIG_DIR": empty}))
	if !ok || !reflect.DeepEqual(got.Paths, []string{empty + "/dynamic.yml"}) {
		t.Fatalf("empty dir: %v %v", got, ok)
	}
}

func TestBasename(t *testing.T) {
	for in, want := range map[string]string{"/a/b.yml": "b.yml", "b.yml": "b.yml", "": "", "/a/": ""} {
		if got := Basename(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestScanCachedForTwoSecondsKeyedOnDirMtime(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "a.yml"), nil, 0o644)
	now := time.Unix(1000, 0)
	cache := &ScanCache{Now: func() time.Time { return now }}
	e := env(map[string]string{"CONFIG_DIR": dir})
	e.Cache = cache
	list := func() []string {
		got, ok := Current(e)
		if !ok {
			t.Fatal("scan refused")
		}
		return got.Paths
	}
	if got := list(); !reflect.DeepEqual(got, []string{dir + "/a.yml"}) {
		t.Fatalf("first: %v", got)
	}
	os.WriteFile(filepath.Join(dir, "sub", "b.yml"), nil, 0o644)
	now = now.Add(1999 * time.Millisecond)
	if got := list(); !reflect.DeepEqual(got, []string{dir + "/a.yml"}) {
		t.Fatalf("within 2 s the scan was repeated like v1 does not: %v", got)
	}
	now = now.Add(time.Millisecond)
	if got := list(); len(got) != 2 {
		t.Fatalf("after 2 s: %v", got)
	}
	st, _ := os.Stat(dir)
	os.WriteFile(filepath.Join(dir, "c.yml"), nil, 0o644)
	os.Chtimes(dir, st.ModTime(), st.ModTime().Add(time.Second))
	if got := list(); len(got) != 3 {
		t.Fatalf("a changed dir mtime did not rescan: %v", got)
	}
	other := t.TempDir()
	st, _ = os.Stat(dir)
	os.Chtimes(other, st.ModTime(), st.ModTime())
	e2 := env(map[string]string{"CONFIG_DIR": other})
	e2.Cache = cache
	if got, _ := Current(e2); !reflect.DeepEqual(got.Paths, []string{other + "/dynamic.yml"}) {
		t.Fatalf("another dir reused the cache: %v", got.Paths)
	}
	for range 2 {
		got, _ := Current(e)
		got.Paths[0] = "x"
		if l := list(); l[0] == "x" {
			t.Fatal("cached slice shared with callers")
		}
	}
}

func TestAnEmptySettingsPathMeansTheDefaultFolder(t *testing.T) {
	for _, m := range []map[string]string{{}, {"SETTINGS_PATH": ""}} {
		pe := env(m).pathEnv()
		for _, own := range []string{"manager.json", "manager.yml", "manager.yml.corrupt-1", "agents.json"} {
			if !pe.IsOwnState("/app/config/" + own) {
				t.Errorf("%v: %s would be read as a config file of Traefik", m, own)
			}
		}
		if pe.IsOwnState("/app/config/dynamic.yml") {
			t.Errorf("%v: dynamic.yml is no own file", m)
		}
	}
}
