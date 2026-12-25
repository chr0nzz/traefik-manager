package pages

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/version"
)

func TestAssetVersionIsTheNewestStyleOrScript(t *testing.T) {
	dir := t.TempDir()
	put := func(name string, at float64) {
		path := filepath.Join(dir, "static", name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, nil, 0o644)
		when := time.Unix(0, int64(at*1e9))
		os.Chtimes(path, when, when)
	}
	if got := AssetVersion(dir); got != version.App+"-0" {
		t.Errorf("without files: %s", got)
	}
	put("css/a.css", 1000)
	put("js/deep/b.js", 2000.9)
	put("icons/c.png", 9000)
	put("outside/d.js", 8000)
	os.Symlink(filepath.Join(dir, "static", "outside"), filepath.Join(dir, "static", "js", "folder"))
	os.Symlink("nothing", filepath.Join(dir, "static", "js", "broken"))
	if got := AssetVersion(dir); got != version.App+"-2000" {
		t.Errorf("newest: %s", got)
	}
	put("outside/e.js", 7000)
	os.Symlink(filepath.Join(dir, "static", "outside", "e.js"), filepath.Join(dir, "static", "js", "file.js"))
	if got := AssetVersion(dir); got != version.App+"-7000" {
		t.Errorf("a link to a file: %s", got)
	}
	python := os.Getenv("TM_PYTHON")
	if python == "" {
		python = "python3"
	}
	if _, err := exec.LookPath(python); err != nil {
		t.Skip("no Python to ask v1")
	}
	tools, _ := filepath.Abs(filepath.Join("..", "..", "contract", "tools"))
	out, err := exec.Command(python, "-I", "-c", stampOfV1, tools, filepath.Join(dir, "app.py")).Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := AssetVersion(dir); got != version.App+"-"+string(out) {
		t.Errorf("%s, v1 has %s", got, out)
	}
}

const stampOfV1 = `
import ast, os, sys
sys.path.insert(0, sys.argv[1])
import host_v1
tree = ast.parse((host_v1.unpack() / 'app.py').read_text(encoding='utf-8'))
found = [n for n in tree.body if isinstance(n, ast.FunctionDef) and n.name == '_static_build_stamp']
space = {'os': os, '__file__': sys.argv[2]}
exec(compile(ast.Module(found, []), 'app.py', 'exec'), space)
print(space['_static_build_stamp'](), end='')
`
