package launcher

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTheProgramWorksInItsFolder(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Mkdir(filepath.Join(root, "app"), 0o755)
	os.WriteFile(filepath.Join(root, "app", "traefik.yml"), []byte("api: {}\n"), 0o600)
	t.Chdir(root)
	c := &Config{AppDir: "app"}
	if err := workIn(c); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("traefik.yml"); err != nil || c.AppDir != filepath.Join(root, "app") {
		t.Errorf("%+v %v", c, err)
	}
	if workIn(&Config{AppDir: "gone"}) == nil {
		t.Error("a missing folder is not an error")
	}
}
