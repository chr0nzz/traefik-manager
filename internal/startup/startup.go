package startup

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log"
	"path/filepath"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/monitor"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/version"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	UpAndReady = "🟢 Traefik Manager: Server is UP and Ready"

	line = "==========================================="
)

type Start struct {
	Settings       *settings.Store
	Paths          *settings.Paths
	Storage        *monitor.Storage
	Configs        func() (configpaths.List, bool)
	Lookup         func(string) (string, bool)
	SecretKey      []byte
	TrustedDefault string
	Info           *log.Logger
	Warn           *log.Logger
	Error          *log.Logger
}

func (s *Start) env(name, def string) string {
	if v, ok := s.Lookup(name); ok {
		return v
	}
	return def
}

func (s *Start) Run() error {
	s.environment()
	s.summary()
	if _, unreadable := s.Settings.LoadState(); unreadable == "" {
		if err := s.firstPassword(); err != nil {
			return fmt.Errorf("Could not store the first password in %s: %w", s.Settings.Path, err)
		}
		s.adminPassword()
	}
	s.storage()
	dir := filepath.Dir(s.Settings.Path)
	for _, path := range []string{s.Settings.Path, settings.OwnFile(s.Settings.Path, "agents"), filepath.Join(dir, auth.OTPKeyFile)} {
		fileio.TightenSecretFile(path, s.Info, s.Warn)
	}
	s.proxies()
	return nil
}

func NewPassword() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Start) firstPassword() error {
	if settings.PyStrip(s.env("ADMIN_PASSWORD", "")) != "" {
		return nil
	}
	missing := func(m yamlrt.Map) bool {
		v, _ := m.Get("password_hash")
		return !settings.Truthy(v)
	}
	if !missing(s.Settings.Load()) {
		return nil
	}
	password := ""
	var hashErr error
	made, err := s.Settings.Modify(func(current yamlrt.Map) settings.Changes {
		if !missing(current) {
			return nil
		}
		candidate := NewPassword()
		hash, err := auth.HashPassword(candidate)
		if err != nil {
			hashErr = err
			return nil
		}
		password = candidate
		complete, _ := current.Get("setup_complete")
		return settings.Changes{
			{Key: "password_hash", Value: hash},
			{Key: "must_change_password", Value: true},
			{Key: "setup_complete", Value: settings.Truthy(complete)},
		}
	})
	if err != nil {
		return err
	}
	if hashErr != nil {
		return hashErr
	}
	if made {
		bar := strings.Repeat("=", 60)
		for _, text := range []string{bar, "  TRAEFIK MANAGER - AUTO-GENERATED PASSWORD", "  Password: " + password,
			"  Log in with this password, complete setup, then", "  you will be prompted to set a permanent password.", bar} {
			s.Warn.Print(text)
		}
	}
	return nil
}

func (s *Start) adminPassword() {
	password := settings.PyStrip(s.env("ADMIN_PASSWORD", ""))
	if password == "" {
		return
	}
	mac := hmac.New(sha256.New, s.SecretKey)
	mac.Write([]byte(password))
	fingerprint := hex.EncodeToString(mac.Sum(nil))
	v, _ := s.Settings.Load().Get("admin_password_fp")
	stored := settings.PyStr(v)
	if !settings.Truthy(v) {
		stored = ""
	}
	if hmac.Equal([]byte(stored), []byte(fingerprint)) {
		return
	}
	changes := settings.Changes{{Key: "admin_password_fp", Value: fingerprint}}
	var err error
	if stored == "" {
		err = s.Settings.Update(changes)
	} else {
		_, err = s.Settings.BumpSessionEpoch(changes)
	}
	switch {
	case err != nil:
		s.Error.Printf("Could not record the ADMIN_PASSWORD fingerprint: %v", err)
	case stored != "":
		s.Warn.Printf("ADMIN_PASSWORD changed since the last start, so every browser session was signed out")
	}
}

func (s *Start) environment() {
	if raw := strings.TrimRight(settings.PyStrip(s.env("BASE_PATH", "")), "/"); raw != "" && gate.BasePath(raw) == "" {
		s.Warn.Printf("Ignoring BASE_PATH %s: it must be a path starting with a single /", settings.PyRepr(raw))
	}
	_, ignored := gate.TrustedList(s.env("TRUSTED_PROXIES", ""), s.TrustedDefault)
	for _, part := range ignored {
		s.Warn.Printf("TRUSTED_PROXIES: ignoring %s, it is not an IP address or network", settings.PyRepr(part))
	}
	for _, l := range []struct{ name, def string }{
		{"LOGIN_FAILURE_LIMIT", "30 per minute;200 per hour"}, {"OTP_FAILURE_LIMIT", "10 per minute;30 per hour"},
		{"RESTART_LIMIT", "3 per minute"}, {"RESTART_TOTAL_LIMIT", "10 per minute"},
	} {
		raw, set := s.Lookup(l.name)
		ratelimit.FailureLimit(raw, set, l.def, func(text string) {
			s.Warn.Printf("%s: %s is not a rate limit like '30 per minute;200 per hour', using %s", l.name, settings.PyRepr(text), settings.PyRepr(l.def))
		})
	}
}

func authEnabled(env string, saved any) string {
	switch strings.ToLower(settings.PyStrip(env)) {
	case "false", "0", "no":
		return "False"
	case "true", "1", "yes":
		return "True"
	}
	return settings.PyStr(settings.Truthy(saved))
}

