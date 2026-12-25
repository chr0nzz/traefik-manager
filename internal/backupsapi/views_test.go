package backupsapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/backupsapi"
	"github.com/chr0nzz/traefik-manager/internal/certsapi"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

type scripted struct {
	*gitbackup.Runner
	dir string
}

type script struct {
	RC     int     `json:"rc"`
	Err    string  `json:"err"`
	Same   bool    `json:"same"`
	Commit *string `json:"commit"`
	Push   *string `json:"push"`
}

func (s scripted) script() (out script) {
	b, _ := os.ReadFile(filepath.Join(s.dir, "git-script.json"))
	json.Unmarshal(b, &out)
	return out
}

func (s scripted) note(name string, v any) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
	os.WriteFile(filepath.Join(s.dir, name), bytes.TrimSuffix(b.Bytes(), []byte("\n")), 0o644)
}

func (s scripted) Test(ctx context.Context, rem gitbackup.Remote) error {
	if !gitbackup.ValidURL(rem.URL) {
		return &gitbackup.Failure{Reason: gitbackup.BadScheme}
	}
	if !s.Allowed(ctx, gitbackup.HostRepo, rem.URL) {
		return &gitbackup.Failure{Reason: gitbackup.BadAddress}
	}
	if rem.Token == "" {
		rem.Username = ""
	}
	s.note("asked.json", map[string]any{"url": rem.URL, "username": rem.Username, "token": rem.Token})
	if sc := s.script(); sc.RC != 0 {
		return &gitbackup.Failure{Step: gitbackup.StepPush, Detail: gitbackup.Redact(sc.Err, rem.Token, rem.URL)}
	}
	return nil
}

func (s scripted) Push(ctx context.Context, repo string, rem gitbackup.Remote, ch gitbackup.Change) gitbackup.Outcome {
	if !gitbackup.ValidURL(rem.URL) {
		return gitbackup.Outcome{Err: &gitbackup.Failure{Step: gitbackup.StepInit, Reason: gitbackup.BadScheme}}
	}
	if !s.Allowed(ctx, repo, rem.URL) {
		return gitbackup.Outcome{Err: &gitbackup.Failure{Step: gitbackup.StepInit, Reason: gitbackup.BadAddress}}
	}
	set, err := ch.Files(ctx)
	if err != nil {
		return gitbackup.Outcome{Err: err}
	}
	files := map[string]string{}
	for _, f := range set.Files {
		files[f.Path] = string(f.Data)
	}
	if rem.Token == "" {
		rem.Username = ""
	}
	sc := s.script()
	req := map[string]any{"url": rem.URL, "username": rem.Username, "token": rem.Token, "branch": rem.Branch, "files": files, "message": ch.Message}
	if sc.Same {
		req["message"] = nil
	}
	s.note("push-"+repo+".json", req)
	switch {
	case sc.Same:
		return gitbackup.Outcome{}
	case sc.Commit != nil:
		return gitbackup.Outcome{Err: &gitbackup.Failure{Step: gitbackup.StepCommit, Detail: gitbackup.Redact(*sc.Commit, rem.Token, rem.URL)}}
	case sc.Push != nil:
		return gitbackup.Outcome{Err: &gitbackup.Failure{Step: gitbackup.StepPush, Detail: gitbackup.Redact(*sc.Push, rem.Token, rem.URL)}}
	}
	return gitbackup.Outcome{Changed: true}
}

type dockerFake struct{ to *reach.Client }

func (f dockerFake) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := f.to.Send(r.Context(), &reach.Request{Method: r.Method, URL: r.URL.String()})
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: resp.Status, Header: resp.Header, Body: io.NopCloser(bytes.NewReader(resp.Body)), Request: r}, nil
}

func withStores(a *backupsapi.API, routes *routesapi.API, control *traefikctl.Control, limits *traefikctl.Limits) {
	certs := &certsapi.API{Settings: a.Settings, Paths: &settings.Paths{Store: a.Settings, AppDir: a.AppDir}, Routes: routes, Control: control, Limits: limits, Notify: a.Notify, Now: a.Now}
	a.Certs, a.Control, a.Limits = certs.BackupStores, control, limits
}

func corpusAPI(d viewtest.Deps) *backupsapi.API {
	routes := &routesapi.API{Settings: d.Settings, Lookup: d.Lookup, AppDir: d.Dir}
	a := &backupsapi.API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Notify: d.Notify, Now: d.Now, Agents: routes}
	withStores(a, routes, &traefikctl.Control{Lookup: d.Lookup, AppDir: d.Dir, Transport: dockerFake{d.Reach}},
		traefikctl.NewLimits(&auth.RateStore{ConfigDir: d.Dir, Now: d.Now}, d.Lookup))
	r := a.NewRunner(backupsapi.CleanGitEnviron)
	r.Resolver = d.Reach.Resolver
	a.Git = scripted{r, d.Dir}
	return a
}

func TestViewsMatchV1(t *testing.T) {
	viewtest.Run(t, filepath.Join("testdata", "views.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		all := corpusAPI(d).Handlers()
		for _, name := range []string{"api_git_backup_push", "api_git_backup_restore"} {
			all[name] = likeV1{all[name], t}
		}
		return all
	})
}

type likeV1 struct {
	gate.Handler
	t *testing.T
}

func (h likeV1) Decide(c *gate.Call) bool { return h.Handler.(gate.Decider).Decide(c) }

func (h likeV1) Serve(c *gate.Call) gate.Reply {
	r := h.Handler.Serve(c)
	var body map[string]any
	if json.Unmarshal(r.Body, &body) != nil || body["skipped"] == nil {
		return r
	}
	left, _ := body["skipped"].([]any)
	lines := strings.Split(body["warning"].(string), "\n")
	last := lines[len(lines)-1]
	if !strings.HasPrefix(last, "Not pushed: ") && !strings.Contains(last, "because Traefik Manager does not use them") {
		return r
	}
	for _, name := range left {
		if !strings.Contains(last, name.(string)) {
			h.t.Errorf("%s: %v is not named in %q", c.Path(), name, last)
		}
	}
	if len(left) == 0 {
		h.t.Errorf("%s: an empty list", c.Path())
	}
	delete(body, "skipped")
	if delete(body, "warning"); len(lines) > 1 {
		body["warning"] = strings.Join(lines[:len(lines)-1], "\n")
	}
	return gate.JSONReply(r.Status, body)
}
