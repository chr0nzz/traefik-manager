package settings

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

const defaultFolder = "/app/config"

var OwnNames = []string{"agents", "dashboard", "notifications", "templates"}

func there(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

func DefaultPath() string { return DefaultIn(defaultFolder) }

func DefaultIn(dir string) string {
	return newest(filepath.Join(dir, "manager"))
}

func newest(base string) string {
	if !there(base+".json") && there(base+".yml") {
		return base + ".yml"
	}
	return base + ".json"
}

func OwnFile(settingsPath, name string) string {
	base := filepath.Join(filepath.Dir(settingsPath), name)
	if filepath.Ext(settingsPath) != ".json" {
		return base + ".yml"
	}
	return newest(base)
}
