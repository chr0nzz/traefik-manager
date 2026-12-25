package dashboard

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	ManagerRepo = "chr0nzz/traefik-manager"
	TraefikRepo = "traefik/traefik"

	releaseTTL     = time.Hour
	releaseRetry   = 5 * time.Minute
	releaseTimeout = 10 * time.Second
	maxRelease     = 2 << 20
	maxHops        = 5
	githubAPI      = "https://api.github.com/"
	githubPages    = "https://github.com/"
	errorRunes     = 120
	notUsable      = "the answer from GitHub is not the expected JSON"
	tooLarge       = "the answer from GitHub is too large"
)

type Release struct {
	Tag   string
	URL   string
	Notes string
	Error *i18n.Spec
	Text  string
}

func (r Release) ErrorText(t *i18n.Translations) string {
	if r.Error != nil {
		return i18n.Render(r.Error, t)
	}
	return r.Text
}

type Releases struct {
	Reach *reach.Client
	Now   func() time.Time

	mu    sync.Mutex
	repos map[string]*release
}

type release struct {
	mu   sync.Mutex
	at   time.Time
	ttl  time.Duration
	info Release
	have bool
}

func StripV(v any) string {
	if !settings.Truthy(v) {
		return ""
	}
	s := settings.PyStrip(settings.PyStr(v))
	if strings.HasPrefix(s, "v") || strings.HasPrefix(s, "V") {
		return s[1:]
	}
	return s
}

func (r *Releases) entry(repo string) *release {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.repos == nil {
		r.repos = map[string]*release{}
	}
	e := r.repos[repo]
	if e == nil {
		e = &release{}
		r.repos[repo] = e
	}
	return e
}

func (r *Releases) Info(repo string) Release {
	e := r.entry(repo)
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now
	if r.Now != nil {
		now = r.Now
	}
	at := now()
	if e.have && at.Sub(e.at) < e.ttl {
		return e.info
	}
	info, ttl := r.lookup(repo)
	if info.Tag == "" && e.info.Tag != "" {
		kept := e.info
		kept.Error, kept.Text = info.Error, info.Text
		info = kept
	}
	e.at, e.ttl, e.info, e.have = at, ttl, info, true
	return info
}

func (r *Releases) lookup(repo string) (Release, time.Duration) {
	path := "repos/" + repo + "/releases/latest"
	resp, err := r.fetch(githubAPI + path)
	if err != nil {
		return failed(err, "/"+path), releaseRetry
	}
	switch {
	case resp.Status == 403 || resp.Status == 429:
		return Release{Error: &i18n.Spec{ID: "rate limited by GitHub, retrying later"}}, releaseTTL
	case resp.Status != 200:
		return Release{Error: &i18n.Spec{ID: "GitHub returned HTTP %(status_code)d",
			Params: []i18n.Param{{Key: "status_code", Value: int64(resp.Status)}}}}, releaseRetry
	case len(resp.Body) > maxRelease:
		return Release{Text: tooLarge}, releaseRetry
	}
	res, err := traefikapi.Decode(resp)
	if err != nil || res.None {
		return Release{Text: notUsable}, releaseRetry
	}
	if !settings.Truthy(res.Value) {
		return Release{}, releaseTTL
	}
	data, ok := res.Value.(yamlrt.Map)
	if !ok {
		return Release{Text: notUsable}, releaseRetry
	}
	text := func(k string) string {
		v, _ := data.Get(k)
		if !settings.Truthy(v) {
			return ""
		}
		return settings.PyStr(v)
	}
	tag, _ := data.Get("tag_name")
	info := Release{Tag: StripV(tag), URL: text("html_url"), Notes: text("body")}
	if !strings.HasPrefix(info.URL, githubPages) {
		info.URL = ""
	}
	return info, releaseTTL
}

var errRedirect = errors.New("redirect outside the GitHub API")

func (r *Releases) fetch(target string) (*reach.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*releaseTimeout)
	defer cancel()
	for range maxHops {
		resp, err := r.Reach.Send(ctx, &reach.Request{Method: "GET", URL: target, Timeout: releaseTimeout,
			Header: map[string]string{"Accept": "application/vnd.github.v3+json"}})
		if err != nil {
			return nil, err
		}
		switch resp.Status {
		case 301, 302, 303, 307, 308:
		default:
			return resp, nil
		}
		if resp.Location == "" {
			return resp, nil
		}
		next, ok := reach.Join(target, resp.Location)
		if !ok || !strings.HasPrefix(next, githubAPI) {
			return nil, errRedirect
		}
		target = next
	}
	return nil, errRedirect
}

func failed(err error, path string) Release {
	pool := "HTTPSConnectionPool(host='api.github.com', port=443): "
	if errors.Is(err, reach.ErrTooLarge) {
		return Release{Text: tooLarge}
	}
	switch reach.Kind(err) {
	case "refused", "dns", "no_route", "network", "timeout", "tls":
		if text := pool + "Max retries exceeded with url: " + path; len(text) >= errorRunes {
			return Release{Text: text[:errorRunes]}
		}
	case "read_timeout":
		if strings.Contains(err.Error(), "awaiting response headers") {
			return Release{Text: pool + "Read timed out. (read timeout=10)"}
		}
	}
	if errors.Is(err, errRedirect) {
		return Release{Text: "GitHub redirects to an address outside its API"}
	}
	return Release{Text: reach.FailureText(err, githubAPI, i18n.Null)}
}
