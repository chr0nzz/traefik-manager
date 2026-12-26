package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type Changes = yamlrt.Map

func (s *Store) Lock() func() {
	return fileio.Lock(s.Path)
}

func (s *Store) carriedFrom(current yamlrt.Map) yamlrt.Map {
	out := yamlrt.Map{}
	for _, k := range carried {
		v, _ := current.Get(k)
		out = append(out, yamlrt.Item{Key: k, Value: v})
	}
	return out
}

func overlay(base yamlrt.Map, changes Changes) yamlrt.Map {
	out := append(yamlrt.Map(nil), base...)
	for _, it := range changes {
		out = setKey(out, it.Key, it.Value, nil)
	}
	return out
}

func (s *Store) current() (yamlrt.Map, error) {
	current, unreadable := s.LoadState()
	if unreadable != "" {
		return current, &UnreadableError{Reason: unreadable}
	}
	return current, nil
}

func (s *Store) Update(changes Changes) error {
	unlock := s.Lock()
	defer unlock()
	current, err := s.current()
	if err != nil {
		return err
	}
	return s.write(overlay(s.carriedFrom(current), changes))
}

func (s *Store) Save(fields Changes) error {
	unlock := s.Lock()
	defer unlock()
	return s.write(fields)
}

func (s *Store) BumpSessionEpoch(changes Changes) (int64, error) {
	epoch, _, err := s.BumpSessionEpochIf(func(yamlrt.Map) Changes { return append(Changes{}, changes...) })
	return epoch, err
}

func (s *Store) BumpSessionEpochIf(fn func(current yamlrt.Map) Changes) (epoch int64, saved bool, err error) {
	unlock := s.Lock()
	defer unlock()
	current, refused := s.current()
	changes := fn(current)
	if changes == nil {
		return 0, false, nil
	}
	if refused != nil {
		return 0, false, refused
	}
	fields := overlay(s.carriedFrom(current), changes)
	n, ok := pyInt(get(current, "session_epoch", int64(0)))
	if !ok {
		return 0, false, errors.New("session_epoch is not a whole number")
	}
	var next any
	if small, isInt := n.(int64); isInt && small < math.MaxInt64 {
		next, epoch = small+1, small+1
	} else {
		b, _ := new(big.Int).SetString(pyStr(n), 10)
		b.Add(b, big.NewInt(1))
		next, epoch = json.Number(b.String()), math.MaxInt64
	}
	if err := s.write(setKey(fields, "session_epoch", next, nil)); err != nil {
		return 0, false, err
	}
	return epoch, true, nil
}

func (s *Store) Modify(fn func(current yamlrt.Map) Changes) (bool, error) {
	unlock := s.Lock()
	defer unlock()
	current, refused := s.current()
	changes := fn(current)
	if len(changes) == 0 {
		return false, nil
	}
	if refused != nil {
		return true, refused
	}
	return true, s.write(overlay(s.carriedFrom(current), changes))
}

func (s *Store) MergeDicts(before yamlrt.Map, after Changes) error {
	unlock := s.Lock()
	defer unlock()
	current, err := s.current()
	if err != nil {
		return err
	}
	fields := s.carriedFrom(current)
	for _, it := range after {
		oldV, _ := before.Get(it.Key)
		old, _ := oldV.(yamlrt.Map)
		newM, _ := it.Value.(yamlrt.Map)
		cur, _ := get(current, it.Key, nil).(yamlrt.Map)
		merged := append(yamlrt.Map(nil), cur...)
		for _, n := range newM {
			ov, had := old.Get(n.Key)
			if !had || !pyEqual(ov, n.Value) {
				merged = setKey(merged, n.Key, n.Value, nil)
			}
		}
		for _, o := range old {
			if _, still := newM.Get(o.Key); !still {
				merged = deleteKey(merged, o.Key)
			}
		}
		fields = setKey(fields, it.Key, merged, nil)
	}
	return s.write(fields)
}

func deleteKey(m yamlrt.Map, key string) yamlrt.Map {
	for i := range m {
		if m[i].Key == key {
			return append(m[:i:i], m[i+1:]...)
		}
	}
	return m
}

