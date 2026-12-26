package launcher

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

func moveOwnFiles(c *Config, logger *log.Logger) []string {
	path := SettingsPath(c.AppDir, os.Getenv)
	if os.Getenv("SETTINGS_PATH") != "" {
		tellUnread(path, logger)
		return nil
	}
	return moveAll(path, logger)
}

func tellUnread(path string, logger *log.Logger) {
	base, isJSON := strings.CutSuffix(path, ".json")
	if _, err := os.Lstat(path); !isJSON || !errors.Is(err, fs.ErrNotExist) {
		return
	}
	if _, err := os.Lstat(base + ".yml"); err == nil {
		warnLogger(logger).Printf("SETTINGS_PATH names %s, which does not exist, so this starts as a new install. %s.yml beside it is not read. To keep its settings, set SETTINGS_PATH to it", path, base)
	}
}

func moveAll(path string, logger *log.Logger) []string {
	path, sealed := moveSettings(path, logger)
	if filepath.Ext(path) != ".json" {
		return sealed
	}
	sealed = append(sealed, moveBeside(path, logger)...)
	for _, name := range []string{"manager", "agents"} {
		fileio.TightenSecretFile(filepath.Join(filepath.Dir(path), name+".yml"), logger, warnLogger(logger))
	}
	return sealed
}

func moveSettings(path string, logger *log.Logger) (string, []string) {
	warn := warnLogger(logger)
	base := strings.TrimSuffix(path, filepath.Ext(path))
	from, to := base+".yml", base+".json"
	if path == to {
		if older(to, from) {
			warn.Printf("%s was changed after %s. It is only the copy from before the update and is not read", from, to)
		}
		return path, nil
	}
	secrets := secretsFor(path, logger)
	store := &settings.Store{Path: from, Env: os.LookupEnv, Info: logger, Warn: warn, Error: warn, Secrets: secrets}
	if _, unreadable := store.LoadState(); unreadable != "" || len(store.QuotedNames()) > 0 {
		return path, nil
	}
	agents := agentstore.Open(from, secrets, logger, warn)
	store.Unmoved = agents.Unmoved
	if agents.Unmoved() {
		if _, err := agents.Prepare(); err != nil {
			warn.Printf("%s stays in use, its agents could not be moved to %s: %v", from, agents.Path, err)
			return path, nil
		}
	}
	var sealed []string
	done, err := store.Seal()
	if done {
		sealed = append(sealed, filepath.Base(from))
	}
	if err != nil {
		warn.Printf("%s stays in use, its secrets could not be encrypted: %v", from, err)
		return path, sealed
	}
	if !moveOne(from, to, logger) {
		return path, sealed
	}
	return to, sealed
}

func moveBeside(path string, logger *log.Logger) (sealed []string) {
	for _, name := range settings.OwnNames {
		base := filepath.Join(filepath.Dir(path), name)
		if name == "agents" && settings.OwnFile(path, name) == base+".yml" {
			agents := &agentstore.Store{Path: base + ".yml", SettingsPath: path, Secrets: secretsFor(path, logger), Info: logger, Warn: warnLogger(logger)}
			done, err := agents.SealBeforeMove()
			if done {
				sealed = append(sealed, name+".yml")
			}
			if err != nil {
				warnLogger(logger).Printf("%s.yml stays in use, its secrets could not be encrypted: %v", base, err)
				continue
			}
		}
		if moveOne(base+".yml", base+".json", logger) && name == "notifications" {
			if _, err := ownfile.Move(base+".yml.next_id", base+".json.next_id"); err != nil {
				warnLogger(logger).Printf("The number of the last notification could not be taken along: %v", err)
			}
		}
	}
	return sealed
}

func moveOne(from, to string, logger *log.Logger) bool {
	moved, err := ownfile.Move(from, to)
	if errors.Is(err, ownfile.ErrLink) || errors.Is(err, ownfile.ErrMounted) {
		logger.Printf("%s stays in use: %v", from, err)
	} else if err != nil {
		warnLogger(logger).Printf("%s stays in use, it could not be copied to %s: %v", from, to, err)
	}
	if moved {
		logger.Printf("%s is used from now on. %s stays as a copy from before the update and is not read anymore", to, from)
	}
	return moved
}

func secretsFor(path string, logger *log.Logger) *auth.Secrets {
	return &auth.Secrets{ConfigDir: filepath.Dir(path), Getenv: os.Getenv, Logger: levelLogger(logger, "ERROR")}
}

func older(a, b string) bool {
	first, err1 := os.Stat(a)
	second, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && first.ModTime().Before(second.ModTime())
}
