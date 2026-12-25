package agentrole

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

type Config struct {
	APIKey       string
	Port         string
	RateLimit    int
	MaxBodyBytes int64
	Debug        bool

	RestartLimit      int
	RestartTotalLimit int
	RestartMethod     string
	TraefikContainer  string
	DockerHost        string
	SignalFilePath    string

	TraefikAPIURL             string
	TraefikAPIUser            string
	TraefikAPIPassword        string
	TraefikInsecureSkipVerify bool

	ConfigPath       string
	StaticConfigPath string
	ACMEJSONPath     string
	AccessLogPath    string
	BackupDir        string
	BackupKeepCount  int

	CrowdSecLAPIURL         string
	CrowdSecAPIKey          string
	CrowdSecMachineID       string
	CrowdSecMachinePassword string
	CrowdSecClientCert      string
	CrowdSecClientKey       string
	CrowdSecCACert          string
	CrowdSecReadTimeout     int
	CrowdSecAlertLimit      int

	GitBackupEnabled   bool
	GitBackupRepo      string
	GitBackupBranch    string
	GitBackupUsername  string
	GitBackupToken     string
	GitBackupAutoPush  bool
	GitBackupCommitMsg string

	childEnv []string
	system   map[string]string
}

var errNoKey = errors.New("TMA_API_KEY environment variable is required")

var secretNames = map[string]bool{
	"TMA_API_KEY": true, "TRAEFIK_API_PASSWORD": true, "CROWDSEC_API_KEY": true, "CROWDSEC_MACHINE_PASSWORD": true, "GIT_BACKUP_TOKEN": true,
}

var systemNames = []string{
	"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy",
	"GIT_SSH", "GIT_SSH_COMMAND", "SSL_CERT_FILE", "SSL_CERT_DIR", "TZ",
	"DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH", "HOME",
}

type env map[string]string

func (e env) or(key, def string) string {
	if v := e[key]; v != "" {
		return v
	}
	return def
}

func (e env) count(key string, def int) int {
	if n, err := strconv.Atoi(e[key]); err == nil && n >= 0 {
		return n
	}
	return def
}

func (e env) limit(key string, def int) int {
	switch strings.ToLower(strings.TrimSpace(e[key])) {
	case "off", "false", "none":
		return 0
	}
	return e.count(key, def)
}

func (e env) within(key string, def, lo, hi int) int {
	n, err := strconv.Atoi(strings.TrimSpace(e[key]))
	if err != nil {
		return def
	}
	return min(max(n, lo), hi)
}

func (e env) flag(key string, def bool) bool {
	switch strings.ToLower(e[key]) {
	case "true", "1", "yes":
		return true
	case "false", "0", "no":
		return false
	}
	return def
}

func parseEnv(environ []string) (env, []string) {
	e := env{}
	var child []string
	for _, kv := range environ {
		name, value, ok := strings.Cut(kv, "=")
		if _, seen := e[name]; !ok || name == "" || seen {
			continue
		}
		e[name] = value
		if !secretNames[name] {
			child = append(child, kv)
		}
	}
	return e, child
}

func checkRole(e env) error {
	switch role := strings.ToLower(strings.TrimSpace(e["TM_ROLE"])); role {
	case "", "agent":
		return nil
	default:
		return fmt.Errorf("TM_ROLE=%s: tma is the Traefik Manager agent and only runs as an agent. Remove TM_ROLE, or run the traefik-manager image or program for a host", strconv.Quote(role))
	}
}

