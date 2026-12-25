package providers

import (
	"strings"
	"sync"

	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	tabsKey = "visible_tabs"
	seenKey = "provider_tabs_seen"
)

type Tabs struct {
	Settings *settings.Store
	Agents   *agentstore.Store

	mu   sync.Mutex
	host string
	last map[string]string
}

func offer(found []string, tabsNow, seenNow any) (tabs yamlrt.Map, seen []any, turned []string) {
	old, _ := seenNow.([]any)
	fresh := NewlySeen(found, old)
	if len(fresh) == 0 {
		return nil, nil, nil
	}
	now, _ := tabsNow.(yamlrt.Map)
	tabs, seen = append(yamlrt.Map{}, now...), append([]any{}, old...)
	for _, tab := range fresh {
		seen = append(seen, tab)
		at := -1
		for i := range tabs {
			if tabs[i].Key == tab {
				at = i
			}
		}
		if at < 0 {
			tabs = append(tabs, yamlrt.Item{Key: tab})
			at = len(tabs) - 1
		}
		if !settings.Truthy(tabs[at].Value) {
			turned = append(turned, tab)
		}
		tabs[at].Value = true
	}
	return tabs, seen, turned
}

func (t *Tabs) Host(overview any) ([]string, error) {
	found := TabsFromOverview(overview)
	name := strings.Join(found, " ")
	t.mu.Lock()
	defer t.mu.Unlock()
	if name == "" || t.host == name {
		return nil, nil
	}
	var turned []string
	readable := true
	_, err := t.Settings.Modify(func(s yamlrt.Map) settings.Changes {
		if t.Settings.Unreadable() != "" {
			readable = false
			return nil
		}
		tabsNow, _ := s.Get(tabsKey)
		seenNow, _ := s.Get(seenKey)
		tabs, seen, on := offer(found, tabsNow, seenNow)
		if turned = on; tabs == nil {
			return nil
		}
		return settings.Changes{{Key: tabsKey, Value: tabs}, {Key: seenKey, Value: seen}}
	})
	if err != nil {
		return nil, err
	}
	if readable {
		t.host = name
	}
	return turned, nil
}
