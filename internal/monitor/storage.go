package monitor

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/chr0nzz/traefik-manager/internal/settings"
)

const writable = 2

type Target struct{ Label, Path string }

type Problem struct{ Label, Path, Error string }

type Storage struct {
	Paths  *settings.Paths
	Lookup func(string) (string, bool)
	Pid    int
}

func (s *Storage) Targets(configs []string) []Target {
	env := s.Paths.Env()
	var out []Target
	add := func(label, path string) {
		for _, t := range out {
			if t.Path == path {
				return
			}
		}
		out = append(out, Target{label, path})
	}
	add("Configuration", filepath.Dir(env.Abs(env.SettingsPath)))
	add("Backups", env.Abs(env.BackupDir))
	for _, p := range configs {
		add("Dynamic config", filepath.Dir(env.Abs(p)))
	}
	raw, _ := s.Lookup("STATIC_CONFIG_PATH")
	static := settings.PyStrip(raw)
	if static == "" {
		return out
	}
	static = env.Abs(static)
	if !isFile(static) {
		static = filepath.Dir(static)
	}
	add("Static config", static)
	return out
}

func (s *Storage) Problems(configs []string) []Problem {
	var out []Problem
	for _, t := range s.Targets(configs) {
		if why := s.probe(t.Path); why != "" {
			out = append(out, Problem{t.Label, t.Path, why})
		}
	}
	return out
}

func isFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func osError(err error) string {
	var code syscall.Errno
	var at *os.PathError
	if !errors.As(err, &code) || !errors.As(err, &at) {
		return err.Error()
	}
	text := code.Error()
	return "[Errno " + strconv.Itoa(int(code)) + "] " + strings.ToUpper(text[:1]) + text[1:] + ": " + settings.PyRepr(at.Path)
}

func makeDirs(path string) error {
	head := filepath.Dir(path)
	if head != path {
		if _, err := os.Stat(head); err != nil {
			if err := makeDirs(head); err != nil && !errors.Is(err, syscall.EEXIST) {
				return err
			}
		}
	}
	if err := os.Mkdir(path, 0o777); err != nil && !isDir(path) {
		return err
	}
	return nil
}

func (s *Storage) probe(path string) string {
	if isFile(path) {
		if syscall.Access(path, writable) != nil {
			return "no write permission on " + path
		}
		return ""
	}
	if !isDir(path) {
		if err := makeDirs(path); err != nil {
			return "cannot be created: " + osError(err)
		}
	}
	pid := s.Pid
	if pid == 0 {
		pid = os.Getpid()
	}
	name := filepath.Join(path, ".tm-write-probe."+strconv.Itoa(pid))
	os.Remove(name)
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return osError(err)
	}
	_, err = f.WriteString("probe")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if rerr := os.Remove(name); err == nil {
		err = rerr
	}
	if err != nil {
		return osError(err)
	}
	return ""
}
