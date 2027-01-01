package routesapi

import "github.com/chr0nzz/traefik-manager/internal/agentstore"

type AgentInfo struct {
	ID, Name, URL, APIKey string
	GitHost, Strong       bool
	GitBranch             string
	StaticPath            string
}

func (a *API) AgentInfo(id string) (*AgentInfo, bool) {
	found, ok := a.findAgent(id)
	if !ok || found == nil {
		return nil, ok
	}
	return &AgentInfo{ID: id, Name: found.Text("name"), URL: found.Text("url"), APIKey: found.Text("api_key"), Strong: found.Text(agentstore.Link) == agentstore.LinkStrong,
		GitHost: found.Truthy("git_host_backup"), GitBranch: found.Text("git_host_branch"), StaticPath: found.Text("static_config_path")}, true
}
