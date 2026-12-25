package providers

import (
	"errors"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/agentstore"
)

var errLock = errors.New("the lock file of agents.yml cannot be used")

func (t *Tabs) Agent(id string, overview any) ([]string, error) {
	found := TabsFromOverview(overview)
	name := strings.Join(found, " ")
	t.mu.Lock()
	defer t.mu.Unlock()
	if name == "" || t.last[id] == name {
		return nil, nil
	}
	turned, err := t.enableAgent(id, found)
	if err != nil {
		return nil, err
	}
	if t.last == nil {
		t.last = map[string]string{}
	}
	t.last[id] = name
	return turned, nil
}

func (t *Tabs) enableAgent(id string, found []string) ([]string, error) {
	unlock, ok := t.Agents.Lock()
	if !ok {
		return nil, errLock
	}
	defer unlock()
	agents, err := t.Agents.Load()
	if err != nil {
		return nil, err
	}
	agent := agentstore.ByID(agents, id)
	if agent == nil {
		return nil, nil
	}
	tabs, seen, turned := offer(found, agent.Get(tabsKey), agent.Get(seenKey))
	if tabs == nil {
		return nil, nil
	}
	agent.Set(tabsKey, tabs)
	agent.Set(seenKey, seen)
	return turned, t.Agents.Save(agents)
}

func (t *Tabs) Keep(agents map[string]bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for id := range t.last {
		if !agents[id] {
			delete(t.last, id)
		}
	}
}
