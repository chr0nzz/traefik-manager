package middlewaresapi

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	catalogHost    = "https://plugins.traefik.io/"
	catalogURL     = catalogHost + "api/services/plugins"
	catalogTTL     = 24 * time.Hour
	catalogRetry   = 15 * time.Minute
	catalogTimeout = 8 * time.Second
	catalogHops    = 5
)

type Catalog struct {
	Reach *reach.Client
	Now   func() time.Time

	mu   sync.Mutex
	next time.Time
	last map[string]any
}

func (l *Catalog) Versions() map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now
	if l.Now != nil {
		now = l.Now
	}
	if at := now(); at.After(l.next) {
		if found := l.fetch(); len(found) > 0 {
			l.last, l.next = found, at.Add(catalogTTL)
		} else {
			l.next = at.Add(catalogRetry)
		}
	}
	if l.last == nil {
		return map[string]any{}
	}
	return l.last
}

func (l *Catalog) fetch() map[string]any {
	ctx, cancel := context.WithTimeout(context.Background(), 2*catalogTimeout)
	defer cancel()
	target := catalogURL
	for range catalogHops {
		resp, err := l.Reach.Send(ctx, &reach.Request{Method: "GET", URL: target, Timeout: catalogTimeout})
		if err != nil {
			return nil
		}
		switch resp.Status {
		case 301, 302, 303, 307, 308:
			if resp.Location != "" {
				next, ok := reach.Join(target, resp.Location)
				if !ok || !strings.HasPrefix(next, catalogHost) {
					return nil
				}
				target = next
				continue
			}
		}
		if resp.Status >= 400 {
			return nil
		}
		return versions(resp)
	}
	return nil
}

func versions(resp *reach.Response) map[string]any {
	res, err := traefikapi.Decode(resp)
	items, ok := res.Value.([]any)
	if err != nil || res.None || !ok {
		return nil
	}
	out := map[string]any{}
	for _, v := range items {
		item, ok := v.(yamlrt.Map)
		if !ok {
			return nil
		}
		mod, version := pyurl.PyLower(word(item, "import")), word(item, "latestVersion")
		if mod != "" && version != "" {
			out[mod] = version
		}
	}
	return out
}

func word(item yamlrt.Map, key string) string {
	v, _ := item.Get(key)
	if !settings.Truthy(v) {
		return ""
	}
	return settings.PyStrip(settings.PyStr(v))
}
