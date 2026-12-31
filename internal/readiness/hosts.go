package readiness

import (
	"regexp"
	"slices"
	"strings"
)

var (
	hostCall = regexp.MustCompile("(?i)(!\\s*)?\\bHost(?:Header)?\\(([^)]*)\\)")
	quoted   = regexp.MustCompile("`([^`]*)`|\"([^\"]*)\"")
)

func hostsOf(rule string) []string {
	var out []string
	for _, call := range hostCall.FindAllStringSubmatch(rule, -1) {
		if call[1] != "" {
			continue
		}
		for _, name := range quoted.FindAllStringSubmatch(call[2], -1) {
			if host := strings.ToLower(strings.TrimSpace(name[1] + name[2])); host != "" && !slices.Contains(out, host) {
				out = append(out, host)
			}
		}
	}
	return out
}
