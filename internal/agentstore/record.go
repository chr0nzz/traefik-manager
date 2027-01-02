package agentstore

import (
	"errors"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	Link       = "pq_link"
	LinkStrong = "require"
	LinkAny    = "allow"
)

func LinkOf(v any) string {
	if s, _ := v.(string); s == LinkStrong || s == LinkAny {
		return s
	}
	return ""
}

const commitTemplate = "traefik-manager: {action} at {timestamp}"

type fieldKind int

const (
	stripped fieldKind = iota
	asWritten
	flag
	secret
	orDefault
)

var layout = []struct {
	key  string
	kind fieldKind
	def  any
}{
	{"api_key", secret, nil},
	{"created_at", asWritten, ""},
	{"traefik_api_url", stripped, "http://traefik:8080"},
	{"traefik_insecure_skip_verify", flag, false},
	{"cert_resolver", stripped, ""},
	{"config_path", stripped, "/app/config"},
	{"backup_dir", stripped, ""},
	{"backup_keep_count", stripped, ""},
	{"static_config_path", stripped, ""},
	{"acme_json_path", stripped, ""},
	{"acme_writable", flag, false},
	{"access_log_path", stripped, ""},
	{"plugins_dir", stripped, ""},
	{"restart_method", stripped, ""},
	{"traefik_container", stripped, "traefik"},
	{"docker_host", stripped, ""},
	{"signal_file_path", stripped, ""},
	{"install_method", stripped, ""},
	{"traefik_api_user", stripped, ""},
	{"traefik_api_password", asWritten, ""},
	{"crowdsec_lapi_url", stripped, ""},
	{"crowdsec_api_key", secret, nil},
	{"crowdsec_machine_id", stripped, ""},
	{"crowdsec_machine_password", secret, nil},
	{"crowdsec_client_cert", stripped, ""},
	{"crowdsec_client_key", stripped, ""},
	{"crowdsec_ca_cert", stripped, ""},
	{"git_backup_enabled", flag, false},
	{"git_backup_repo", stripped, ""},
	{"git_backup_branch", orDefault, "main"},
	{"git_backup_username", stripped, ""},
	{"git_backup_token", secret, nil},
	{"git_backup_auto_push", flag, true},
	{"git_backup_commit_message", orDefault, commitTemplate},
	{"git_host_backup", flag, false},
	{"git_host_branch", stripped, ""},
	{"tma_port", stripped, ""},
	{"tma_rate_limit", stripped, ""},
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func CleanURL(v any) string { return strings.TrimRight(settings.PyStrip(settings.PyStr(v)), "/") }

func CleanName(v any) string { return cut(settings.PyStr(v), 100) }

func (s *Store) parse(rec yamlrt.Map) (Agent, error) {
	raw := func(key string, def any) any {
		if v, ok := rec.Get(key); ok {
			return v
		}
		return def
	}
	a := Agent{sealed: map[string]string{}}
	add := func(key string, v any) { a.fields = append(a.fields, yamlrt.Item{Key: key, Value: v}) }
	add("id", settings.PyStr(raw("id", nil)))
	add("name", CleanName(raw("name", nil)))
	add("url", CleanURL(raw("url", nil)))
	for _, f := range layout {
		v := raw(f.key, f.def)
		switch f.kind {
		case secret:
			token := ""
			if settings.Truthy(v) {
				token = settings.PyStr(v)
			}
			plain := s.Secrets.Decrypt(token)
			if plain == "" && token != "" {
				a.sealed[f.key] = token
			}
			add(f.key, plain)
		case flag:
			add(f.key, settings.Truthy(v))
		case asWritten:
			add(f.key, settings.PyStr(v))
		case orDefault:
			text := settings.PyStrip(settings.PyStr(v))
			if text == "" {
				text = f.def.(string)
			}
			add(f.key, text)
		default:
			text := settings.PyStrip(settings.PyStr(v))
			if f.key == "install_method" && text != "cli" {
				text = "manual"
			}
			add(f.key, text)
		}
	}
	domains := raw("domains", nil)
	if !settings.Truthy(domains) {
		domains = []any{}
	}
	add("domains", settings.ParseDomains(domains))
	tabs := yamlrt.Map{}
	if m, ok := raw("visible_tabs", nil).(yamlrt.Map); ok {
		for _, it := range m {
			tabs = append(tabs, yamlrt.Item{Key: it.Key, Value: settings.Truthy(it.Value)})
		}
	}
	add("visible_tabs", tabs)
	seen, err := texts(raw("provider_tabs_seen", nil))
	if err != nil {
		return Agent{}, err
	}
	add("provider_tabs_seen", seen)
	if v, there := rec.Get(Link); there {
		link := LinkOf(v)
		if link == "" {
			link = LinkStrong
		}
		add(Link, link)
	}
	return a, nil
}

func texts(v any) ([]any, error) {
	out := []any{}
	if !settings.Truthy(v) {
		return out, nil
	}
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if t := settings.PyStr(e); t != "" {
				out = append(out, t)
			}
		}
	case yamlrt.Map:
		for _, it := range x {
			if it.Key != "" {
				out = append(out, it.Key)
			}
		}
	case string:
		for _, r := range x {
			out = append(out, string(r))
		}
	default:
		return nil, errors.New("provider_tabs_seen is not a list")
	}
	return out, nil
}
