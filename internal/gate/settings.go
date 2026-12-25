package gate

import (
	"crypto/sha256"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type Settings struct {
	AuthEnabled        bool
	OIDCEnabled        bool
	SessionEpoch       int64
	MustChangePassword bool
	SetupComplete      bool
	APIKeyHashes       []string
	DefaultLanguage    string
	Locked             error
}

func defaultSettings(getenv func(string) string) Settings {
	return Settings{AuthEnabled: true, OIDCEnabled: envBool(getenv("OIDC_ENABLED"), false)}
}

func envBool(raw string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return fallback
}

type SettingsFile struct {
	Path   string
	Getenv func(string) string
	Watch  *settings.Watch

	mu    sync.Mutex
	sum   [32]byte
	have  bool
	last  Settings
	held  settings.Held
	epoch int64
}

const maxStrDigits = 4300

func (f *SettingsFile) Load() Settings {
	s, lost := f.read()
	if lost {
		s, _ = f.read()
	}
	return s
}

func (f *SettingsFile) locked(s Settings, why error) Settings {
	s.Locked = why
	if f.Watch != nil {
		s.SessionEpoch = f.epoch
	}
	return s
}

func (f *SettingsFile) read() (Settings, bool) {
	getenv := f.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	blob, missing, err := settings.ReadFile(f.Path)
	f.mu.Lock()
	defer f.mu.Unlock()
	if missing {
		if why := f.Watch.Missing(); why != nil {
			return f.locked(defaultSettings(getenv), why), true
		}
		return defaultSettings(getenv), false
	}
	if err != nil {
		return f.locked(defaultSettings(getenv), err), false
	}
	if sum := sha256.Sum256(blob); !f.have || sum != f.sum {
		f.last, f.held = parseHeld(blob, getenv)
		f.sum, f.have = sum, true
	}
	if f.last.Locked != nil {
		return f.locked(f.last, f.last.Locked), false
	}
	if why := f.Watch.Accept(blob, f.held); why != nil {
		return f.locked(defaultSettings(getenv), why), true
	}
	f.epoch = f.last.SessionEpoch
	return f.last, false
}

func parseSettings(blob []byte, getenv func(string) string) Settings {
	s, _ := parseHeld(blob, getenv)
	return s
}

func parseHeld(blob []byte, getenv func(string) string) (Settings, settings.Held) {
	s := defaultSettings(getenv)
	data, err := settings.Document(blob)
	if err == nil {
		err = settings.Problem(data)
	}
	if err != nil {
		s.Locked = err
		return s, settings.Held{}
	}
	flag := func(key string, to *bool) {
		if v, ok := data.Get(key); ok {
			*to = settings.Truthy(v)
		}
	}
	flag("auth_enabled", &s.AuthEnabled)
	flag("must_change_password", &s.MustChangePassword)
	flag("setup_complete", &s.SetupComplete)
	flag("oidc_enabled", &s.OIDCEnabled)
	if v, ok := data.Get("session_epoch"); ok {
		s.SessionEpoch = epoch(v)
	}
	if hash, ok := data.Get("password_hash"); ok && settings.PyStrip(settings.PyStr(hash)) != "" {
		if _, ok := data.Get("otp_enabled"); !ok {
			s.SetupComplete = true
		}
	}
	s.APIKeyHashes = keyHashes(data)
	if v, ok := data.Get("default_language"); ok && settings.Truthy(v) {
		if text, isText := v.(string); isText {
			s.DefaultLanguage = settings.PyStrip(text)
		}
	}
	return s, settings.HeldIn(data)
}

func epoch(v any) int64 {
	n, err := settings.PyIntCall(v)
	if err != nil || settings.IntCmp(n, 0) < 0 {
		return 0
	}
	if small, ok := n.(int64); ok {
		return small
	}
	return math.MaxInt64
}

func keyHashes(data yamlrt.Map) []string {
	if v, ok := data.Get("api_keys"); ok {
		if list, isList := v.([]any); isList {
			var out []string
			for _, k := range list {
				m, _ := k.(yamlrt.Map)
				name, _ := m.Get("name")
				hash, _ := m.Get("hash")
				preview, _ := m.Get("preview")
				if settings.Truthy(name) && settings.Truthy(hash) && settings.Truthy(preview) {
					out = append(out, settings.PyStr(hash))
				}
			}
			return out
		}
	}
	if v, ok := data.Get("api_key_hash"); ok {
		if hash := settings.PyStrip(settings.PyStr(v)); hash != "" {
			return []string{hash}
		}
	}
	return nil
}

var pyIntText = regexp.MustCompile(`^[+-]?[0-9](_?[0-9])*$`)

func pyInt(v any) (int64, bool, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true, false
		}
		return 0, true, false
	case int:
		return int64(x), true, false
	case int64:
		return x, true, false
	case uint64:
		if x > math.MaxInt64 {
			return math.MaxInt64, true, false
		}
		return int64(x), true, false
	case float64:
		if math.IsNaN(x) {
			return 0, false, false
		}
		if math.IsInf(x, 0) {
			return 0, false, true
		}
		if x >= math.MaxInt64 {
			return math.MaxInt64, true, false
		}
		if x <= math.MinInt64 {
			return math.MinInt64, true, false
		}
		return int64(x), true, false
	case string:
		t := settings.IntText(x)
		if !pyIntText.MatchString(t) {
			return 0, false, false
		}
		digits := strings.ReplaceAll(t, "_", "")
		if len(strings.TrimLeft(digits, "+-")) > maxStrDigits {
			return 0, false, false
		}
		n, err := strconv.ParseInt(digits, 10, 64)
		if err != nil {
			if strings.HasPrefix(t, "-") {
				return math.MinInt64, true, false
			}
			return math.MaxInt64, true, false
		}
		return n, true, false
	}
	return 0, false, false
}
