package agentrole

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

type storageProblem struct{ label, path, reason string }

func probeFolder(dir string) string {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Sprintf("cannot be created: %v", err)
		}
	}
	probe := filepath.Join(dir, fmt.Sprintf(".tma-write-probe.%d", os.Getpid()))
	open := func() (*os.File, error) {
		return os.OpenFile(probe, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	}
	f, err := open()
	if errors.Is(err, os.ErrExist) {
		os.Remove(probe)
		f, err = open()
	}
	if err != nil {
		return err.Error()
	}
	defer os.Remove(probe)
	_, err = f.Write([]byte("probe"))
	if closed := f.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func folderOf(path string) string {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return path
	}
	return filepath.Dir(path)
}

func storageProblems(c *Config) []storageProblem {
	folders := []storageProblem{{label: "Dynamic config", path: folderOf(c.ConfigPath)}, {label: "Backups", path: c.BackupDir}}
	if c.StaticConfigPath != "" {
		folders = append(folders, storageProblem{label: "Static config", path: folderOf(c.StaticConfigPath)})
	}
	seen := map[string]bool{}
	var out []storageProblem
	for _, f := range folders {
		if abs, err := filepath.Abs(f.path); err == nil {
			f.path = abs
		}
		if seen[f.path] {
			continue
		}
		seen[f.path] = true
		if f.reason = probeFolder(f.path); f.reason != "" {
			out = append(out, f)
		}
	}
	return out
}

func (a *App) checkStorage() {
	for _, p := range storageProblems(a.cfg) {
		a.log.Printf("storage: %s at %s is not writable (%s). Config writes and backups will fail.", p.label, p.path, p.reason)
		a.events.record("storage", fmt.Sprintf("%s at %s is not writable (%s)", p.label, p.path, p.reason))
	}
}
