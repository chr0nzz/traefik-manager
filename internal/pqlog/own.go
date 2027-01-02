package pqlog

import "bytes"

const (
	testPath  = "/api/way/"
	testToken = 32
)

var ownAgents = []string{"traefik-manager/", "traefik-manager-agent/"}

func (e *entry) ownTest() bool {
	named := false
	for _, name := range ownAgents {
		named = named || bytes.HasPrefix(e.agent, []byte(name))
	}
	if named && bytes.HasSuffix(e.agent, []byte(" (health check)")) {
		return true
	}
	if named && len(e.curve) > 0 && kindOf(unquoted(e.curve[:min(len(e.curve), maxLabel)])) == postQuantum {
		return true
	}
	path, _, _ := bytes.Cut(e.path, []byte("?"))
	at := bytes.LastIndex(path, []byte(testPath))
	if !named && len(e.agent) > 0 || at < 0 || len(path)-at-len(testPath) != testToken {
		return false
	}
	return len(bytes.Trim(path[at+len(testPath):], "0123456789abcdef")) == 0
}
