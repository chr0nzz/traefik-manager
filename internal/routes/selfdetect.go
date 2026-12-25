package routes

import (
	"maps"
	"slices"
	"strings"
)

const defaultService = "http://traefik-manager:5000"

func leadsHere(url string) bool {
	return strings.Contains(url, "traefik-manager") || strings.Contains(url, ":5000")
}

func servesHere(service *Dict) (bool, bool) {
	lb, ok := orDict(service.GetOr("loadBalancer", nil)).(*Dict)
	if !ok {
		return false, false
	}
	servers, ok := orList(lb.GetOr("servers", nil)).([]any)
	if !ok {
		return false, false
	}
	here := false
	for _, entry := range servers {
		server, ok := entry.(*Dict)
		if !ok {
			return false, false
		}
		if url := server.GetOr("url", nil); showTrue(url) && leadsHere(showStr(url)) {
			here = true
		}
	}
	return here, true
}

func ownDomain(data *Dict) string {
	http, ok := orDict(data.GetOr("http", nil)).(*Dict)
	if !ok {
		return ""
	}
	routers, ok1 := orDict(http.GetOr("routers", nil)).(*Dict)
	services, ok2 := orDict(http.GetOr("services", nil)).(*Dict)
	if !ok1 || !ok2 {
		return ""
	}
	for _, name := range routers.Keys {
		router, ok := routers.M[name].(*Dict)
		if !ok {
			return ""
		}
		service, ok := orStr(router.GetOr("service", nil)).(string)
		if !ok {
			return ""
		}
		target, ok := orDict(services.GetOr(svcKey(service), nil)).(*Dict)
		if !ok {
			return ""
		}
		here, ok := servesHere(target)
		if !ok {
			return ""
		}
		if !here {
			continue
		}
		if hosts := RuleHosts(showStr(orStr(router.GetOr("rule", "")))); len(hosts) > 0 {
			return hosts[0]
		}
	}
	return ""
}

func DetectOwnDomain(files []*Parsed) string {
	for _, f := range files {
		if !f.Exists || f.Unusable() {
			continue
		}
		if domain := ownDomain(f.Display); domain != "" {
			return domain
		}
	}
	return ""
}

func OwnRouteFromLabels(labels map[string]string) (domain, service string) {
	for _, k := range slices.Sorted(maps.Keys(labels)) {
		if strings.HasPrefix(k, "traefik.http.routers.") && strings.HasSuffix(k, ".rule") {
			if hosts := RuleHosts(labels[k]); len(hosts) > 0 {
				domain = hosts[0]
			}
		}
		if strings.HasPrefix(k, "traefik.http.services.") && strings.HasSuffix(k, ".loadbalancer.server.url") {
			service = labels[k]
		}
	}
	if domain == "" {
		return "", ""
	}
	if service == "" {
		service = defaultService
	}
	return domain, service
}
