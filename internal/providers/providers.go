package providers

import (
	"sort"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const maxName = 64

var tabFor = map[string]string{
	"docker": "docker", "swarm": "swarm",
	"kubernetes": "kubernetes", "kubernetescrd": "kubernetes", "kubernetesingress": "kubernetes", "kubernetesgateway": "kubernetes",
	"nomad": "nomad", "ecs": "ecs", "consulcatalog": "consulcatalog", "consul": "consul",
	"etcd": "etcd", "redis": "redis", "zookeeper": "zookeeper", "http": "http_provider", "internal": "internal",
}

var labels = map[string]any{
	"docker": "Docker", "swarm": "Swarm", "kubernetes": "Kubernetes", "nomad": "Nomad", "ecs": "ECS", "consulcatalog": "Consul Catalog",
	"consul": "Consul", "etcd": "etcd", "redis": "Redis", "zookeeper": "ZooKeeper",
	"http_provider": &i18n.Spec{ID: "HTTP provider"}, "internal": &i18n.Spec{ID: "Internal", Ctx: "provider"},
}

func Label(tab string) any {
	if l, ok := labels[tab]; ok {
		return l
	}
	return tab
}

func TabFor(provider any) string {
	name, ok := provider.(string)
	if !ok {
		return ""
	}
	if name = settings.PyStrip(name); len(name) > maxName {
		name = strings.TrimLeft(name, "@")
	}
	if len(name) > maxName {
		return ""
	}
	return tabFor[strings.TrimLeft(pyurl.PyLower(name), "@")]
}

type found map[string]bool

func (f found) add(provider any) {
	if tab := TabFor(provider); tab != "" {
		f[tab] = true
	}
}

func (f found) list() []string {
	out := make([]string, 0, len(f))
	for tab := range f {
		out = append(out, tab)
	}
	sort.Strings(out)
	return out
}

func TabsFromOverview(overview any) []string {
	f := found{}
	top, _ := overview.(yamlrt.Map)
	names, _ := top.Get("providers")
	switch x := names.(type) {
	case []any:
		for _, name := range x {
			f.add(name)
		}
	case yamlrt.Map:
		for _, it := range x {
			f.add(it.Key)
		}
	}
	return f.list()
}

func TabsFromRouters(payload any) []string {
	var rows []any
	switch x := payload.(type) {
	case yamlrt.Map:
		for _, proto := range []string{"http", "tcp", "udp"} {
			v, _ := x.Get(proto)
			list, _ := v.([]any)
			rows = append(rows, list...)
		}
	case []any:
		rows = x
	}
	f := found{}
	for _, r := range rows {
		row, _ := r.(yamlrt.Map)
		provider, _ := row.Get("provider")
		if !settings.Truthy(provider) {
			name, _ := row.Get("name")
			text, _ := name.(string)
			provider = text[strings.LastIndex(text, "@")+1:]
		}
		f.add(provider)
	}
	return f.list()
}

func NewlySeen(detected []string, seen []any) []string {
	known := make(map[string]bool, len(seen))
	for _, t := range seen {
		known[settings.PyStr(t)] = true
	}
	var out []string
	for _, tab := range detected {
		if !known[tab] {
			out = append(out, tab)
		}
	}
	sort.Strings(out)
	return out
}
