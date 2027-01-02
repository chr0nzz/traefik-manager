package agentsapi

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	linkFirst = 5 * time.Second
	linkEvery = 30 * time.Second

	linkAtOnce = 8
)

func healthRequest(url string) *reach.Request {
	return &reach.Request{Method: "GET", URL: url + "/health", Timeout: healthTimeout, Open: true, MaxBody: maxHealthAnswer, Fresh: strings.HasPrefix(url, "https://")}
}

func linkState(resp *reach.Response) string {
	if resp.Strong() {
		return "pq"
	}
	return "classic"
}

func (a *API) WatchLinks(ctx context.Context, tell func(level string, note *i18n.Spec), info *log.Logger) {
	timer := time.NewTimer(linkFirst)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		a.judgeLinks(ctx, tell, info)
		timer.Reset(linkEvery)
	}
}

func (a *API) judgeLinks(ctx context.Context, tell func(level string, note *i18n.Spec), info *log.Logger) {
	list, err := a.Agents.Load()
	if err != nil {
		return
	}
	var all sync.WaitGroup
	var mu sync.Mutex
	slots, found := make(chan struct{}, linkAtOnce), map[string]verdict{}
	for _, ag := range list {
		url := agentstore.CleanURL(ag.Text("url"))
		if ctx.Err() != nil || ag.Text(agentstore.Link) != "" || !strings.HasPrefix(url, "https://") {
			continue
		}
		slots <- struct{}{}
		all.Go(func() {
			defer func() { <-slots }()
			if link, _ := a.judgeLink(ctx, url); link != "" {
				mu.Lock()
				defer mu.Unlock()
				found[ag.Text("id")] = verdict{url, link}
			}
		})
	}
	if all.Wait(); len(found) == 0 {
		return
	}
	for _, name := range a.keepLinks(found) {
		if info != nil {
			info.Printf("The key of agent %s is only sent over post-quantum encryption from now on", name)
		}
		if tell != nil {
			tell("success", &i18n.Spec{ID: "Agent %(name)s is post-quantum only now. Its key is not sent over older encryption any more", Params: []i18n.Param{p("name", name)}})
		}
	}
}

type verdict struct{ url, link string }

func (a *API) judgeLink(ctx context.Context, url string) (link string, strong bool) {
	resp, err := a.Reach.Send(ctx, healthRequest(url))
	if err != nil || resp.Status != 200 {
		return "", false
	}
	v, _ := agentcfg.DecodeJSON(resp.Body)
	m, _ := v.(yamlrt.Map)
	said, _ := m.Get("version")
	version, _ := said.(string)
	if version == "" {
		return "", false
	}
	if strings.HasPrefix(strings.TrimPrefix(version, "v"), "2.") && resp.Strong() {
		return agentstore.LinkStrong, true
	}
	return agentstore.LinkAny, resp.Strong()
}

func (a *API) keepLinks(found map[string]verdict) (strong []string) {
	unlock, ok := a.Agents.Lock()
	if !ok {
		return nil
	}
	defer unlock()
	list, err := a.Agents.Load()
	if err != nil {
		return nil
	}
	changed := false
	for i := range list {
		v, judged := found[list[i].Text("id")]
		if !judged || list[i].Text(agentstore.Link) != "" || agentstore.CleanURL(list[i].Text("url")) != v.url {
			continue
		}
		list[i].Set(agentstore.Link, v.link)
		if changed = true; v.link == agentstore.LinkStrong {
			strong = append(strong, list[i].Text("name"))
		}
	}
	if !changed || a.Agents.Save(list) != nil {
		return nil
	}
	return strong
}

func (a *API) linkSetting(id string) string {
	list, err := a.Agents.Load()
	if ag := agentstore.ByID(list, id); err == nil && ag != nil {
		return ag.Text(agentstore.Link)
	}
	return ""
}
