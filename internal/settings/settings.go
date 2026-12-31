package settings

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

var OptionalTabs = []string{"dashboard", "routemap", "docker", "kubernetes", "swarm", "nomad", "ecs", "consulcatalog", "redis", "etcd", "consul", "zookeeper", "http_provider", "file_external", "internal", "certs", "tls", "crowdsec", "plugins", "logs", "static"}

var carried = []string{"domains", "cert_resolver", "traefik_api_url", "auth_enabled", "password_hash", "visible_tabs"}

const maxSettingsBytes = 16 << 20

type Store struct {
	Path     string
	Env      func(string) (string, bool)
	Secrets  *auth.Secrets
	Catalogs *i18n.Catalogs
	Info     *log.Logger
	Warn     *log.Logger
	Error    *log.Logger

	KeepOwner bool
	Unmoved   func() bool
	Watch     *Watch

	stateMu    sync.Mutex
	unreadable string
	loadSeq    atomic.Uint64
	appliedSeq uint64

	mu         sync.Mutex
	cacheSum   [32]byte
	cacheHave  bool
	cache      yamlrt.Map
	cacheState loadState
	cacheHeld  Held
}

type loadState struct {
	unreadable string
	reason     error
	lost       bool
}

func (s *Store) lookup(k string) (string, bool) {
	if s.Env == nil {
		return os.LookupEnv(k)
	}
	return s.Env(k)
}

func (s *Store) getenv(k string) string {
	v, _ := s.lookup(k)
	return v
}

func (s *Store) infof(format string, args ...any) {
	if s.Info != nil {
		s.Info.Printf(format, args...)
	}
}

func (s *Store) warnf(format string, args ...any) {
	if s.Warn != nil {
		s.Warn.Printf(format, args...)
	}
}

func (s *Store) errorf(format string, args ...any) {
	if s.Error != nil {
		s.Error.Printf(format, args...)
	}
}