func Load(environ []string) (*Config, error) {
	e, child := parseEnv(environ)
	if err := checkRole(e); err != nil {
		return nil, err
	}
	c := &Config{
		APIKey:                    strings.TrimSpace(e["TMA_API_KEY"]),
		Port:                      e.or("TMA_PORT", "8090"),
		RateLimit:                 e.count("TMA_RATE_LIMIT", 300),
		MaxBodyBytes:              int64(e.within("TMA_MAX_BODY_MB", 10, 1, 1024)) << 20,
		Debug:                     e.flag("TMA_DEBUG", false),
		RestartLimit:              e.limit("TMA_RESTART_LIMIT", 3),
		RestartTotalLimit:         e.limit("TMA_RESTART_TOTAL_LIMIT", 10),
		RestartMethod:             strings.ToLower(strings.TrimSpace(e["RESTART_METHOD"])),
		TraefikContainer:          e.or("TRAEFIK_CONTAINER", "traefik"),
		DockerHost:                e["DOCKER_HOST"],
		SignalFilePath:            e["SIGNAL_FILE_PATH"],
		TraefikAPIURL:             e.or("TRAEFIK_API_URL", "http://traefik:8080"),
		TraefikAPIUser:            e["TRAEFIK_API_USER"],
		TraefikAPIPassword:        e["TRAEFIK_API_PASSWORD"],
		TraefikInsecureSkipVerify: e.flag("TRAEFIK_INSECURE_SKIP_VERIFY", false),
		ConfigPath:                e.or("CONFIG_PATH", "/app/config"),
		StaticConfigPath:          e["STATIC_CONFIG_PATH"],
		ACMEJSONPath:              e["ACME_JSON_PATH"],
		AccessLogPath:             e["ACCESS_LOG_PATH"],
		BackupDir:                 e.or("BACKUP_DIR", "/app/backups"),
		BackupKeepCount:           e.count("BACKUP_KEEP_COUNT", 0),
		CrowdSecLAPIURL:           e["CROWDSEC_LAPI_URL"],
		CrowdSecAPIKey:            e["CROWDSEC_API_KEY"],
		CrowdSecMachineID:         e["CROWDSEC_MACHINE_ID"],
		CrowdSecMachinePassword:   e["CROWDSEC_MACHINE_PASSWORD"],
		CrowdSecClientCert:        e["CROWDSEC_CLIENT_CERT"],
		CrowdSecClientKey:         e["CROWDSEC_CLIENT_KEY"],
		CrowdSecCACert:            e["CROWDSEC_CA_CERT"],
		CrowdSecReadTimeout:       e.within("CROWDSEC_READ_TIMEOUT", 20, 1, 120),
		CrowdSecAlertLimit:        e.within("CROWDSEC_ALERT_LIMIT", 500, 0, 100000),
		GitBackupEnabled:          e.flag("GIT_BACKUP_ENABLED", false),
		GitBackupRepo:             e["GIT_BACKUP_REPO"],
		GitBackupBranch:           e.or("GIT_BACKUP_BRANCH", "main"),
		GitBackupUsername:         e["GIT_BACKUP_USERNAME"],
		GitBackupToken:            e["GIT_BACKUP_TOKEN"],
		GitBackupAutoPush:         e.flag("GIT_BACKUP_AUTO_PUSH", true),
		GitBackupCommitMsg:        e.or("GIT_BACKUP_COMMIT_MESSAGE", "traefik-manager: {action} at {timestamp}"),
		childEnv:                  child,
		system:                    map[string]string{},
	}
	for _, name := range systemNames {
		if v, ok := e[name]; ok {
			c.system[name] = v
		}
	}
	if c.APIKey == "" {
		return nil, errNoKey
	}
	return c, nil
}

func (c *Config) Lookup(name string) (string, bool) {
	switch name {
	case "RESTART_METHOD":
		return c.RestartMethod, true
	case "TRAEFIK_CONTAINER":
		return c.TraefikContainer, true
	case "SIGNAL_FILE_PATH":
		return c.SignalFilePath, true
	case "DOCKER_HOST":
		return c.DockerHost, true
	}
	v, ok := c.system[name]
	return v, ok
}

func (c *Config) Getenv(name string) string {
	v, _ := c.Lookup(name)
	return v
}

func (c *Config) Environ() []string { return append([]string(nil), c.childEnv...) }
