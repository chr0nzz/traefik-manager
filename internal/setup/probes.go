package setup

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/settingsapi"
)

var errBusy = errors.New("another change is being saved")

const crowdSecTimeout = 5 * time.Second

type probe struct {
	a       *API
	ask     func(c *gate.Call, d flaskjson.Dict) gate.Reply
	limited bool
	hidden  bool
}

func (probe) Prepare(c *gate.Call) bool {
	b, _ := flaskjson.Read(c)
	c.State = b
	return true
}

func (p probe) Limits(c *gate.Call) []*gate.Limit {
	if !p.limited {
		return nil
	}
	return []*gate.Limit{{Limit: ratelimit.Limit{Value: "10 per minute", Key: c.Remote}}}
}

func (p probe) Serve(c *gate.Call) gate.Reply {
	if refusal := p.closed(c); refusal != nil {
		return *refusal
	}
	if c.Refused() {
		return c.Refusal()
	}
	d := flaskjson.AsDict(flaskjson.Silent(c.State.(flaskjson.Body)))
	if !d.OK {
		return flaskjson.ServerError(c)
	}
	return p.ask(c, d)
}

func (p probe) closed(c *gate.Call) *gate.Reply {
	s, unreadable := p.a.Settings.LoadState()
	over := unreadable != "" || on(s, "setup_complete")
	if !p.hidden {
		if over {
			r := no(http.StatusForbidden, c.T().Gettext("Setup already complete"))
			return &r
		}
		return nil
	}
	if !over {
		c.CheckSession()
		over = c.AuthRequired() && passwordSet(c, s) && !c.SignedIn()
	}
	if over {
		r := gate.NotFound()
		return &r
	}
	return c.CSRFRefusal()
}

func no(status int, message string) gate.Reply {
	return gate.JSONReply(status, map[string]any{"ok": false, "error": message})
}

func yes() gate.Reply { return gate.JSONReply(http.StatusOK, map[string]any{"ok": true}) }

func sent(d flaskjson.Dict, key string) string {
	return settings.PyStrip(settings.PyStr(d.Get(key, "")))
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func (a *API) testCrowdSec(c *gate.Call, d flaskjson.Dict) gate.Reply {
	address, key := sent(d, "url"), sent(d, "key")
	if !reach.IsHTTP(address) {
		return no(http.StatusBadRequest, c.T().Gettext("Enter an http:// or https:// URL"))
	}
	if !reach.SSRFOK(c.Request().Context(), a.Reach.Resolver, address) {
		return no(http.StatusBadRequest, c.T().Gettext("Target address not allowed"))
	}
	address = strings.TrimRight(address, "/") + "/v1/decisions"
	resp, err := a.Reach.Send(c.Request().Context(), &reach.Request{Method: http.MethodGet, URL: address, Timeout: crowdSecTimeout, NoBody: true,
		Header: map[string]string{"X-Api-Key": key, "Accept": "application/json"}})
	if err != nil {
		return no(http.StatusOK, cut(gitbackup.Redact(reach.FailureText(err, address, c.T()), key, address), 120))
	}
	if resp.Status == http.StatusUnauthorized || resp.Status == http.StatusForbidden {
		return no(http.StatusOK, c.T().Gettext("Reached the LAPI, but the key was refused"))
	}
	if failed := reach.HTTPError(resp); failed != "" {
		return no(http.StatusOK, cut(gitbackup.Redact(failed, key, address), 120))
	}
	return yes()
}

func (a *API) testGit(c *gate.Call, d flaskjson.Dict) gate.Reply {
	rem := gitbackup.Remote{URL: sent(d, "repo_url"), Token: sent(d, "token"), Username: sent(d, "username")}
	if rem.URL == "" {
		return no(http.StatusBadRequest, c.T().Gettext("No repository URL"))
	}
	err := a.Git.Test(c.Request().Context(), rem)
	if err == nil {
		return yes()
	}
	var f *gitbackup.Failure
	detail := ""
	if errors.As(err, &f) {
		switch f.Reason {
		case gitbackup.BadScheme:
			return no(http.StatusBadRequest, c.T().Gettext("Unsupported URL - use https://, http://, ssh:// or git://"))
		case gitbackup.BadAddress:
			return no(http.StatusBadRequest, c.T().Gettext("Target address not allowed"))
		case "":
			detail = cut(f.Detail, 160)
		}
	}
	if detail == "" {
		detail = c.T().Gettext("Could not reach repository")
	}
	return no(http.StatusOK, detail)
}

func (a *API) testTraefik(c *gate.Call, d flaskjson.Dict) gate.Reply {
	address := a.Settings.SafeAPIURL(sent(d, "url"))
	if address == "" {
		return no(http.StatusBadRequest, c.T().Gettext("Invalid URL"))
	}
	if !reach.SSRFOK(context.Background(), a.Reach.Resolver, address) {
		return no(http.StatusBadRequest, c.T().Gettext("Target address not allowed"))
	}
	return settingsapi.AskTraefik(c, a.Reach, settingsapi.TraefikLogin{URL: address, User: sent(d, "user"), Pass: sent(d, "password")})
}
