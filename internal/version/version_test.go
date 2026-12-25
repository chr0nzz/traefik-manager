package version

import (
	"regexp"
	"testing"
)

func TestTheVersionIsARelease(t *testing.T) {
	if !regexp.MustCompile(`^\d+\.\d+\.\d+(-beta\.\d+)?$`).MatchString(App) {
		t.Errorf("%q", App)
	}
	if UserAgent() != "traefik-manager/"+App || AgentUserAgent() != "traefik-manager-agent/"+App {
		t.Errorf("%s %s", UserAgent(), AgentUserAgent())
	}
}
