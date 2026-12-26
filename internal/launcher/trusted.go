package launcher

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gate"
)

const (
	TrustedDefaultFile = ".trusted_proxies_default"
	maxTrustedMarker   = 64
)

func DecideTrustedDefault(settingsPath string, logger *log.Logger) string {
	warn := warnLogger(logger)
	dir := filepath.Dir(settingsPath)
	marker := filepath.Join(dir, TrustedDefaultFile)
	raw, err := fileio.ReadRegularNoFollow(marker, maxTrustedMarker)
	switch {
	case err == nil:
		mode := strings.TrimSpace(string(raw))
		if mode == gate.TrustedDefaultV1 || mode == gate.TrustedDefaultNarrow {
			return mode
		}
		warn.Printf("%s does not hold v1 or narrow, using the v1 TRUSTED_PROXIES default. Delete it to decide again", marker)
		return gate.TrustedDefaultV1
	case errors.Is(err, syscall.ELOOP):
		warn.Printf("%s is a symlink, using the v1 TRUSTED_PROXIES default. Replace it with a regular file to decide again", marker)
		return gate.TrustedDefaultV1
	case !errors.Is(err, fs.ErrNotExist):
		warn.Printf("cannot read %s (%v), using the v1 TRUSTED_PROXIES default", marker, err)
		return gate.TrustedDefaultV1
	}
	mode := gate.TrustedDefaultV1
	if _, err := os.Lstat(settingsPath); errors.Is(err, fs.ErrNotExist) {
		found, err := v1StateIn(dir, filepath.Base(settingsPath))
		if err != nil {
			warn.Printf("cannot check %s (%v), using the v1 TRUSTED_PROXIES default", dir, err)
			return mode
		}
		if found != "" {
			logger.Printf("Found %s from an earlier install, keeping the v1 TRUSTED_PROXIES default", filepath.Join(dir, found))
		} else {
			mode = gate.TrustedDefaultNarrow
		}
	} else if err != nil {
		warn.Printf("cannot check %s (%v), using the v1 TRUSTED_PROXIES default", settingsPath, err)
		return mode
	} else if f, err := os.OpenFile(settingsPath, os.O_RDONLY|syscall.O_NONBLOCK, 0); err != nil {
		warn.Printf("cannot read %s (%v), using the v1 TRUSTED_PROXIES default", settingsPath, err)
		return mode
	} else {
		f.Close()
	}
	if err := os.MkdirAll(dir, 0o755); err == nil {
		err = fileio.WriteAtomic(marker, []byte(mode+"\n"), fileio.Options{Private: true})
		if err == nil {
			logger.Printf("Stored the TRUSTED_PROXIES default for this install in %s: %s", marker, mode)
			return mode
		}
		warn.Printf("cannot store the TRUSTED_PROXIES default in %s (%v), it is decided again on the next start", marker, err)
	} else {
		warn.Printf("cannot create %s (%v), the TRUSTED_PROXIES default is decided again on the next start", dir, err)
	}
	return mode
}

var v1StateNames = []string{
	"manager.yml", ".secret_key", ".otp_key", "agents.yml", "dashboard.yml", "notifications.yml",
	"notification_queue.json", "templates.yml", "monitor.json", ".monitor.lock", "crowdsec-decisions.json",
	"crowdsec-alerts.json", ".rate_limits.json", ".geoip.lock", "traefik-manager-self.yml", "cache", "geoip",
	"backups", "manager.json", "agents.json", "dashboard.json", "notifications.json", "templates.json",
}

func v1StateIn(dir, settingsName string) (string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	names := append([]string{settingsName}, v1StateNames...)
	for _, e := range entries {
		for _, n := range names {
			if e.Name() == n || strings.HasPrefix(e.Name(), n+".") {
				return e.Name(), nil
			}
		}
	}
	return "", nil
}
