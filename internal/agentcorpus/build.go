package agentcorpus

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	realSocket = "/var/run/docker.sock"
	fakeSocket = "docker.sock"
)

func Root() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for ; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, "contract", "agent-v1", "SOURCE.json")); err == nil {
			return dir, nil
		}
		if dir == filepath.Dir(dir) {
			return "", errors.New("run this inside the repository")
		}
	}
}

func BuildV1(root, bin string) error {
	return build(filepath.Join(root, "contract", "agent-v1"), bin, ".")
}

func BuildV2(root, bin string) error {
	return build(root, bin, "./cmd/tma", "internal", "cmd")
}

func builtIn(path string) bool {
	embedded := strings.Contains(filepath.ToSlash(path), "internal/pages/templates/")
	return embedded || strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go")
}

func build(dir, bin, target string, folders ...string) error {
	work, err := os.MkdirTemp("", "tm-overlay-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	if len(folders) == 0 {
		folders = []string{"."}
	}
	replace := map[string]string{}
	for _, folder := range folders {
		err := filepath.WalkDir(filepath.Join(dir, folder), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !builtIn(path) {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil || !bytes.Contains(b, []byte(realSocket)) {
				return err
			}
			copied := filepath.Join(work, fmt.Sprintf("%d%s", len(replace), filepath.Ext(path)))
			replace[path] = copied
			return os.WriteFile(copied, bytes.ReplaceAll(b, []byte(realSocket), []byte(fakeSocket)), 0o600)
		})
		if err != nil {
			return err
		}
	}
	spec, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		return err
	}
	overlay := filepath.Join(work, "overlay.json")
	if err := os.WriteFile(overlay, spec, 0o600); err != nil {
		return err
	}
	cmd := exec.Command("go", "build", "-overlay", overlay, "-o", bin, target)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w\n%s", dir, err, out)
	}
	return withoutRealSocket(bin)
}

func withoutRealSocket(bin string) error {
	b, err := os.ReadFile(bin)
	if err != nil {
		return err
	}
	if bytes.Contains(b, []byte("run/docker.sock")) {
		os.Remove(bin)
		return errors.New("this build of the agent could reach the Docker socket of this machine, so it is not started")
	}
	return nil
}
