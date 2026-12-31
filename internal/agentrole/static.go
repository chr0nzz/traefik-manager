package agentrole

import (
	"fmt"
	"math"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/staticedit"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

type staticArea interface {
	read(http.ResponseWriter, *call)
	write(http.ResponseWriter, *call)
	plugins(http.ResponseWriter, *call)
}

type static struct{ *App }

func newStatic(a *App) staticArea { return &static{a} }

const (
	noStaticPath = "STATIC_CONFIG_PATH not configured"
	usersShown   = 5
)

func loadYAML(budget *routes.Budget, text string, into any) error {
	if _, ok := routes.ChargeYAML(budget, text); !ok {
		return fmt.Errorf("the YAML is too large")
	}
	return yaml.Unmarshal([]byte(text), into)
}

func (s *static) read(w http.ResponseWriter, c *call) {
	if s.cfg.StaticConfigPath == "" {
		fail(w, http.StatusNotFound, "static_config_missing", nil, noStaticPath)
		return
	}
	s.withFiles(w, func(w http.ResponseWriter) {
		data, err := s.readFile(s.cfg.StaticConfigPath)
		if err != nil {
			fail(w, http.StatusInternalServerError, "static_config_unreadable", detail(err), "cannot read static config: "+err.Error())
			return
		}
		reply(w, map[string]any{"content": string(data), "path": s.cfg.StaticConfigPath})
	})
}

func (s *static) write(w http.ResponseWriter, c *call) {
	if s.cfg.StaticConfigPath == "" {
		fail(w, http.StatusNotFound, "static_config_missing", nil, noStaticPath)
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	if err := readJSON(c, &body); err != nil {
		fail(w, http.StatusBadRequest, "invalid_body", nil, "invalid request body")
		return
	}
	if strings.TrimSpace(body.Content) == "" {
		fail(w, http.StatusBadRequest, "content_required", nil, "no content provided")
		return
	}
	version := s.versionFor(c, body.Content)
	s.withFiles(w, func(w http.ResponseWriter) {
		budget := staticedit.NewBudget()
		var after any
		err := loadYAML(budget, body.Content, &after)
		if _, isMap := after.(map[string]any); err == nil && after != nil && !isMap {
			err = fmt.Errorf("the static config is not a map of sections")
		}
		if err != nil {
			fail(w, http.StatusBadRequest, "invalid_yaml", detail(err), "invalid YAML: "+err.Error())
			return
		}
		if name, users := s.pluginStillUsed(budget, after); len(users) > 0 {
			list := strings.Join(users[:min(len(users), usersShown)], ", ")
			if len(users) > usersShown {
				list += fmt.Sprintf(" (+%d)", len(users)-usersShown)
			}
			writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "code": "plugin_in_use", "params": map[string]any{"name": name, "users": list},
				"error": name + " is still used by " + list + ". Delete those middlewares first", "inUseBy": users})
			return
		}
		old, _ := s.readFile(s.cfg.StaticConfigPath)
		warning, allowed := s.curvesAllowed(w, version, routes.NewCurves(string(old), body.Content))
		if allowed {
			s.savedWith(w, s.cfg.StaticConfigPath, body.Content, warning)
		}
	})
}

func section(v any, name string) map[string]any {
	m, _ := v.(map[string]any)
	out, _ := m[name].(map[string]any)
	return out
}

func pluginNames(doc any) []string {
	var out []string
	for name, v := range section(section(doc, "experimental"), "plugins") {
		if _, ok := v.(map[string]any); ok {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func (s *static) pluginStillUsed(budget *routes.Budget, after any) (string, []string) {
	old, err := s.readFile(s.cfg.StaticConfigPath)
	if err != nil {
		return "", nil
	}
	var before any
	if loadYAML(budget, string(old), &before) != nil {
		return "", nil
	}
	kept := pluginNames(after)
	gone := slices.DeleteFunc(pluginNames(before), func(name string) bool { return slices.Contains(kept, name) })
	if len(gone) == 0 {
		return "", nil
	}
	users := s.pluginUsers()
	for _, name := range gone {
		if len(users[name]) > 0 {
			sort.Strings(users[name])
			return name, slices.Compact(users[name])
		}
	}
	return "", nil
}

func (s *static) pluginUsers() map[string][]string {
	out := map[string][]string{}
	paths, _ := s.configFiles()
	budget := routes.NewBudget()
	for _, path := range paths {
		data, err := s.readFile(path)
		if err != nil {
			continue
		}
		text, templates := yamlrt.SanitizeTemplates(string(data))
		var doc any
		if err := loadYAML(budget, text, &doc); err != nil {
			s.log.Printf("%s was not checked for plugins that are still used: %v", path, err)
			continue
		}
		show := yamlrt.NewRestorer(templates)
		for _, proto := range []string{"http", "tcp"} {
			for middleware, v := range section(section(doc, proto), "middlewares") {
				if shown, ok := show.RestoreLimited(middleware, maxConfigFile); ok {
					middleware = shown
				}
				for plugin := range section(v, "plugin") {
					out[plugin] = append(out[plugin], middleware)
				}
			}
		}
	}
	return out
}

func forJSON(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			x[k] = forJSON(e)
		}
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[fmt.Sprint(k)] = forJSON(e)
		}
		return out
	case []any:
		for i, e := range x {
			x[i] = forJSON(e)
		}
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return fmt.Sprint(x)
		}
	}
	return v
}

func (s *static) plugins(w http.ResponseWriter, c *call) {
	empty := func(code string, params map[string]any, text string) {
		out := map[string]any{"plugins": []any{}, "error": text, "code": code}
		if params != nil {
			out["params"] = params
		}
		reply(w, out)
	}
	if s.cfg.StaticConfigPath == "" {
		empty("static_config_missing", nil, noStaticPath+" on this agent")
		return
	}
	s.withFiles(w, func(w http.ResponseWriter) {
		data, err := s.readFile(s.cfg.StaticConfigPath)
		if err != nil {
			empty("static_config_unreadable", detail(err), "cannot read static config: "+err.Error())
			return
		}
		var cfg struct {
			Experimental struct {
				Plugins map[string]struct {
					ModuleName string `yaml:"moduleName"`
					Version    string `yaml:"version"`
					Settings   any    `yaml:"settings"`
				} `yaml:"plugins"`
			} `yaml:"experimental"`
		}
		if err := loadYAML(staticedit.NewBudget(), string(data), &cfg); err != nil {
			empty("invalid_yaml", detail(err), "invalid YAML: "+err.Error())
			return
		}
		list := []map[string]any{}
		for name, p := range cfg.Experimental.Plugins {
			list = append(list, map[string]any{"name": name, "moduleName": p.ModuleName, "version": p.Version, "settings": forJSON(p.Settings)})
		}
		sort.Slice(list, func(i, j int) bool { return list[i]["name"].(string) < list[j]["name"].(string) })
		reply(w, map[string]any{"plugins": list})
	})
}
