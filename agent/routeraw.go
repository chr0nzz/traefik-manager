package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

var rawProtocols = []string{"http", "tcp", "udp"}

type routeDep struct {
	Scope string
	Kind  string
	Name  string
}

type sharedChange struct {
	Dep   routeDep
	Path  string
	File  string
	Value any
}

func sectionMap(cfg map[string]any, scope, kind string) map[string]any {
	scoped, _ := cfg[scope].(map[string]any)
	if scoped == nil {
		return nil
	}
	holder, _ := scoped[kind].(map[string]any)
	return holder
}

func routeTransportName(svc any) string {
	svcMap, _ := svc.(map[string]any)
	if svcMap == nil {
		return ""
	}
	lb, _ := svcMap["loadBalancer"].(map[string]any)
	if lb == nil {
		return ""
	}
	name, _ := lb["serversTransport"].(string)
	return name
}

func localMiddlewareNames(router map[string]any) []string {
	var names []string
	list, _ := router["middlewares"].([]any)
	for _, raw := range list {
		name, _ := raw.(string)
		if name == "" {
			continue
		}
		short := name
		if idx := strings.Index(name, "@"); idx >= 0 {
			if name[idx+1:] != "file" {
				continue
			}
			short = name[:idx]
		}
		if short != "" && !slicesContains(names, short) {
			names = append(names, short)
		}
	}
	return names
}

func slicesContains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func routeDependencyNames(proto string, router map[string]any, svc any) []routeDep {
	var deps []routeDep
	if transport := routeTransportName(svc); transport != "" {
		deps = append(deps, routeDep{proto, "serversTransports", transport})
	}
	for _, name := range localMiddlewareNames(router) {
		deps = append(deps, routeDep{proto, "middlewares", name})
	}
	if tls, ok := router["tls"].(map[string]any); ok {
		option, _ := tls["options"].(string)
		if idx := strings.Index(option, "@"); idx >= 0 {
			option = option[:idx]
		}
		if option != "" {
			deps = append(deps, routeDep{"tls", "options", option})
		}
	}
	return deps
}

func readConfigFile(path string) map[string]any {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var cfg map[string]any
	if err := unmarshalConfig(data, &cfg); err != nil {
		return nil
	}
	return cfg
}

func (a *App) findDefinition(dep routeDep, ownCfg map[string]any, ownPath string) (any, string) {
	if found, ok := sectionMap(ownCfg, dep.Scope, dep.Kind)[dep.Name]; ok {
		return found, ownPath
	}
	for _, path := range a.configFiles() {
		if sameFile(path, ownPath) {
			continue
		}
		if found, ok := sectionMap(readConfigFile(path), dep.Scope, dep.Kind)[dep.Name]; ok {
			return found, path
		}
	}
	return nil, ""
}

func sameFile(left, right string) bool {
	if left == "" || right == "" {
		return false
	}
	leftAbs, err := filepath.Abs(left)
	if err != nil {
		return left == right
	}
	rightAbs, err := filepath.Abs(right)
	if err != nil {
		return left == right
	}
	return leftAbs == rightAbs
}

func (a *App) addRouteDependencies(out map[string]any, cfg map[string]any, proto string,
	router map[string]any, svc any, ownPath string) map[string]any {
	origins := map[string]any{}
	for _, dep := range routeDependencyNames(proto, router, svc) {
		defined, path := a.findDefinition(dep, cfg, ownPath)
		if path == "" {
			continue
		}
		scoped, _ := out[dep.Scope].(map[string]any)
		if scoped == nil {
			scoped = map[string]any{}
			out[dep.Scope] = scoped
		}
		holder, _ := scoped[dep.Kind].(map[string]any)
		if holder == nil {
			holder = map[string]any{}
			scoped[dep.Kind] = holder
		}
		holder[dep.Name] = defined

		originScope, _ := origins[dep.Scope].(map[string]any)
		if originScope == nil {
			originScope = map[string]any{}
			origins[dep.Scope] = originScope
		}
		originKind, _ := originScope[dep.Kind].(map[string]any)
		if originKind == nil {
			originKind = map[string]any{}
			originScope[dep.Kind] = originKind
		}
		originKind[dep.Name] = filepath.Base(path)
	}
	return origins
}

