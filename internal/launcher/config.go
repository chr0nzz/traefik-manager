package launcher

import (
	"fmt"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type Role string

const (
	RoleHost  Role = "host"
	RoleAgent Role = "agent"
)

type Config struct {
	Role          Role
	Network       string
	Address       string
	AppDir        string
	GracefulAfter time.Duration
	TestMonitor   string
	TLS           TLSFiles

	started *atomic.Bool
	sealed  []string
}

var testMonitor string

func Load(getenv func(string) string) (*Config, error) {
	c := &Config{
		Role:          RoleHost,
		AppDir:        "/app",
		GracefulAfter: 30 * time.Second,
		TestMonitor:   testMonitor,
	}
	switch role := strings.ToLower(strings.TrimSpace(getenv("TM_ROLE"))); role {
	case "", "host":
	case "agent":
		c.Role = RoleAgent
	default:
		return nil, fmt.Errorf("TM_ROLE must be host or agent, got %q", role)
	}
	network, address, err := Bind(getenv)
	if err != nil {
		return nil, err
	}
	c.Network, c.Address = network, address
	if v := strings.TrimSpace(getenv("TM_APP_DIR")); v != "" {
		if !filepath.IsAbs(v) {
			return nil, fmt.Errorf("TM_APP_DIR must be an absolute path, got %q", v)
		}
		c.AppDir = filepath.Clean(v)
	}
	if v := strings.TrimSpace(getenv("GUNICORN_GRACEFUL_TIMEOUT")); v != "" {
		n, err := strconv.Atoi(v)
		if err == nil {
			c.GracefulAfter = time.Duration(min(max(n, 5), 300)) * time.Second
		}
	}
	return c, nil
}

const (
	bindName    = "TM_BIND"
	oldBindName = "GUNICORN_BIND"
)

func Bind(getenv func(string) string) (network, address string, err error) {
	if raw := strings.TrimSpace(getenv(bindName)); raw != "" {
		return ParseBind(bindName, raw)
	}
	return ParseBind(oldBindName, getenv(oldBindName))
}

func ParseBind(name, raw string) (string, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "tcp", "0.0.0.0:5000", nil
	}
	if path, ok := strings.CutPrefix(raw, "unix:"); ok {
		if path == "" || !filepath.IsAbs(path) {
			return "", "", fmt.Errorf("%s unix: needs an absolute path", name)
		}
		return "unix", filepath.Clean(path), nil
	}
	if strings.Contains(raw, "://") || strings.ContainsAny(raw, " \t") {
		return "", "", fmt.Errorf("%s must be host:port or unix:/path, got %q", name, raw)
	}
	if !strings.Contains(raw, ":") {
		raw += map[string]string{bindName: ":5000", oldBindName: ":8000"}[name]
	}
	host, port, ok := cutLast(raw, ":")
	if !ok {
		return "", "", fmt.Errorf("%s must be host:port or unix:/path, got %q", name, raw)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 {
		return "", "", fmt.Errorf("%s has a bad port %q", name, port)
	}
	if strings.HasPrefix(host, "[") != strings.HasSuffix(host, "]") {
		return "", "", fmt.Errorf("%s has a bad IPv6 address %q", name, host)
	}
	return "tcp", host + ":" + port, nil
}

func cutLast(s, sep string) (string, string, bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return "", "", false
	}
	return s[:i], s[i+len(sep):], true
}

func WithoutEffect(environ []string) []string {
	var out []string
	for _, kv := range environ {
		name, value, _ := strings.Cut(kv, "=")
		if strings.TrimSpace(value) == "" || name == "GUNICORN_BIND" || name == "GUNICORN_GRACEFUL_TIMEOUT" {
			continue
		}
		if name == "WEB_CONCURRENCY" || strings.HasPrefix(name, "GUNICORN_") {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func SettingsPath(appDir string, getenv func(string) string) string {
	p := getenv("SETTINGS_PATH")
	if p == "" {
		p = settings.DefaultPath()
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(appDir, p)
	}
	return p
}
