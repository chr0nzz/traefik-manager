package monitor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/reach"
)

const (
	agentWorkers  = 6
	healthTimeout = 5 * time.Second
	answerLimit   = 20 * time.Second
	maxVersion    = 64 << 10
	maxOverview   = 1 << 20
	maxValues     = 300000
)

var (
	errSkip       = errors.New("not checked")
	errAnswer     = errors.New("the answer cannot be read")
	agentPatience = 45 * time.Second
)

type verdict int

const (
	unknown verdict = iota
	yes
	no
	refused
)

type server struct {
	id    string
	name  string
	agent *agentcfg.Agent

	spent   time.Duration
	up      verdict
	keyOK   verdict
	version *reach.Response
}

func (c *Checks) servers() ([]*server, bool) {
	now := c.cycle()
	now.once.Do(func() {
		list, err := c.Agents.Load()
		if err != nil {
			c.Agents.Note(err)
			return
		}
		now.known = true
		for i := range list {
			rec := agentcfg.From(&list[i])
			if rec.ID == "" {
				continue
			}
			name := rec.Name
			if name == "" {
				name = rec.ID
			}
			now.servers = append(now.servers, &server{id: rec.ID, name: name, agent: rec})
		}
	})
	return now.servers, now.known
}

func agentIDs(servers []*server) map[string]bool {
	out := map[string]bool{}
	for _, a := range servers {
		out[a.id] = true
	}
	return out
}

func knownServers(servers []*server) map[string]bool {
	out := agentIDs(servers)
	out[HostServer] = true
	return out
}

func each[T any](c *Checks, ctx context.Context, servers []*server, workers int, ask func(context.Context, *server) T) []T {
	out := make([]T, len(servers))
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(workers, len(servers)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				func() {
					defer func() {
						if r := recover(); r != nil {
							c.tell(c.Error, "agent "+servers[i].name, fmt.Sprintf("A check failed for agent %s: %v", servers[i].name, r))
						}
					}()
					if ctx.Err() == nil {
						out[i] = ask(ctx, servers[i])
					}
				}()
			}
		}()
	}
	for i := range servers {
		next <- i
	}
	close(next)
	wg.Wait()
	return out
}

func (c *Checks) send(ctx context.Context, a *server, r *reach.Request) (*reach.Response, error) {
	if ctx.Err() != nil || a.spent >= agentPatience {
		return nil, errSkip
	}
	start := time.Now()
	resp, err := c.Reach.Send(ctx, r)
	a.spent += time.Since(start)
	if err != nil {
		if ctx.Err() != nil {
			return nil, errSkip
		}
		return nil, err
	}
	about := "redirect " + a.id
	if resp.Status >= 300 && resp.Status < 400 {
		err := &agentcfg.RedirectError{Status: resp.Status, T: i18n.Null}
		c.tell(c.Warn, about, fmt.Sprintf("Agent %s: %v", a.name, err))
		return nil, err
	}
	if !r.NoBody {
		c.fine(about)
	}
	return resp, nil
}

func (c *Checks) reachable(ctx context.Context, a *server) verdict {
	if a.up == unknown {
		resp, err := c.send(ctx, a, &reach.Request{Method: http.MethodGet, URL: a.agent.URL + "/health", Timeout: healthTimeout, Open: true, NoBody: true})
		switch {
		case errors.Is(err, errSkip):
		case err == nil && resp.Status == http.StatusOK:
			a.up = yes
		default:
			a.up = no
		}
	}
	return a.up
}

func (c *Checks) ask(ctx context.Context, a *server, path string, most int64) (*reach.Response, error) {
	r := a.agent.Request(http.MethodGet, path, nil)
	r.Total, r.MaxBody = answerLimit, most
	return c.send(ctx, a, r)
}

func (c *Checks) keyAccepted(ctx context.Context, a *server) verdict {
	if a.keyOK == unknown {
		resp, err := c.ask(ctx, a, "/api/traefik/version", maxVersion)
		switch {
		case errors.Is(err, errSkip):
		case reach.IsNotStrong(err):
			a.keyOK = refused
		case err == nil && resp.Status == http.StatusUnauthorized:
			a.keyOK = no
		default:
			a.keyOK, a.version = yes, resp
		}
	}
	return a.keyOK
}

func (c *Checks) usable(ctx context.Context, a *server) bool {
	return c.reachable(ctx, a) == yes && c.keyAccepted(ctx, a) == yes
}

func decodeAnswer(raw []byte) (any, error) {
	if bytes.Count(raw, []byte(","))+bytes.Count(raw, []byte("["))+bytes.Count(raw, []byte("{")) > maxValues {
		return nil, errAnswer
	}
	return decodeJSON(raw)
}

func (c *Checks) agentJSON(ctx context.Context, a *server, path string, most int64) (any, error) {
	resp, err := c.ask(ctx, a, path, most)
	if err != nil {
		return nil, err
	}
	if resp.Status != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.Status)
	}
	return decodeAnswer(resp.Body)
}