func fileReference(raw string) string {
	name := strings.TrimSpace(raw)
	idx := strings.Index(name, "@")
	if idx < 0 {
		return name
	}
	if name[idx+1:] != "file" {
		return ""
	}
	return name[:idx]
}

func (a *App) referenceExists(newData, cfg map[string]any, targetPath string, dep routeDep) bool {
	if _, ok := sectionMap(newData, dep.Scope, dep.Kind)[dep.Name]; ok {
		return true
	}
	_, path := a.findDefinition(dep, cfg, targetPath)
	return path != ""
}

func (a *App) missingRouteReferences(newData, cfg map[string]any, targetPath string,
	untouched []sharedChange) []routeDep {
	var missing []routeDep
	skip := map[routeDep]bool{}
	for _, change := range untouched {
		skip[change.Dep] = true
	}
	check := func(scope, kind, raw string) {
		name := fileReference(raw)
		if name == "" || (kind == "options" && name == "default") {
			return
		}
		dep := routeDep{scope, kind, name}
		if a.referenceExists(newData, cfg, targetPath, dep) {
			return
		}
		for _, seen := range missing {
			if seen == dep {
				return
			}
		}
		missing = append(missing, dep)
	}
	for _, proto := range []string{"http", "tcp", "udp"} {
		for rname, raw := range sectionMap(newData, proto, "routers") {
			router, _ := raw.(map[string]any)
			if router == nil {
				continue
			}
			list, _ := router["middlewares"].([]any)
			for _, item := range list {
				if name, ok := item.(string); ok {
					check(proto, "middlewares", name)
				}
			}
			svcName := rname
			if sn, ok := router["service"].(string); ok && sn != "" {
				svcName = sn
			}
			check(proto, "services", svcName)
			if tls, ok := router["tls"].(map[string]any); ok {
				if option, ok := tls["options"].(string); ok {
					check("tls", "options", option)
				}
			}
		}
		for _, svc := range sectionMap(newData, proto, "services") {
			check(proto, "serversTransports", routeTransportName(svc))
		}
		for name, raw := range sectionMap(newData, proto, "middlewares") {
			mw, _ := raw.(map[string]any)
			if mw == nil || skip[routeDep{proto, "middlewares", name}] {
				continue
			}
			if chain, ok := mw["chain"].(map[string]any); ok {
				list, _ := chain["middlewares"].([]any)
				for _, item := range list {
					if child, ok := item.(string); ok {
						check(proto, "middlewares", child)
					}
				}
			}
			if errs, ok := mw["errors"].(map[string]any); ok {
				if svc, ok := errs["service"].(string); ok {
					check(proto, "services", svc)
				}
			}
		}
	}
	return missing
}

func refsTo(ref any, name string) bool {
	text, _ := ref.(string)
	return text != "" && fileReference(text) == name
}

func childServices(svc any) []any {
	def, _ := svc.(map[string]any)
	var out []any
	list := func(raw any) {
		items, _ := raw.([]any)
		for _, item := range items {
			child, _ := item.(map[string]any)
			out = append(out, child["name"])
		}
	}
	for _, kind := range []string{"weighted", "highestRandomWeight", "mirroring", "failover"} {
		block, _ := def[kind].(map[string]any)
		list(block["services"])
		list(block["mirrors"])
		out = append(out, block["service"], block["fallback"])
	}
	return out
}

func middlewareServices(mw any) []any {
	def, _ := mw.(map[string]any)
	tap, _ := def["tap"].(map[string]any)
	var out []any
	for _, raw := range []any{def["errors"], tap["request"], tap["response"]} {
		block, _ := raw.(map[string]any)
		out = append(out, block["service"])
	}
	return out
}

func routeService(router any, rname string) string {
	def, _ := router.(map[string]any)
	if name, ok := def["service"].(string); ok && name != "" {
		return name
	}
	return rname
}

