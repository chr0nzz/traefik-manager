package main

import (
	"net/http"
	"path/filepath"
	"strings"
)

var routeTypes = []string{"http", "tcp", "udp"}

func routeType(sent string) string {
	sent = strings.ToLower(strings.TrimSpace(sent))
	if slicesContains(routeTypes, sent) {
		return sent
	}
	return ""
}

func pickRouteType(paths []string, name, sent string, content map[string]any) ([]string, *rawRefusal) {
	if sent != "" {
		return []string{sent}, nil
	}
	found := map[string]bool{}
	for _, path := range paths {
		cfg := readConfigFile(path)
		for _, proto := range routeTypes {
			if _, ok := sectionMap(cfg, proto, "routers")[name]; ok {
				found[proto] = true
			}
		}
	}
	if len(found) < 2 {
		return routeTypes, nil
	}
	var types []string
	kept := false
	for _, proto := range routeTypes {
		if !found[proto] {
			continue
		}
		types = append(types, proto)
		if _, ok := sectionMap(content, proto, "routers")[name]; ok {
			kept = true
		}
	}
	if kept {
		return types[:1], nil
	}
	shown := strings.ToUpper(strings.Join(types, ", "))
	return nil, &rawRefusal{http.StatusConflict, "route_type_needed", map[string]any{"name": name, "types": shown, "field": "protocol"},
		name + " is the name of more than one route here (" + shown + "), so nothing was changed. Update the app you are using, or send protocol to choose one."}
}

func severalFiles(paths []string, name string, types []string) *rawRefusal {
	for _, path := range paths {
		for _, proto := range types {
			if _, ok := sectionMap(readConfigFile(path), proto, "routers")[name]; !ok {
				continue
			}
			var files []string
			for _, p := range paths {
				if _, ok := sectionMap(readConfigFile(p), proto, "routers")[name]; ok {
					files = append(files, filepath.Base(p))
				}
			}
			if len(files) < 2 {
				return nil
			}
			shown := strings.Join(files, ", ")
			return &rawRefusal{http.StatusConflict, "route_file_needed", map[string]any{"name": name, "files": shown, "field": "route_id"},
				name + " is the name of more than one route here (" + shown + "), so nothing was changed. Update the app you are using, or send route_id to choose one."}
		}
	}
	return nil
}