func (s *Start) trusted() string {
	raw := s.env("TRUSTED_PROXIES", "")
	list, _ := gate.TrustedList(raw, s.TrustedDefault)
	return strings.Join(list, ", ")
}

func (s *Start) summary() {
	current := s.Settings.Load()
	text := func(key string) string {
		v, _ := current.Get(key)
		return settings.PyStr(v)
	}
	yes := func(key string) bool {
		v, _ := current.Get(key)
		return settings.Truthy(v)
	}
	or := func(v, def string) string {
		if v == "" {
			return def
		}
		return v
	}
	static, _, _ := s.Paths.Configured("static", current, s.Warn)
	enabled, _ := current.Get("auth_enabled")
	signIn := authEnabled(s.env("AUTH_ENABLED", ""), enabled)
	s.Info.Print(line)
	s.Info.Printf("Traefik Manager v%s", version.App)
	configs, _ := s.Configs()
	switch {
	case len(configs.Paths) > 1:
		for _, p := range configs.Paths {
			s.Info.Printf("Config File:    %s", p)
		}
	case settings.PyStrip(s.env("CONFIG_DIR", "")) != "":
		s.Info.Printf("Config Dir:     %s", settings.PyStrip(s.env("CONFIG_DIR", "")))
	case len(configs.Paths) == 1:
		s.Info.Printf("Config Path:    %s", configs.Paths[0])
	}
	s.Info.Printf("Settings Path:  %s", s.env("SETTINGS_PATH", s.Settings.Path))
	s.Info.Printf("Backup Dir:     %s", s.env("BACKUP_DIR", "/app/backups"))
	s.Info.Printf("Traefik API:    %s", pyurl.MaskLogin(text("traefik_api_url")))
	s.Info.Printf("Restart Method: %s", strings.ToLower(s.env("RESTART_METHOD", "proxy")))
	s.Info.Printf("Trusted Hops:   %d", gate.ProxyHops(s.env("PROXY_FIX_HOPS", "")))
	s.Info.Printf("Trusted Proxies: %s", s.trusted())
	s.Info.Printf("Static Config:  %s", or(static, "not configured"))
	s.Info.Printf("Domains:        %s", text("domains"))
	s.Info.Printf("Cert Resolver:  %s", or(text("cert_resolver"), "not set"))
	s.Info.Printf("Auth Enabled:   %s", signIn)
	oidc := yes("oidc_enabled")
	if oidc {
		s.Info.Printf("OIDC:           enabled (%s)", pyurl.MaskLogin(text("oidc_provider_url")))
	}
	if signIn == "False" && !oidc {
		if yes("auth_external_ack") {
			s.Info.Printf("Auth:           delegated to an external provider (acknowledged in Settings)")
		} else {
			s.Warn.Printf("SECURITY: no authentication is active - the web UI is publicly accessible. Enable a password or OIDC.")
		}
	}
	if oidc && settings.PyStrip(text("oidc_allowed_emails")) == "" && settings.PyStrip(text("oidc_allowed_groups")) == "" && !yes("oidc_allow_any_authenticated") {
		s.Warn.Printf("SECURITY: OIDC is enabled with no allowed emails/groups - logins are denied until you set an allowlist or enable 'Allow any authenticated account'.")
	}
	s.Info.Print(line)
}

func (s *Start) storage() {
	configs, _ := s.Configs()
	problems := s.Storage.Problems(configs.Paths)
	for _, p := range problems {
		s.Error.Printf("%s storage at %s is not writable (%s). Settings, backups and scheduled checks will not survive a restart. Check the volume or bind mount for this path.",
			p.Label, p.Path, p.Error)
	}
}

func (s *Start) proxies() {
	if settings.PyStrip(s.env("TRUSTED_PROXIES", "")) != "" {
		return
	}
	list := s.trusted()
	if s.TrustedDefault != gate.TrustedDefaultNarrow {
		s.Info.Printf("TRUSTED_PROXIES is not set, so forwarding headers are accepted from %s. Any host in "+
			"those ranges - another container on the same docker network, or any machine on the "+
			"LAN - can choose the client IP used for rate limits and the audit log, and the host "+
			"used to build the OIDC redirect_uri. Set TRUSTED_PROXIES to your proxy's address, "+
			"and OIDC_REDIRECT_URI to the URL registered with your provider.", list)
		return
	}
	s.Info.Printf("TRUSTED_PROXIES is not set, so forwarding headers are only read from %s (loopback and "+
		"Docker networks). If your reverse proxy connects from another address, set TRUSTED_PROXIES "+
		"to it, or every client shares the proxy's address for rate limits and the audit log. Any "+
		"container on those Docker networks can choose the client IP and the host used to build the "+
		"OIDC redirect_uri: set TRUSTED_PROXIES to your proxy's address, and OIDC_REDIRECT_URI to the "+
		"URL registered with your provider.", list)
	oidc, _ := s.Settings.Load().Get("oidc_enabled")
	if settings.Truthy(oidc) && settings.PyStrip(s.env("OIDC_REDIRECT_URI", "")) == "" {
		s.Warn.Printf("OIDC is on and OIDC_REDIRECT_URI is not set, so the sign-in callback URL is built from forwarding "+
			"headers, which are only read from %s. If your reverse proxy connects from another address, set "+
			"TRUSTED_PROXIES to it or set OIDC_REDIRECT_URI, or OIDC sign-in sends the wrong callback URL.", list)
	}
}
