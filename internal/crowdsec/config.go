package crowdsec

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	connectDefault    = 5
	readDefault       = 20
	alertLimitDefault = 500
	alertLimitMax     = 100000
	freshDefault      = 5
)

type Config struct {
	URL        string
	Key        string
	MachineID  string
	Password   string
	Files      reach.TLSFiles
	Connect    time.Duration
	Read       time.Duration
	Fresh      time.Duration
	AlertLimit int64
}

func setting(s yamlrt.Map, k string) string {
	v, ok := s.Get(k)
	if !ok {
		return ""
	}
	return settings.PyStrip(settings.PyStr(v))
}

func wholeNumber(raw string) (any, bool) {
	raw = settings.PyStrip(raw)
	if raw == "" {
		return nil, false
	}
	n, err := settings.PyIntCall(raw)
	return n, err == nil
}

func clamp(n any, lo, hi int64) int64 {
	if settings.IntCmp(n, lo) <= 0 {
		return lo
	}
	if settings.IntCmp(n, hi) >= 0 {
		return hi
	}
	return n.(int64)
}

func intEnv(getenv func(string) string, name string, fallback, lo, hi int64) int64 {
	raw := settings.PyStrip(getenv(name))
	if raw == "" {
		return clamp(fallback, lo, hi)
	}
	n, ok := wholeNumber(raw)
	if !ok {
		return fallback
	}
	return clamp(n, lo, hi)
}

func FromSettings(s yamlrt.Map, getenv func(string) string) Config {
	either := func(k, env string) string {
		if v := setting(s, k); v != "" {
			return v
		}
		return settings.PyStrip(getenv(env))
	}
	c := Config{
		URL:       either("crowdsec_lapi_url", "CROWDSEC_LAPI_URL"),
		Key:       either("crowdsec_api_key", "CROWDSEC_API_KEY"),
		MachineID: either("crowdsec_machine_id", "CROWDSEC_MACHINE_ID"),
		Password:  either("crowdsec_machine_password", "CROWDSEC_MACHINE_PASSWORD"),
		Files: reach.TLSFiles{
			Cert: either("crowdsec_client_cert", "CROWDSEC_CLIENT_CERT"),
			Key:  either("crowdsec_client_key", "CROWDSEC_CLIENT_KEY"),
			CA:   either("crowdsec_ca_cert", "CROWDSEC_CA_CERT"),
		},
		Connect: time.Duration(intEnv(getenv, "CROWDSEC_CONNECT_TIMEOUT", connectDefault, 1, 30)) * time.Second,
		Fresh:   time.Duration(intEnv(getenv, "CROWDSEC_STREAM_FRESH_SECONDS", freshDefault, 0, 3600)) * time.Second,
	}
	read, ok := wholeNumber(setting(s, "crowdsec_read_timeout"))
	if !ok || settings.IntCmp(read, 0) <= 0 {
		read = intEnv(getenv, "CROWDSEC_READ_TIMEOUT", readDefault, 1, 25)
	}
	c.Read = time.Duration(clamp(read, 1, 25)) * time.Second
	limit, ok := wholeNumber(setting(s, "crowdsec_alert_limit"))
	if !ok || settings.IntCmp(limit, 0) < 0 {
		limit = intEnv(getenv, "CROWDSEC_ALERT_LIMIT", alertLimitDefault, 0, alertLimitMax)
	}
	c.AlertLimit = clamp(limit, 0, alertLimitMax)
	return c
}

func (c Config) HasCert() bool { return c.Files.Cert != "" && c.Files.Key != "" }

func (c Config) HasMachine() bool { return (c.MachineID != "" && c.Password != "") || c.HasCert() }

func (c Config) base() string { return strings.TrimRight(c.URL, "/") }

func (c Config) files() reach.TLSFiles {
	if c.HasCert() {
		return c.Files
	}
	return reach.TLSFiles{CA: c.Files.CA}
}

func (c Config) fingerprint() string {
	sum := sha256.Sum256([]byte(strings.Join([]string{c.URL, c.Key, c.Files.Cert, c.Files.CA}, "|")))
	return hex.EncodeToString(sum[:])[:16]
}

type identity struct {
	url, key, machine, password string
	files                       reach.TLSFiles
}

func (c Config) identity() identity {
	return identity{url: c.base(), key: c.Key, machine: c.MachineID, password: c.Password, files: c.Files}
}