func pyEqual(a, b any) bool {
	switch x := a.(type) {
	case yamlrt.Map:
		y, ok := b.(yamlrt.Map)
		if !ok || len(x) != len(y) {
			return false
		}
		for _, it := range x {
			v, ok := y.Get(it.Key)
			if !ok || !pyEqual(it.Value, v) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !pyEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	fa, aNum := num(a)
	fb, bNum := num(b)
	if aNum && bNum {
		return fa == fb
	}
	return pyRepr(a) == pyRepr(b)
}

func num(v any) (float64, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int64:
		return float64(x), true
	case float64:
		return x, true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

func (s *Store) encrypt(v any) (string, error) {
	if !truthy(v) {
		return "", nil
	}
	str, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("cannot encrypt a %T", v)
	}
	return s.Secrets.Encrypt(str)
}

func plain(v any) any {
	switch x := v.(type) {
	case pyDate:
		return x.Text
	case yamlrt.Map:
		out := make(yamlrt.Map, 0, len(x))
		for _, it := range x {
			out = setKey(out, it.Key, plain(it.Value), nil)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = plain(e)
		}
		return out
	}
	return v
}

func toInt(v any, orDefault int64) (any, error) {
	if !truthy(v) {
		return orDefault, nil
	}
	if f, ok := v.(float64); ok && (f != f || f > 1e308 || f < -1e308) {
		return nil, errOverflow
	}
	n, ok := pyInt(v)
	if !ok {
		return nil, fmt.Errorf("invalid literal for int(): %s", pyRepr(v))
	}
	return n, nil
}

func (s *Store) dumpChannels(channels any) ([]any, error) {
	list, _ := channels.([]any)
	out := []any{}
	for _, item := range list {
		c, ok := item.(yamlrt.Map)
		if !ok {
			continue
		}
		enc := func(k string) (string, error) {
			return s.encrypt(get(c, k, ""))
		}
		token, err := enc("token")
		if err != nil {
			return nil, err
		}
		token2, err := enc("token2")
		if err != nil {
			return nil, err
		}
		password, err := enc("password")
		if err != nil {
			return nil, err
		}
		cats := []any{}
		if raw := get(c, "categories", nil); truthy(raw) {
			l, isList := raw.([]any)
			if !isList {
				return nil, errors.New("categories is not a list")
			}
			cats = append(cats, l...)
		}
		out = append(out, yamlrt.Map{
			{Key: "id", Value: pyStr(get(c, "id", ""))},
			{Key: "name", Value: pyStr(get(c, "name", ""))},
			{Key: "kind", Value: pyStr(get(c, "kind", ""))},
			{Key: "enabled", Value: truthy(get(c, "enabled", true))},
			{Key: "url", Value: pyStr(get(c, "url", ""))},
			{Key: "token", Value: token},
			{Key: "token2", Value: token2},
			{Key: "username", Value: pyStr(get(c, "username", ""))},
			{Key: "password", Value: password},
			{Key: "categories", Value: cats},
			{Key: "min_severity", Value: pyStr(get(c, "min_severity", "info"))},
			{Key: "digest", Value: pyStr(get(c, "digest", "immediate"))},
			{Key: "quiet_hours", Value: pyStr(get(c, "quiet_hours", ""))},
			{Key: "break_through", Value: truthy(get(c, "break_through", false))},
		})
	}
	return out, nil
}

func (s *Store) write(fields yamlrt.Map) error {
	file := s.file()
	if s.isYAML() {
		if current, seen := s.plainSecrets(); seen {
			old, err := s.build(s.carriedFrom(current))
			if err != nil {
				return err
			}
			if file.Old, err = yamlrt.Marshal(old); err != nil {
				return err
			}
		}
	}
	doc, err := s.build(fields)
	if err != nil {
		return err
	}
	return s.saved(file.Write(doc))
}

func (s *Store) saved(err error) error {
	if err != nil {
		return err
	}
	s.infof("Manager settings saved")
	if s.Watch != nil {
		s.LoadState()
	}
	return nil
}

func (s *Store) build(fields yamlrt.Map) (any, error) {
	cur, unreadable := s.LoadState()
	if unreadable != "" {
		return nil, &UnreadableError{Reason: unreadable}
	}
	if s.Unmoved != nil && s.Unmoved() {
		return nil, &UnreadableError{Reason: s.Path + " still holds agents that could not be moved to " + filepath.Base(OwnFile(s.Path, "agents"))}
	}
	pick := func(k string, def any) any {
		if v, ok := fields.Get(k); ok && v != nil {
			return v
		}
		return get(cur, k, def)
	}
	given := func(k string, def any) any {
		if v, ok := fields.Get(k); ok && v != nil {
			return v
		}
		return def
	}
	visibleTabs := given("visible_tabs", nil)
	if visibleTabs == nil {
		tabs := yamlrt.Map{}
		for _, t := range OptionalTabs {
			tabs = append(tabs, yamlrt.Item{Key: t, Value: false})
		}
		visibleTabs = tabs
	}
	theme := strings.ToLower(pyStrip(pyStr(pick("default_theme", "dark"))))
	if !contains([]string{"dark", "light", "system"}, theme) {
		theme = "dark"
	}
	steps, _ := ParseLogLineSteps(pick("log_line_steps", nil))
	if steps == nil {
		if v := get(cur, "log_line_steps", nil); truthy(v) {
			steps, _ = v.([]any)
		}
		if steps == nil {
			steps = append([]any(nil), defaultLogLineSteps...)
		}
	}
	intSteps := make([]any, len(steps))
	for i, n := range steps {
		v, err := toInt(n, 0)
		if err != nil {
			return nil, err
		}
		intSteps[i] = v
	}
	otpSecret, err := s.encrypt(pick("otp_secret", ""))
	if err != nil {
		return nil, err
	}
	oidcSecret, err := s.encrypt(pick("oidc_client_secret", ""))
	if err != nil {
		return nil, err
	}
	encs := map[string]string{}
	for _, k := range []string{"webhook_password", "crowdsec_api_key", "crowdsec_machine_password", "traefik_api_password", "git_backup_token"} {
		e, err := s.encrypt(pick(k, ""))
		if err != nil {
			return nil, err
		}
		encs[k] = e
	}
	channels, err := s.dumpChannels(pick("notification_channels", []any{}))
	if err != nil {
		return nil, err
	}
	epoch, err := toInt(pick("session_epoch", int64(0)), 0)
	if err != nil {
		return nil, err
	}
	interval, err := toInt(pick("route_check_interval", int64(300)), 300)
	if err != nil {
		return nil, err
	}
	readUntil, err := toInt(pick("notifications_read_until", int64(0)), 0)
	if err != nil {
		return nil, err
	}
	apiKeys := pick("api_keys", []any{})
	keyCount := 0
	switch k := apiKeys.(type) {
	case []any:
		keyCount = len(k)
	case yamlrt.Map:
		keyCount = len(k)
	case string:
		keyCount = len([]rune(k))
	}
	seen := []any{}
	if raw := pick("provider_tabs_seen", []any{}); truthy(raw) {
		if l, ok := raw.([]any); ok {
			for _, t := range l {
				if contains(OptionalTabs, pyStr(t)) {
					seen = append(seen, pyStr(t))
				}
			}
		}
	}
	adminFP := ""
	if v := pick("admin_password_fp", ""); truthy(v) {
		adminFP = pyStr(v)
	}
	geoPath := ""
	if v := pick("geoip_db_path", ""); truthy(v) {
		geoPath = pyStrip(pyStr(v))
	}
	alertLimit := ""
	if v := pick("crowdsec_alert_limit", ""); truthy(v) {
		alertLimit = pyStrip(pyStr(v))
	}
	doc := yamlrt.Map{
		{Key: "domains", Value: given("domains", nil)},
		{Key: "cert_resolver", Value: given("cert_resolver", nil)},
		{Key: "traefik_api_url", Value: given("traefik_api_url", nil)},
		{Key: "auth_enabled", Value: given("auth_enabled", true)},
		{Key: "auth_external_ack", Value: pick("auth_external_ack", false)},
		{Key: "password_hash", Value: given("password_hash", "")},
		{Key: "visible_tabs", Value: visibleTabs},
		{Key: "must_change_password", Value: pick("must_change_password", false)},
		{Key: "setup_password_reset", Value: truthy(pick("setup_password_reset", false))},
		{Key: "setup_complete", Value: pick("setup_complete", false)},
		{Key: "session_epoch", Value: epoch},
		{Key: "admin_password_fp", Value: adminFP},
		{Key: "otp_secret", Value: otpSecret},
		{Key: "otp_enabled", Value: pick("otp_enabled", false)},
		{Key: "disabled_routes", Value: pick("disabled_routes", yamlrt.Map{})},
		{Key: "managed_middlewares", Value: pick("managed_middlewares", yamlrt.Map{})},
		{Key: "api_keys", Value: apiKeys},
		{Key: "api_key_enabled", Value: keyCount > 0},
		{Key: "self_route", Value: pick("self_route", yamlrt.Map{{Key: "domain", Value: ""}, {Key: "service_url", Value: ""}})},
		{Key: "acme_json_path", Value: pick("acme_json_path", "")},
		{Key: "access_log_path", Value: pick("access_log_path", "")},
		{Key: "static_config_path", Value: pick("static_config_path", "")},
		{Key: "oidc_enabled", Value: pick("oidc_enabled", false)},
		{Key: "oidc_provider_url", Value: pick("oidc_provider_url", "")},
		{Key: "oidc_client_id", Value: pick("oidc_client_id", "")},
		{Key: "oidc_client_secret", Value: oidcSecret},
		{Key: "oidc_display_name", Value: pick("oidc_display_name", "OIDC")},
		{Key: "oidc_allowed_emails", Value: pick("oidc_allowed_emails", "")},
		{Key: "oidc_allowed_groups", Value: pick("oidc_allowed_groups", "")},
		{Key: "oidc_allow_any_authenticated", Value: truthy(pick("oidc_allow_any_authenticated", false))},
		{Key: "oidc_auto_login", Value: truthy(pick("oidc_auto_login", false))},
		{Key: "default_theme", Value: theme},
		{Key: "default_language", Value: s.normalizeLang(pick("default_language", ""))},
		{Key: "ui_prefs", Value: SanitizeUIPrefs(pick("ui_prefs", yamlrt.Map{}))},
		{Key: "geoip_enabled", Value: truthy(pick("geoip_enabled", false))},
		{Key: "geoip_db_path", Value: geoPath},
		{Key: "route_check_enabled", Value: truthy(pick("route_check_enabled", true))},
		{Key: "route_check_interval", Value: interval},
		{Key: "provider_tabs_seen", Value: seen},
		{Key: "oidc_groups_claim", Value: pick("oidc_groups_claim", "groups")},
		{Key: "notification_channels", Value: channels},
		{Key: "notifications_read_until", Value: readUntil},
		{Key: "webhook_url", Value: pick("webhook_url", "")},
		{Key: "webhook_type", Value: pick("webhook_type", "discord")},
		{Key: "webhook_username", Value: pick("webhook_username", "")},
		{Key: "webhook_password", Value: encs["webhook_password"]},
		{Key: "crowdsec_lapi_url", Value: pick("crowdsec_lapi_url", "")},
		{Key: "crowdsec_api_key", Value: encs["crowdsec_api_key"]},
		{Key: "crowdsec_alert_limit", Value: alertLimit},
		{Key: "crowdsec_machine_id", Value: pick("crowdsec_machine_id", "")},
		{Key: "crowdsec_machine_password", Value: encs["crowdsec_machine_password"]},
		{Key: "crowdsec_client_cert", Value: pyStrip(pyStr(pick("crowdsec_client_cert", "")))},
		{Key: "crowdsec_client_key", Value: pyStrip(pyStr(pick("crowdsec_client_key", "")))},
		{Key: "crowdsec_ca_cert", Value: pyStrip(pyStr(pick("crowdsec_ca_cert", "")))},
		{Key: "traefik_api_user", Value: pick("traefik_api_user", "")},
		{Key: "traefik_api_password", Value: encs["traefik_api_password"]},
		{Key: "git_backup_enabled", Value: pick("git_backup_enabled", false)},
		{Key: "git_backup_repo", Value: pick("git_backup_repo", "")},
		{Key: "git_backup_branch", Value: pick("git_backup_branch", "main")},
		{Key: "git_backup_username", Value: pick("git_backup_username", "")},
		{Key: "git_backup_token", Value: encs["git_backup_token"]},
		{Key: "git_backup_commit_message", Value: pick("git_backup_commit_message", "traefik-manager: {action} at {timestamp}")},
		{Key: "git_backup_auto_push", Value: pick("git_backup_auto_push", true)},
		{Key: "agent_api_rate_limit", Value: pick("agent_api_rate_limit", int64(30))},
		{Key: "backup_keep_count", Value: pick("backup_keep_count", int64(0))},
		{Key: "log_line_steps", Value: intSteps},
	}
	if v := pick("oidc_allow_http", nil); v != nil {
		doc = append(doc, yamlrt.Item{Key: "oidc_allow_http", Value: truthy(v)})
	}
	if hugeInt(doc) {
		return nil, errStrDigits
	}
	if err := os.MkdirAll(s.dir(), 0o755); err != nil {
		return nil, err
	}
	return plain(doc), nil
}
