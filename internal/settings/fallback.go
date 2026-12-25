package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const pyMaxStrDigits = 4300

var errStrDigits = errors.New("Exceeds the limit (4300 digits) for integer string conversion; use sys.set_int_max_str_digits() to increase the limit")

func hugeInt(v any) bool {
	switch x := v.(type) {
	case json.Number:
		return len(strings.TrimPrefix(string(x), "-")) > pyMaxStrDigits
	case []any:
		for _, e := range x {
			if hugeInt(e) {
				return true
			}
		}
	case yamlrt.Map:
		for _, it := range x {
			if hugeInt(it.Value) || strings.HasPrefix(it.Key, ownfile.HugeKey) {
				return true
			}
		}
	}
	return false
}

var strKeys = []string{
	"cert_resolver", "traefik_api_url", "password_hash", "otp_secret", "acme_json_path", "access_log_path",
	"static_config_path", "oidc_provider_url", "oidc_client_id", "oidc_client_secret", "oidc_display_name",
	"oidc_allowed_emails", "oidc_allowed_groups", "oidc_groups_claim", "default_theme", "geoip_db_path",
	"webhook_url", "webhook_type", "webhook_username", "webhook_password", "crowdsec_lapi_url", "crowdsec_api_key",
	"crowdsec_machine_id", "crowdsec_machine_password", "crowdsec_client_cert", "crowdsec_client_key",
	"crowdsec_ca_cert", "crowdsec_read_timeout", "crowdsec_alert_limit", "traefik_api_user", "traefik_api_password",
	"git_backup_repo", "git_backup_branch", "git_backup_username", "git_backup_token", "git_backup_commit_message",
}

var uiPrefStrKeys = []string{"routeViewMode", "mwViewMode", "svcViewMode", "statBarScope", "layoutMode",
	"dashPodDensity", "staticPlacement"}

func listHasHuge(v any) bool {
	list, ok := v.([]any)
	return ok && hugeInt(list)
}

func strOverflow(data yamlrt.Map) bool {
	for _, k := range strKeys {
		if v, ok := data.Get(k); ok && hugeInt(v) {
			return true
		}
	}
	if v, ok := data.Get("domains"); ok && listHasHuge(v) {
		return true
	}
	if v, ok := data.Get("admin_password_fp"); ok && hugeInt(v) {
		return true
	}
	if v, ok := data.Get("default_language"); ok && hugeInt(v) {
		return true
	}
	if v, ok := data.Get("provider_tabs_seen"); ok && listHasHuge(v) {
		return true
	}
	if prefs, ok := get(data, "ui_prefs", nil).(yamlrt.Map); ok {
		for _, k := range uiPrefStrKeys {
			if v, ok := prefs.Get(k); ok && hugeInt(v) {
				return true
			}
		}
		for _, k := range []string{"staticOpenSections", "settingsOpenSections"} {
			if v, ok := prefs.Get(k); ok && listHasHuge(v) {
				return true
			}
		}
	}
	if v, ok := data.Get("self_route"); ok {
		if sr, isMap := v.(yamlrt.Map); isMap {
			for _, k := range []string{"domain", "service_url", "router_name", "entry_point"} {
				if hugeInt(get(sr, k, "")) {
					return true
				}
			}
		}
	}
	if keys, ok := data.Get("api_keys"); ok && isList(keys) {
		for _, k := range keys.([]any) {
			m, isMap := k.(yamlrt.Map)
			if !isMap || !truthy(get(m, "name", nil)) || !truthy(get(m, "hash", nil)) || !truthy(get(m, "preview", nil)) {
				continue
			}
			for _, f := range []string{"id", "name", "hash", "preview", "created_at"} {
				if hugeInt(get(m, f, "")) {
					return true
				}
			}
		}
	} else if v, ok := data.Get("api_key_hash"); ok {
		if hugeInt(v) {
			return true
		}
		if pyStrip(pyStr(v)) != "" && hugeInt(get(data, "api_key_preview", "")) {
			return true
		}
	}
	return false
}

func channelOverflow(c yamlrt.Map) bool {
	for _, k := range []string{"min_severity", "digest", "id", "name", "url", "username", "quiet_hours"} {
		if hugeInt(get(c, k, "")) {
			return true
		}
	}
	return false
}

func defaultsError(data yamlrt.Map) error {
	for _, k := range []string{"session_epoch", "route_check_interval", "notifications_read_until"} {
		if v, ok := data.Get(k); ok {
			if _, _, err := pyIntStrict(v); err != nil {
				return fmt.Errorf("%s: %w", k, err)
			}
		}
	}
	if strOverflow(data) {
		return errStrDigits
	}
	return nil
}