func (s *Store) Unreadable() string {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	return s.unreadable
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func envBool(raw string, fallback bool) bool {
	switch strings.ToLower(pyStrip(raw)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return fallback
}

func envInt(raw string, def int64, set bool) (int64, error) {
	if !set {
		return def, nil
	}
	v, ok := pyInt(raw)
	if !ok {
		return 0, errors.New("invalid literal for int(): " + strconv.Quote(raw))
	}
	n, isInt := v.(int64)
	if !isInt {
		return 0, errors.New("integer too large")
	}
	return n, nil
}

var domainSep = regexp.MustCompile(`[\s,\x1c-\x1f\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}]+`)

func ParseDomains(raw any) []any {
	items, ok := raw.([]any)
	if !ok {
		items = []any{raw}
	}
	out := []any{}
	seen := map[string]bool{}
	for _, item := range items {
		if item == nil {
			continue
		}
		for _, part := range domainSep.Split(pyStr(item), -1) {
			d := strings.ToLower(pyStrip(part))
			if d != "" && !seen[d] {
				seen[d] = true
				out = append(out, d)
			}
		}
	}
	return out
}

func (s *Store) SafeAPIURL(u string) string { return s.safeAPIURL(u) }

func (s *Store) safeAPIURL(u string) string { return SafeAPIURLTo(u, s.Warn) }

func SafeAPIURLTo(u string, warn *log.Logger) string {
	u = pyStrip(u)
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return u
	}
	if warn != nil {
		warn.Printf("Blocked unsafe API URL: %s", pyRepr(pyurl.ForLog(u)))
	}
	return ""
}

var stepRe = regexp.MustCompile(`^[0-9]{1,6}$`)

const (
	logLineMax = 50000
)

var defaultLogLineSteps = []any{int64(100), int64(200), int64(500), int64(1000)}

const LogLineMax = int64(logLineMax)

func DefaultLogLineSteps() []any { return append([]any(nil), defaultLogLineSteps...) }

func ParseLogLineSteps(value any) ([]any, string) {
	var items []any
	switch x := value.(type) {
	case string:
		for _, p := range strings.Split(x, ",") {
			items = append(items, pyStrip(p))
		}
	case []any:
		items = x
	default:
		return nil, "count"
	}
	if len(items) != 4 {
		return nil, "count"
	}
	var steps []int64
	for _, item := range items {
		var n int64
		switch x := item.(type) {
		case bool:
			return nil, "range"
		case int64:
			n = x
		case string:
			t := pyStrip(x)
			if !stepRe.MatchString(t) {
				return nil, "range"
			}
			n, _ = strconv.ParseInt(t, 10, 64)
		default:
			return nil, "range"
		}
		if n < 1 || n > logLineMax {
			return nil, "range"
		}
		steps = append(steps, n)
	}
	seen := map[int64]bool{}
	for _, n := range steps {
		if seen[n] {
			return nil, "duplicate"
		}
		seen[n] = true
	}
	for i := 1; i < len(steps); i++ {
		for j := i; j > 0 && steps[j] < steps[j-1]; j-- {
			steps[j], steps[j-1] = steps[j-1], steps[j]
		}
	}
	out := make([]any, len(steps))
	for i, n := range steps {
		out[i] = n
	}
	return out, ""
}

func (s *Store) envLogLineSteps() []any {
	raw := pyStrip(s.getenv("LOG_LINE_STEPS"))
	if raw != "" {
		steps, errCode := ParseLogLineSteps(raw)
		if steps != nil {
			return steps
		}
		s.warnf("LOG_LINE_STEPS ignored (%s): give 4 different whole numbers from 1 to %d, comma separated", errCode, logLineMax)
	}
	return append([]any(nil), defaultLogLineSteps...)
}

var (
	uiPrefBools      = []string{"showStatCards", "compactStatCards", "showEntrypoints", "showPqCard", "pqWhole", "showDocsLink", "showApiLink", "showShortcutsBtn", "showIpDiagBtn", "showTraefikBadge", "showTmBadge", "showRouteIcons", "logsAutoRefresh", "showLangPicker", "navFoldProviders"}
	uiPrefViews      = []string{"routeViewMode", "mwViewMode", "svcViewMode"}
	uiPrefLines      = []string{"logLines", "pqLines"}
	staticSections   = []string{"entrypoints", "resolvers", "providers", "api", "log", "observability", "system", "plugins"}
	settingsSections = []string{"connection", "routes", "system", "auth", "backups", "ui", "notifications", "agents", "agent-keys", "about"}
)

var navTabs = append([]string{"services", "middlewares", "live"}, OptionalTabs...)

var ThemePresets = []string{"default", "classic", "graphite", "clay", "black", "harbor"}

var accentRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func choice(prefs yamlrt.Map, out yamlrt.Map, key string, allowed []string, alias map[string]string) yamlrt.Map {
	if v, ok := prefs.Get(key); ok {
		t := strings.ToLower(pyStrip(pyStr(v)))
		if a, ok := alias[t]; ok {
			t = a
		}
		if contains(allowed, t) {
			out = append(out, yamlrt.Item{Key: key, Value: t})
		}
	}
	return out
}

func SanitizeVisibleTabs(v any) yamlrt.Map {
	out := yamlrt.Map{}
	tabs, _ := v.(yamlrt.Map)
	for _, it := range tabs {
		if contains(OptionalTabs, it.Key) {
			out = append(out, yamlrt.Item{Key: it.Key, Value: truthy(it.Value)})
		}
	}
	return out
}

func SanitizeUIPrefs(v any) yamlrt.Map {
	prefs, ok := v.(yamlrt.Map)
	out := yamlrt.Map{}
	if !ok {
		return out
	}
	for _, k := range uiPrefBools {
		if x, ok := prefs.Get(k); ok {
			out = append(out, yamlrt.Item{Key: k, Value: truthy(x)})
		}
	}
	for _, k := range uiPrefViews {
		out = choice(prefs, out, k, []string{"grid", "list"}, nil)
	}
	out = choice(prefs, out, "statBarScope", []string{"all", "dashboard"}, nil)
	out = choice(prefs, out, "layoutMode", []string{"fluid", "fixed"}, map[string]string{"classic": "fixed", "modern": "fluid"})
	out = choice(prefs, out, "dashPodDensity", []string{"list", "icons"}, nil)
	out = choice(prefs, out, "staticPlacement", []string{"off", "settings", "tab"}, nil)
	out = choice(prefs, out, "themePreset", ThemePresets, nil)
	out = choice(prefs, out, "contrast", []string{"normal", "high"}, nil)
	out = choice(prefs, out, "density", []string{"comfortable", "compact"}, nil)
	out = choice(prefs, out, "dashColumns", []string{"auto", "1", "2", "3", "4"}, nil)
	out = choice(prefs, out, "startTab", append([]string{""}, navTabs...), nil)
	if v, ok := prefs.Get("accentColor"); ok {
		if text, isText := v.(string); isText && (text == "" || accentRe.MatchString(text)) {
			out = append(out, yamlrt.Item{Key: "accentColor", Value: strings.ToLower(text)})
		}
	}
	for _, k := range uiPrefLines {
		if x, ok := prefs.Get(k); ok {
			if str, isStr := x.(string); isStr && stepRe.MatchString(pyStrip(str)) {
				n, _ := strconv.ParseInt(pyStrip(str), 10, 64)
				x = n
			}
			if n, isInt := x.(int64); isInt && n >= 1 && n <= logLineMax {
				out = append(out, yamlrt.Item{Key: k, Value: n})
			}
		}
	}
	for _, sec := range []struct {
		key     string
		allowed []string
	}{{"staticOpenSections", staticSections}, {"settingsOpenSections", settingsSections},
		{"navOrder", navTabs}, {"navPinned", navTabs}, {"navHidden", []string{"middlewares", "live"}},
		{"dashFields", []string{"domain", "service", "provider", "entrypoints", "middlewares", "status"}}} {
		if x, ok := prefs.Get(sec.key); ok {
			if list, isList := x.([]any); isList {
				seen := []any{}
				var names []string
				for _, item := range list {
					t := pyStrip(pyStr(item))
					if contains(sec.allowed, t) && !contains(names, t) {
						names = append(names, t)
						seen = append(seen, t)
					}
				}
				out = append(out, yamlrt.Item{Key: sec.key, Value: seen})
			}
		}
	}
	return out
}

var (
	ChannelKinds      = []string{"discord", "slack", "ntfy", "generic", "gotify", "pushover", "pushbullet", "telegram", "unifiedpush"}
	ChannelCategories = []string{"config", "backup", "security", "traefik", "certs", "crowdsec", "agent", "update"}
	ChannelSeverities = []string{"info", "success", "warning", "error"}
	ChannelDigests    = []string{"immediate", "hourly", "daily"}
)

func get(m yamlrt.Map, key string, def any) any {
	if v, ok := m.Get(key); ok {
		return v
	}
	return def
}

func runes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func pyTitle(s string) string {
	var b strings.Builder
	prevCased := false
	for _, r := range s {
		if prevCased {
			b.WriteString(strings.ToLower(string(r)))
		} else {
			b.WriteString(strings.ToTitle(string(r)))
		}
		prevCased = strings.ToLower(string(r)) != strings.ToUpper(string(r))
	}
	return b.String()
}

func (s *Store) decrypt(v any) string {
	str, ok := v.(string)
	if !ok || str == "" {
		if !truthy(v) {
			return ""
		}
		str = pyStr(v)
	}
	return s.Secrets.Decrypt(str)
}

func (s *Store) parseChannels(raw any) []any {
	list, _ := raw.([]any)
	out := []any{}
	for _, item := range list {
		c, ok := item.(yamlrt.Map)
		if !ok {
			continue
		}
		kind := strings.ToLower(pyStrip(pyStr(get(c, "kind", ""))))
		if !contains(ChannelKinds, kind) {
			continue
		}
		cats := []any{}
		if rawCats := get(c, "categories", nil); truthy(rawCats) {
			if cl, isList := rawCats.([]any); isList {
				for _, x := range cl {
					if cs, isStr := x.(string); isStr && contains(ChannelCategories, cs) {
						cats = append(cats, cs)
					}
				}
			} else if cs, isStr := rawCats.(string); isStr {
				for _, r := range cs {
					if contains(ChannelCategories, string(r)) {
						cats = append(cats, string(r))
					}
				}
			} else if cm, isMap := rawCats.(yamlrt.Map); isMap {
				for _, it := range cm {
					if contains(ChannelCategories, it.Key) {
						cats = append(cats, it.Key)
					}
				}
			} else {
				continue
			}
		}
		if channelOverflow(c) {
			continue
		}
		if len(cats) == 0 {
			for _, x := range ChannelCategories {
				cats = append(cats, x)
			}
		}
		sev := strings.ToLower(pyStrip(pyStr(get(c, "min_severity", "info"))))
		if !contains(ChannelSeverities, sev) {
			sev = "info"
		}
		digest := strings.ToLower(pyStrip(pyStr(get(c, "digest", "immediate"))))
		if !contains(ChannelDigests, digest) {
			digest = "immediate"
		}
		id := runes(pyStrip(pyStr(get(c, "id", ""))), 40)
		if id == "" {
			id = newChannelID()
		}
		name := runes(pyStrip(pyStr(get(c, "name", ""))), 60)
		if name == "" {
			name = pyTitle(kind)
		}
		out = append(out, yamlrt.Map{
			{Key: "id", Value: id},
			{Key: "name", Value: name},
			{Key: "kind", Value: kind},
			{Key: "enabled", Value: truthy(get(c, "enabled", true))},
			{Key: "url", Value: runes(pyStrip(pyStr(get(c, "url", ""))), 500)},
			{Key: "token", Value: s.decrypt(get(c, "token", ""))},
			{Key: "token2", Value: s.decrypt(get(c, "token2", ""))},
			{Key: "username", Value: runes(pyStrip(pyStr(get(c, "username", ""))), 100)},
			{Key: "password", Value: s.decrypt(get(c, "password", ""))},
			{Key: "categories", Value: cats},
			{Key: "min_severity", Value: sev},
			{Key: "digest", Value: digest},
			{Key: "quiet_hours", Value: runes(pyStrip(pyStr(get(c, "quiet_hours", ""))), 11)},
			{Key: "break_through", Value: truthy(get(c, "break_through", false))},
		})
	}
	return out
}

var newChannelID = func() string {
	return "ch_" + auth.NewCSRFToken()[:8]
}

var apiKeyIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}\n?$`)

func APIKeyID(entry yamlrt.Map, taken map[string]bool) string {
	current := ""
	if v := get(entry, "id", nil); truthy(v) {
		current = pyStr(v)
	}
	if apiKeyIDRe.MatchString(current) && !taken[current] {
		return current
	}
	seed := pyStr(get(entry, "hash", ""))
	for n := 0; ; n++ {
		sum := sha256.Sum256([]byte(seed + "#" + strconv.Itoa(n)))
		candidate := "k" + hex.EncodeToString(sum[:])[:16]
		if !taken[candidate] {
			return candidate
		}
	}
}

func (s *Store) Defaults() (yamlrt.Map, error) {
	rawDomains, ok := s.lookup("DOMAINS")
	if !ok {
		rawDomains = "example.com"
	}
	domains := ParseDomains(rawDomains)
	if len(domains) == 0 {
		domains = []any{"example.com"}
	}
	envOr := func(k, def string) string {
		if v, ok := s.lookup(k); ok {
			return v
		}
		return def
	}
	envIntOr := func(k string, def int64) (int64, error) {
		v, ok := s.lookup(k)
		if !ok {
			return def, nil
		}
		return envInt(v, def, true)
	}
	agentRate, err := envIntOr("AGENT_API_RATE_LIMIT", 30)
	if err != nil {
		return nil, err
	}
	keep, err := envIntOr("BACKUP_KEEP_COUNT", 0)
	if err != nil {
		return nil, err
	}
	tabs := yamlrt.Map{}
	for _, t := range OptionalTabs {
		tabs = append(tabs, yamlrt.Item{Key: t, Value: false})
	}
	return yamlrt.Map{
		{Key: "domains", Value: domains},
		{Key: "cert_resolver", Value: envOr("CERT_RESOLVER", "cloudflare")},
		{Key: "traefik_api_url", Value: envOr("TRAEFIK_API_URL", "http://traefik:8080")},
		{Key: "auth_enabled", Value: true},
		{Key: "auth_external_ack", Value: false},
		{Key: "password_hash", Value: ""},
		{Key: "visible_tabs", Value: tabs},
		{Key: "must_change_password", Value: false},
		{Key: "setup_password_reset", Value: false},
		{Key: "setup_complete", Value: false},
		{Key: "session_epoch", Value: int64(0)},
		{Key: "admin_password_fp", Value: ""},
		{Key: "otp_secret", Value: ""},
		{Key: "otp_enabled", Value: false},
		{Key: "disabled_routes", Value: yamlrt.Map{}},
		{Key: "managed_middlewares", Value: yamlrt.Map{}},
		{Key: "api_keys", Value: []any{}},
		{Key: "api_key_enabled", Value: false},
		{Key: "self_route", Value: yamlrt.Map{{Key: "domain", Value: ""}, {Key: "service_url", Value: ""}}},
		{Key: "acme_json_path", Value: ""},
		{Key: "access_log_path", Value: ""},
		{Key: "static_config_path", Value: ""},
		{Key: "oidc_enabled", Value: envBool(s.getenv("OIDC_ENABLED"), false)},
		{Key: "oidc_provider_url", Value: envOr("OIDC_PROVIDER_URL", "")},
		{Key: "oidc_client_id", Value: envOr("OIDC_CLIENT_ID", "")},
		{Key: "oidc_client_secret", Value: envOr("OIDC_CLIENT_SECRET", "")},
		{Key: "oidc_display_name", Value: envOr("OIDC_DISPLAY_NAME", "OIDC")},
		{Key: "oidc_allowed_emails", Value: envOr("OIDC_ALLOWED_EMAILS", "")},
		{Key: "oidc_allowed_groups", Value: envOr("OIDC_ALLOWED_GROUPS", "")},
		{Key: "oidc_groups_claim", Value: envOr("OIDC_GROUPS_CLAIM", "groups")},
		{Key: "oidc_allow_any_authenticated", Value: envBool(s.getenv("OIDC_ALLOW_ANY_AUTHENTICATED"), false)},
		{Key: "oidc_auto_login", Value: envBool(s.getenv("OIDC_AUTO_LOGIN"), false)},
		{Key: "default_theme", Value: "dark"},
		{Key: "default_language", Value: ""},
		{Key: "ui_prefs", Value: yamlrt.Map{}},
		{Key: "geoip_enabled", Value: false},
		{Key: "geoip_db_path", Value: ""},
		{Key: "route_check_enabled", Value: true},
		{Key: "route_check_interval", Value: int64(300)},
		{Key: "provider_tabs_seen", Value: []any{}},
		{Key: "notification_channels", Value: []any{}},
		{Key: "notifications_read_until", Value: int64(0)},
		{Key: "webhook_url", Value: ""},
		{Key: "webhook_type", Value: "discord"},
		{Key: "webhook_username", Value: ""},
		{Key: "webhook_password", Value: ""},
		{Key: "crowdsec_lapi_url", Value: ""},
		{Key: "crowdsec_api_key", Value: ""},
		{Key: "crowdsec_machine_id", Value: ""},
		{Key: "crowdsec_machine_password", Value: ""},
		{Key: "crowdsec_client_cert", Value: ""},
		{Key: "crowdsec_client_key", Value: ""},
		{Key: "crowdsec_ca_cert", Value: ""},
		{Key: "crowdsec_read_timeout", Value: ""},
		{Key: "crowdsec_alert_limit", Value: ""},
		{Key: "traefik_api_user", Value: envOr("TRAEFIK_API_USER", "")},
		{Key: "traefik_api_password", Value: envOr("TRAEFIK_API_PASSWORD", "")},
		{Key: "git_backup_enabled", Value: false},
		{Key: "git_backup_repo", Value: ""},
		{Key: "git_backup_branch", Value: "main"},
		{Key: "git_backup_username", Value: ""},
		{Key: "git_backup_token", Value: ""},
		{Key: "git_backup_commit_message", Value: "traefik-manager: {action} at {timestamp}"},
		{Key: "git_backup_auto_push", Value: true},
		{Key: "agent_api_rate_limit", Value: agentRate},
		{Key: "backup_keep_count", Value: keep},
		{Key: "log_line_steps", Value: s.envLogLineSteps()},
	}, nil
}

type merger struct {
	m     yamlrt.Map
	index map[string]int
}

func newMerger(defaults yamlrt.Map) *merger {
	mg := &merger{m: append(yamlrt.Map(nil), defaults...), index: map[string]int{}}
	for i, it := range mg.m {
		mg.index[it.Key] = i
	}
	return mg
}

func (mg *merger) set(k string, v any) {
	if i, ok := mg.index[k]; ok {
		mg.m[i].Value = v
		return
	}
	mg.index[k] = len(mg.m)
	mg.m = append(mg.m, yamlrt.Item{Key: k, Value: v})
}

func (mg *merger) get(k string) any {
	if i, ok := mg.index[k]; ok {
		return mg.m[i].Value
	}
	return nil
}

var errOverflow = errors.New("cannot convert float infinity to integer")

func clampInt(v any, floor int64) any {
	if intCmp(v, floor) < 0 {
		return floor
	}
	return v
}

func pyIntStrict(v any) (any, bool, error) {
	if f, ok := v.(float64); ok && math.IsInf(f, 0) {
		return nil, false, errOverflow
	}
	n, ok := pyInt(v)
	return n, ok, nil
}

func (s *Store) Load() yamlrt.Map {
	out, _ := s.load()
	return out
}

func (s *Store) LoadState() (yamlrt.Map, string) {
	out, st := s.load()
	if out == nil && st.unreadable == "" {
		st.unreadable = "settings defaults could not be built"
	}
	return out, st.unreadable
}

func (s *Store) load() (yamlrt.Map, loadState) {
	out, st, seq := s.read()
	if st.lost {
		out, st, seq = s.read()
	}
	if out != nil {
		s.applyState(seq, st)
	}
	return out, st
}

func (s *Store) accept(blob []byte, held Held, st loadState) loadState {
	if st.unreadable != "" {
		return st
	}
	return s.lostState(s.Watch.Accept(blob, held))
}

func (s *Store) lostState(err error) loadState {
	if err == nil {
		return loadState{}
	}
	return loadState{unreadable: s.Path + " lost settings while Traefik Manager was running", reason: err, lost: true}
}

func (s *Store) read() (yamlrt.Map, loadState, uint64) {
	seq := s.loadSeq.Add(1)
	defaults, err := s.Defaults()
	if err != nil {
		s.warnf("%v", err)
		return nil, loadState{}, seq
	}
	blob, missing, err := ReadFile(s.Path)
	if missing {
		return defaults, s.lostState(s.Watch.Missing()), seq
	}
	if err != nil {
		st := loadState{unreadable: s.Path + " exists but could not be read", reason: err}
		return defaults, st, seq
	}
	sum := sha256.Sum256(blob)
	s.mu.Lock()
	if s.cacheHave && sum == s.cacheSum {
		out, st, held := deepCopy(s.cache).(yamlrt.Map), s.cacheState, s.cacheHeld
		s.mu.Unlock()
		if st = s.accept(blob, held, st); st.lost {
			out = defaults
		}
		return out, st, seq
	}
	s.mu.Unlock()
	data, st := s.document(blob)
	out, err := s.merge(defaults, data)
	if err != nil {
		out, st = defaults, loadState{unreadable: s.Path + " holds a value that cannot be used", reason: err}
	}
	held := HeldIn(data)
	s.mu.Lock()
	s.cacheSum, s.cacheHave, s.cache, s.cacheState, s.cacheHeld = sum, true, deepCopy(out).(yamlrt.Map), st, held
	s.mu.Unlock()
	if st = s.accept(blob, held, st); st.lost {
		out = defaults
	}
	return out, st, seq
}

func (s *Store) applyState(seq uint64, st loadState) {
	s.stateMu.Lock()
	if seq < s.appliedSeq {
		s.stateMu.Unlock()
		return
	}
	s.appliedSeq = seq
	first := st.unreadable != "" && s.unreadable == ""
	s.unreadable = st.unreadable
	s.stateMu.Unlock()
	if first {
		s.errorf("%s - keeping the existing configuration locked instead of treating this as a first run. Fix or restore the file, then reload.", st.unreadable)
		if st.reason != nil {
			s.errorf("%s: %v", s.Path, st.reason)
		}
	}
}

func deepCopy(v any) any {
	switch x := v.(type) {
	case yamlrt.Map:
		out := make(yamlrt.Map, len(x))
		for i, it := range x {
			out[i] = yamlrt.Item{Key: it.Key, Value: deepCopy(it.Value)}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = deepCopy(e)
		}
		return out
	}
	return v
}

func (s *Store) normalizeLang(v any) string {
	if !truthy(v) {
		return ""
	}
	if s.Catalogs == nil {
		return pyStrip(pyStr(v))
	}
	return s.Catalogs.Normalize(pyStr(v))
}

func (s *Store) merge(defaults, data yamlrt.Map) (yamlrt.Map, error) {
	if err := defaultsError(data); err != nil {
		return nil, err
	}
	mg := newMerger(defaults)
	has := func(k string) (any, bool) { return data.Get(k) }
	strField := func(k string) {
		if v, ok := has(k); ok {
			mg.set(k, pyStrip(pyStr(v)))
		}
	}
	boolField := func(k string) {
		if v, ok := has(k); ok {
			mg.set(k, truthy(v))
		}
	}
	if v, ok := has("domains"); ok {
		if _, isList := v.([]any); isList {
			mg.set("domains", ParseDomains(v))
		}
	}
	strField("cert_resolver")
	if v, ok := has("traefik_api_url"); ok {
		u := s.safeAPIURL(pyStr(v))
		if u == "" {
			u = get(defaults, "traefik_api_url", "").(string)
		}
		mg.set("traefik_api_url", u)
	}
	boolField("auth_enabled")
	boolField("auth_external_ack")
	strField("password_hash")
	if v, ok := has("visible_tabs"); ok {
		if vt, isMap := v.(yamlrt.Map); isMap {
			out := yamlrt.Map{}
			for _, t := range OptionalTabs {
				x, present := vt.Get(t)
				out = append(out, yamlrt.Item{Key: t, Value: present && truthy(x)})
			}
			mg.set("visible_tabs", out)
		}
	}
	boolField("must_change_password")
	boolField("setup_password_reset")
	boolField("setup_complete")
	if v, ok := has("session_epoch"); ok {
		if n, isInt := pyInt(v); isInt {
			mg.set("session_epoch", clampInt(n, 0))
		} else {
			mg.set("session_epoch", int64(0))
		}
	}
	if v, ok := has("admin_password_fp"); ok {
		if truthy(v) {
			mg.set("admin_password_fp", pyStrip(pyStr(v)))
		} else {
			mg.set("admin_password_fp", "")
		}
	}
	if v, ok := has("otp_secret"); ok {
		mg.set("otp_secret", s.Secrets.Decrypt(pyStrip(pyStr(v))))
	}
	if v, ok := has("otp_enabled"); ok {
		mg.set("otp_enabled", truthy(v))
	} else if truthy(mg.get("password_hash")) {
		mg.set("setup_complete", true)
	}
	if v, ok := has("disabled_routes"); ok {
		if m, isMap := v.(yamlrt.Map); isMap {
			mg.set("disabled_routes", m)
		}
	}
	if v, ok := has("managed_middlewares"); ok {
		if m, isMap := v.(yamlrt.Map); isMap {
			mg.set("managed_middlewares", m)
		}
	}
	keysV, keysOK := has("api_keys")
	keysList, keysIsList := keysV.([]any)
	if keysOK && keysIsList {
		keys := []any{}
		seen := map[string]bool{}
		for _, k := range keysList {
			m, isMap := k.(yamlrt.Map)
			if !isMap || !truthy(get(m, "name", nil)) || !truthy(get(m, "hash", nil)) || !truthy(get(m, "preview", nil)) {
				continue
			}
			id := APIKeyID(m, seen)
			seen[id] = true
			keys = append(keys, yamlrt.Map{
				{Key: "id", Value: id},
				{Key: "name", Value: runes(pyStr(get(m, "name", nil)), 50)},
				{Key: "hash", Value: pyStr(get(m, "hash", nil))},
				{Key: "preview", Value: pyStr(get(m, "preview", nil))},
				{Key: "created_at", Value: pyStr(get(m, "created_at", ""))},
			})
		}
		mg.set("api_keys", keys)
	} else if v, ok := has("api_key_hash"); ok && pyStrip(pyStr(v)) != "" {
		h := pyStrip(pyStr(v))
		preview := ""
		if p, ok := has("api_key_preview"); ok {
			preview = pyStrip(pyStr(p))
		}
		mg.set("api_keys", []any{yamlrt.Map{
			{Key: "id", Value: APIKeyID(yamlrt.Map{{Key: "hash", Value: h}}, map[string]bool{})},
			{Key: "name", Value: "Default"},
			{Key: "hash", Value: h},
			{Key: "preview", Value: preview},
			{Key: "created_at", Value: ""},
		}})
	}
	mg.set("api_key_enabled", len(mg.get("api_keys").([]any)) > 0)
	if v, ok := has("self_route"); ok {
		if sr, isMap := v.(yamlrt.Map); isMap {
			router := pyStrip(pyStr(get(sr, "router_name", "traefik-manager")))
			if router == "" {
				router = "traefik-manager"
			}
			mg.set("self_route", yamlrt.Map{
				{Key: "domain", Value: pyStrip(pyStr(get(sr, "domain", "")))},
				{Key: "service_url", Value: pyStrip(pyStr(get(sr, "service_url", "")))},
				{Key: "router_name", Value: router},
				{Key: "entry_point", Value: pyStrip(pyStr(get(sr, "entry_point", "")))},
			})
		}
	}
	strField("acme_json_path")
	strField("access_log_path")
	strField("static_config_path")
	boolField("oidc_enabled")
	strField("oidc_provider_url")
	strField("oidc_client_id")
	if v, ok := has("oidc_client_secret"); ok {
		mg.set("oidc_client_secret", s.Secrets.Decrypt(pyStrip(pyStr(v))))
	}
	strField("oidc_display_name")
	strField("oidc_allowed_emails")
	strField("oidc_allowed_groups")
	boolField("oidc_allow_any_authenticated")
	boolField("oidc_allow_http")
	strField("oidc_groups_claim")
	boolField("oidc_auto_login")
	if v, ok := has("default_theme"); ok {
		t := strings.ToLower(pyStrip(pyStr(v)))
		if !contains([]string{"dark", "light", "system"}, t) {
			t = "dark"
		}
		mg.set("default_theme", t)
	}
	if v, ok := has("default_language"); ok {
		mg.set("default_language", s.normalizeLang(v))
	}
	if v, ok := has("ui_prefs"); ok {
		if _, isMap := v.(yamlrt.Map); isMap {
			mg.set("ui_prefs", SanitizeUIPrefs(v))
		}
	}
	boolField("geoip_enabled")
	strField("geoip_db_path")
	boolField("route_check_enabled")
	if v, ok := has("provider_tabs_seen"); ok {
		if list, isList := v.([]any); isList {
			out := []any{}
			for _, t := range list {
				if contains(OptionalTabs, pyStr(t)) {
					out = append(out, pyStr(t))
				}
			}
			mg.set("provider_tabs_seen", out)
		}
	}
	if v, ok := has("route_check_interval"); ok {
		if n, isInt := pyInt(v); isInt {
			mg.set("route_check_interval", n)
		}
	}
	if v, ok := has("notifications_read_until"); ok {
		if n, isInt := pyInt(v); isInt {
			mg.set("notifications_read_until", clampInt(n, 0))
		} else {
			mg.set("notifications_read_until", int64(0))
		}
	}
	if v, ok := has("notification_channels"); ok && isList(v) {
		mg.set("notification_channels", s.parseChannels(v))
	} else {
		s.legacyWebhook(data, mg)
	}
	strField("webhook_url")
	strField("webhook_type")
	strField("webhook_username")
	if v, ok := has("webhook_password"); ok {
		mg.set("webhook_password", s.Secrets.Decrypt(pyStr(v)))
	}
	strField("crowdsec_lapi_url")
	if v, ok := has("crowdsec_api_key"); ok {
		mg.set("crowdsec_api_key", s.Secrets.Decrypt(pyStr(v)))
	}
	strField("crowdsec_machine_id")
	if v, ok := has("crowdsec_machine_password"); ok {
		mg.set("crowdsec_machine_password", s.Secrets.Decrypt(pyStr(v)))
	}
	for _, k := range []string{"crowdsec_client_cert", "crowdsec_client_key", "crowdsec_ca_cert", "crowdsec_read_timeout", "crowdsec_alert_limit"} {
		strField(k)
	}
	strField("traefik_api_user")
	if v, ok := has("traefik_api_password"); ok {
		mg.set("traefik_api_password", s.Secrets.Decrypt(pyStr(v)))
	}
	boolField("git_backup_enabled")
	strField("git_backup_repo")
	if v, ok := has("git_backup_branch"); ok {
		b := pyStrip(pyStr(v))
		if b == "" {
			b = "main"
		}
		mg.set("git_backup_branch", b)
	}
	strField("git_backup_username")
	if v, ok := has("git_backup_token"); ok {
		mg.set("git_backup_token", s.Secrets.Decrypt(pyStr(v)))
	}
	if v, ok := has("git_backup_commit_message"); ok {
		m := pyStrip(pyStr(v))
		if m == "" {
			m = "traefik-manager: {action} at {timestamp}"
		}
		mg.set("git_backup_commit_message", m)
	}
	boolField("git_backup_auto_push")
	if v, ok := has("agent_api_rate_limit"); ok {
		if n, isInt, err := pyIntStrict(v); err == nil && isInt {
			mg.set("agent_api_rate_limit", clampInt(n, 1))
		}
	}
	if v, ok := has("backup_keep_count"); ok {
		if n, isInt, err := pyIntStrict(v); err == nil && isInt {
			mg.set("backup_keep_count", clampInt(n, 0))
		}
	}
	if v, ok := has("log_line_steps"); ok {
		if steps, _ := ParseLogLineSteps(v); steps != nil {
			mg.set("log_line_steps", steps)
		}
	}
	return mg.m, nil
}

func isList(v any) bool {
	_, ok := v.([]any)
	return ok
}

func (s *Store) legacyWebhook(data yamlrt.Map, mg *merger) {
	url := pyStrip(pyStr(get(data, "webhook_url", "")))
	if url == "" {
		return
	}
	kind := pyStrip(pyStr(get(data, "webhook_type", "discord")))
	if kind == "" {
		kind = "discord"
	}
	mg.set("notification_channels", s.parseChannels([]any{yamlrt.Map{
		{Key: "id", Value: "legacy"},
		{Key: "name", Value: "Webhook"},
		{Key: "kind", Value: kind},
		{Key: "enabled", Value: true},
		{Key: "url", Value: url},
		{Key: "username", Value: pyStrip(pyStr(get(data, "webhook_username", "")))},
		{Key: "password", Value: get(data, "webhook_password", "")},
	}}))
}

func (s *Store) dir() string { return filepath.Dir(s.Path) }