func serviceUsedIn(cfg map[string]any, proto, name, skipRoute string) bool {
	for rname, router := range sectionMap(cfg, proto, "routers") {
		if rname != skipRoute && refsTo(routeService(router, rname), name) {
			return true
		}
	}
	var refs []any
	for sname, svc := range sectionMap(cfg, proto, "services") {
		if sname != name {
			refs = append(refs, childServices(svc)...)
		}
	}
	for _, mw := range sectionMap(cfg, proto, "middlewares") {
		refs = append(refs, middlewareServices(mw)...)
	}
	for _, ref := range refs {
		if refsTo(ref, name) {
			return true
		}
	}
	return false
}

func (a *App) serviceStays(newData, cfg map[string]any, targetPath, proto, name, rname string) bool {
	if serviceUsedIn(newData, proto, name, "") || serviceUsedIn(cfg, proto, name, rname) {
		return true
	}
	for _, path := range a.configFiles() {
		if sameFile(path, targetPath) {
			continue
		}
		other, err := parseConfigFile(path)
		if err != nil || serviceUsedIn(other, proto, name, "") {
			return true
		}
	}
	return false
}

func parseConfigFile(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg map[string]any
	return cfg, unmarshalConfig(data, &cfg)
}

type rawRefusal struct {
	status int
	code   string
	params map[string]any
	text   string
}

func rawContent(content string) (map[string]any, *rawRefusal) {
	bad := func(detail string) *rawRefusal {
		return &rawRefusal{http.StatusBadRequest, "invalid_yaml", map[string]any{"detail": detail}, "invalid YAML: " + detail}
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(hideTemplates([]byte(content)), &doc); err != nil {
		return nil, bad(err.Error())
	}
	if doc.Kind == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, bad("Expected a YAML mapping")
	}
	var data map[string]any
	if err := unmarshalConfig([]byte(content), &data); err != nil {
		return nil, bad(err.Error())
	}
	if refused := foreignSection(data, doc.Content[0]); refused != nil {
		return nil, refused
	}
	for _, proto := range rawProtocols {
		if len(sectionMap(data, proto, "routers")) > 0 {
			return data, nil
		}
	}
	return nil, &rawRefusal{http.StatusBadRequest, "router_name_required", nil, "router name is required"}
}

func keyLine(node *yaml.Node, keys ...string) int {
	line := 1
	for _, key := range keys {
		for i := 0; i+1 < len(node.Content) && node.Kind == yaml.MappingNode; i += 2 {
			if node.Content[i].Value == key {
				line, node = node.Content[i].Line, node.Content[i+1]
				break
			}
		}
	}
	return line
}

func emptyValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case map[string]any:
		return len(x) == 0
	case []any:
		return len(x) == 0
	}
	return v == "" || v == false || v == 0
}

