package pages

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/chr0nzz/traefik-manager/internal/version"
)

func AssetVersion(appDir string) string {
	newest := int64(0)
	for _, sub := range []string{"css", "js"} {
		filepath.WalkDir(filepath.Join(appDir, "static", sub)+string(filepath.Separator), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				newest = max(newest, info.ModTime().Unix())
			}
			return nil
		})
	}
	return version.App + "-" + strconv.FormatInt(newest, 10)
}