func foreignSection(data map[string]any, root *yaml.Node) *rawRefusal {
	kinds := map[string][]string{"tls": {"options"}}
	for _, proto := range rawProtocols {
		kinds[proto] = []string{"routers", "services", "middlewares", "serversTransports"}
	}
	refuse := func(code, text string, keys ...string) *rawRefusal {
		name, line := strings.Join(keys, "."), keyLine(root, keys...)
		return &rawRefusal{http.StatusConflict, code, map[string]any{"name": name, "line": line}, fmt.Sprintf(text, name, line)}
	}
	extra := "%s on line %d is not part of a route and would be lost, so nothing was saved. Remove it here, or add it to the file itself."
	form := "%s on line %d must be a map of entries, so nothing was saved."
	for _, scope := range sortedKeys(data) {
		if emptyValue(data[scope]) {
			continue
		}
		if kinds[scope] == nil {
			return refuse("raw_extra_section", extra, scope)
		}
		block, ok := data[scope].(map[string]any)
		if !ok {
			return refuse("raw_text_section", form, scope)
		}
		for _, kind := range sortedKeys(block) {
			if emptyValue(block[kind]) {
				continue
			}
			if !slicesContains(kinds[scope], kind) {
				return refuse("raw_extra_section", extra, scope, kind)
			}
			if _, ok := block[kind].(map[string]any); !ok {
				return refuse("raw_text_section", form, scope, kind)
			}
		}
	}
	return nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func routeProtocol(cfg map[string]any, rname string, types []string) string {
	for _, proto := range types {
		if _, ok := sectionMap(cfg, proto, "routers")[rname]; ok {
			return proto
		}
	}
	return ""
}

func (a *App) nameTaken(newData, cfg map[string]any, targetPath, rname string, types []string) *rawRefusal {
	own := routeProtocol(cfg, rname, types)
	for _, proto := range rawProtocols {
		for _, name := range sortedKeys(sectionMap(newData, proto, "routers")) {
			if name == rname && proto == own {
				continue
			}
			for _, path := range append([]string{targetPath}, a.configFiles()...) {
				other, file := cfg, filepath.Base(path)
				if !sameFile(path, targetPath) {
					var err error
					if other, err = parseConfigFile(path); err != nil {
						return &rawRefusal{http.StatusConflict, "file_unreadable", map[string]any{"file": file, "detail": err.Error()},
							"could not read " + file + ": " + err.Error()}
					}
				}
				if _, taken := sectionMap(other, proto, "routers")[name]; taken {
					return &rawRefusal{http.StatusConflict, "raw_route_taken", map[string]any{"name": name, "file": file},
						"A route named " + name + " already exists in " + file + ", so nothing was saved. Choose another name."}
				}
			}
		}
	}
	return nil
}

func writableFile(path string) error {
	fh, err := os.OpenFile(path, os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	return fh.Close()
}

func fileFingerprint(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:16]
}

func (a *App) dependencyFingerprints(origins map[string]any, ownPath string) map[string]string {
	prints := map[string]string{filepath.Base(ownPath): fileFingerprint(ownPath)}
	for _, kinds := range origins {
		kindMap, _ := kinds.(map[string]any)
		for _, names := range kindMap {
			nameMap, _ := names.(map[string]any)
			for _, where := range nameMap {
				base, _ := where.(string)
				if base == "" || prints[base] != "" {
					continue
				}
				for _, path := range a.configFiles() {
					if filepath.Base(path) == base {
						prints[base] = fileFingerprint(path)
						break
					}
				}
			}
		}
	}
	return prints
}

func dependencyScopes(data map[string]any) []routeDep {
	var scopes []routeDep
	for _, proto := range []string{"http", "tcp", "udp"} {
		for _, kind := range []string{"serversTransports", "middlewares"} {
			if len(sectionMap(data, proto, kind)) > 0 {
				scopes = append(scopes, routeDep{Scope: proto, Kind: kind})
			}
		}
	}
	if len(sectionMap(data, "tls", "options")) > 0 {
		scopes = append(scopes, routeDep{Scope: "tls", Kind: "options"})
	}
	return scopes
}

func (a *App) sectionsDefinedElsewhere(newData, cfg map[string]any, targetPath string) (
	unchanged, changed []sharedChange) {
	for _, scope := range dependencyScopes(newData) {
		for name, edited := range sectionMap(newData, scope.Scope, scope.Kind) {
			dep := routeDep{scope.Scope, scope.Kind, name}
			defined, path := a.findDefinition(dep, cfg, targetPath)
			if path == "" || sameFile(path, targetPath) {
				continue
			}
			change := sharedChange{Dep: dep, Path: path, File: filepath.Base(path), Value: edited}
			if reflect.DeepEqual(edited, defined) {
				unchanged = append(unchanged, change)
			} else {
				changed = append(changed, change)
			}
		}
	}
	return unchanged, changed
}

func (a *App) routesUsing(dep routeDep) []string {
	services := map[string]bool{}
	if dep.Kind == "serversTransports" {
		for _, path := range a.configFiles() {
			for name, svc := range sectionMap(readConfigFile(path), dep.Scope, "services") {
				if routeTransportName(svc) == dep.Name {
					services[name] = true
				}
			}
		}
	}
	seen := map[string]bool{}
	for _, path := range a.configFiles() {
		cfg := readConfigFile(path)
		for _, proto := range []string{"http", "tcp", "udp"} {
			if dep.Kind != "options" && proto != dep.Scope {
				continue
			}
			for rname, raw := range sectionMap(cfg, proto, "routers") {
				router, _ := raw.(map[string]any)
				if router == nil {
					continue
				}
				hit := false
				switch dep.Kind {
				case "middlewares":
					hit = slicesContains(localMiddlewareNames(router), dep.Name)
				case "serversTransports":
					svcName := rname
					if sn, ok := router["service"].(string); ok && sn != "" {
						svcName = sn
					}
					hit = services[svcName]
				default:
					tls, _ := router["tls"].(map[string]any)
					option, _ := tls["options"].(string)
					if idx := strings.Index(option, "@"); idx >= 0 {
						option = option[:idx]
					}
					hit = option == dep.Name
				}
				if hit {
					seen[rname] = true
				}
			}
		}
	}
	routes := make([]string, 0, len(seen))
	for name := range seen {
		routes = append(routes, name)
	}
	sort.Strings(routes)
	return routes
}

func (a *App) sharedChangePrompt(changes []sharedChange) []map[string]any {
	prompt := make([]map[string]any, 0, len(changes))
	for _, change := range changes {
		routes := a.routesUsing(change.Dep)
		shown := routes
		if len(shown) > 3 {
			shown = shown[:3]
		}
		prompt = append(prompt, map[string]any{
			"name": change.Dep.Name, "kind": change.Dep.Kind, "file": change.File,
			"usedBy": map[string]any{"count": len(routes), "routes": shown},
		})
	}
	return prompt
}

func (a *App) renamedSharedDefinition(newData, cfg map[string]any, targetPath string) (string, string) {
	for _, proto := range []string{"http", "tcp"} {
		for _, kind := range []string{"middlewares", "serversTransports"} {
			present := sectionMap(newData, proto, kind)
			for rname, raw := range sectionMap(newData, proto, "routers") {
				router, _ := raw.(map[string]any)
				if router == nil {
					continue
				}
				svcName := rname
				if sn, ok := router["service"].(string); ok && sn != "" {
					svcName = sn
				}
				svc := sectionMap(newData, proto, "services")[svcName]
				for _, dep := range routeDependencyNames(proto, router, svc) {
					if dep.Kind != kind || dep.Scope != proto {
						continue
					}
					if _, still := present[dep.Name]; still {
						continue
					}
					_, path := a.findDefinition(dep, cfg, targetPath)
					if path == "" || sameFile(path, targetPath) {
						continue
					}
					for candidate := range present {
						if _, where := a.findDefinition(routeDep{proto, kind, candidate}, cfg,
							targetPath); where == "" {
							return dep.Name, filepath.Base(path)
						}
					}
				}
			}
		}
	}
	return "", ""
}

func (a *App) renamedCopy(newData, cfg map[string]any, targetPath, routeName string) map[string]any {
	for _, proto := range []string{"http", "tcp"} {
		oldRouters := sectionMap(cfg, proto, "routers")
		for name, rawNew := range sectionMap(newData, proto, "routers") {
			newRouter, _ := rawNew.(map[string]any)
			oldRouter, _ := oldRouters[name].(map[string]any)
			if newRouter == nil || oldRouter == nil {
				continue
			}
			kept := map[routeDep]bool{}
			for _, dep := range routeDependencyNames(proto, newRouter, serviceOf(newData, proto, newRouter, name)) {
				kept[dep] = true
			}
			for _, dep := range routeDependencyNames(proto, oldRouter, serviceOf(cfg, proto, oldRouter, name)) {
				if kept[dep] || (dep.Kind != "middlewares" && dep.Kind != "serversTransports") {
					continue
				}
				oldBody, oldPath := a.findDefinition(dep, cfg, targetPath)
				if oldPath == "" {
					continue
				}
				for candidate, body := range sectionMap(newData, dep.Scope, dep.Kind) {
					if candidate == dep.Name {
						continue
					}
					if _, where := a.findDefinition(routeDep{dep.Scope, dep.Kind, candidate}, cfg,
						targetPath); where != "" {
						continue
					}
					if !reflect.DeepEqual(body, oldBody) {
						continue
					}
					others := []string{}
					for _, r := range a.routesUsing(dep) {
						if r != routeName {
							others = append(others, r)
						}
					}
					shown := others
					if len(shown) > 3 {
						shown = shown[:3]
					}
					return map[string]any{
						"from": dep.Name, "to": candidate, "kind": dep.Kind,
						"file":   filepath.Base(oldPath),
						"usedBy": map[string]any{"count": len(others), "routes": shown},
					}
				}
			}
		}
	}
	return nil
}

func serviceOf(data map[string]any, proto string, router map[string]any, rname string) any {
	svcName := rname
	if sn, ok := router["service"].(string); ok && sn != "" {
		svcName = sn
	}
	return sectionMap(data, proto, "services")[svcName]
}

func (a *App) definitionReferenceWarnings(out, origins, cfg map[string]any, targetPath string) []map[string]any {
	warnings := []map[string]any{}
	for _, proto := range []string{"http", "tcp", "udp"} {
		scoped, _ := origins[proto].(map[string]any)
		where, _ := scoped["middlewares"].(map[string]any)
		for name, raw := range sectionMap(out, proto, "middlewares") {
			mw, _ := raw.(map[string]any)
			if mw == nil {
				continue
			}
			refs := []routeDep{}
			if chain, ok := mw["chain"].(map[string]any); ok {
				list, _ := chain["middlewares"].([]any)
				for _, item := range list {
					if child, ok := item.(string); ok {
						refs = append(refs, routeDep{proto, "middlewares", fileReference(child)})
					}
				}
			}
			if errs, ok := mw["errors"].(map[string]any); ok {
				if svc, ok := errs["service"].(string); ok {
					refs = append(refs, routeDep{proto, "services", fileReference(svc)})
				}
			}
			for _, ref := range refs {
				if ref.Name == "" || a.referenceExists(out, cfg, targetPath, ref) {
					continue
				}
				file := filepath.Base(targetPath)
				if origin, ok := where[name].(string); ok && origin != "" {
					file = origin
				}
				warnings = append(warnings, map[string]any{
					"name": name, "kind": ref.Kind, "missing": ref.Name, "file": file,
				})
			}
		}
	}
	return warnings
}

func (a *App) writeSharedDefinitions(changes []sharedChange) error {
	paths := map[string]bool{}
	for _, change := range changes {
		paths[change.Path] = true
	}
	ordered := make([]string, 0, len(paths))
	for path := range paths {
		ordered = append(ordered, path)
	}
	sort.Strings(ordered)
	configs := make(map[string]map[string]any, len(ordered))
	for _, path := range ordered {
		var cfg map[string]any
		if data, err := os.ReadFile(path); err == nil {
			if err := unmarshalConfig(data, &cfg); err != nil {
				return err
			}
		}
		if cfg == nil {
			cfg = map[string]any{}
		}
		configs[path] = cfg
	}
	for _, path := range ordered {
		cfg := configs[path]
		for _, change := range changes {
			if change.Path != path {
				continue
			}
			scoped, _ := cfg[change.Dep.Scope].(map[string]any)
			if scoped == nil {
				scoped = map[string]any{}
				cfg[change.Dep.Scope] = scoped
			}
			holder, _ := scoped[change.Dep.Kind].(map[string]any)
			if holder == nil {
				holder = map[string]any{}
				scoped[change.Dep.Kind] = holder
			}
			holder[change.Dep.Name] = change.Value
		}
		if err := a.createFileBak(path, filepath.Base(path)); err != nil {
			return err
		}
		out, err := marshalConfig(cfg)
		if err != nil {
			return err
		}
		if err := atomicWrite(path, out); err != nil {
			return err
		}
	}
	return nil
}
