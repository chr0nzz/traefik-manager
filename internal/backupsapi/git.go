package backupsapi

import (
	"errors"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/secreturl"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	diffPrefix = "/api/backup/git/commit/"
	diffSuffix = "/diff"
)

func (a *API) agent(c *gate.Call) (info *routesapi.AgentInfo, wanted, ok bool) {
	id := query(c, "agent_id")
	if id == "" {
		return nil, false, true
	}
	if info, ok = a.Agents.AgentInfo(id); !ok {
		if r := a.Agents.AgentProblem(c, id); r != nil {
			c.RefuseWith(*r)
		}
	}
	return info, true, ok
}

func repoOf(info *routesapi.AgentInfo) string {
	if info == nil {
		return gitbackup.HostRepo
	}
	return gitbackup.AgentRepo(info.ID)
}

func branchOf(info *routesapi.AgentInfo) string {
	return gitbackup.AgentBranch(info.GitBranch, info.Name, info.ID)
}

func noAgent(c *gate.Call) serve { return fixed(failure(404, c.T().Gettext("Agent not found"))) }

func (a *API) gitStatus(c *gate.Call) (serve, bool) {
	s, ok := a.readable()
	if !ok {
		return nil, false
	}
	info, wanted, ok := a.agent(c)
	if !ok {
		return nil, false
	}
	if wanted && info == nil {
		return noAgent(c), true
	}
	return func() gate.Reply {
		out := map[string]any{"enabled": settings.Truthy(value(s, "git_backup_enabled")), "configured": text(s, "git_backup_repo") != "",
			"last_sha": nil, "last_push": nil}
		if info != nil {
			out["branch"] = branchOf(info)
		}
		if out["configured"] == true {
			if last, ok := a.Git.Last(c.Request().Context(), repoOf(info)); ok {
				out["last_sha"], out["last_push"] = last.SHA[:8], last.Time
			}
		}
		return answer(200, out)
	}, true
}

func (a *API) gitCommits(c *gate.Call) (serve, bool) {
	if _, ok := a.readable(); !ok {
		return nil, false
	}
	info, wanted, ok := a.agent(c)
	if !ok {
		return nil, false
	}
	return func() gate.Reply {
		out := []any{}
		if !wanted || info != nil {
			for _, k := range a.Git.Commits(c.Request().Context(), repoOf(info)) {
				out = append(out, map[string]any{"sha": k.SHA, "sha_short": k.SHA[:8], "timestamp": k.Time, "message": k.Subject})
			}
		}
		return answer(200, out)
	}, true
}

func (a *API) gitDiff(c *gate.Call) (serve, bool) {
	sha, ok := strings.CutPrefix(c.Path(), diffPrefix)
	sha, tail := strings.CutSuffix(sha, diffSuffix)
	if !ok || !tail || sha == "" || strings.Contains(sha, "/") {
		return fixed(gate.NotFound()), true
	}
	if _, ok := a.readable(); !ok {
		return nil, false
	}
	if !gitbackup.ValidSHA(sha) {
		return fixed(gate.HTMLError(400, "Bad Request", badRequest[len("400 Bad Request: "):])), true
	}
	info, wanted, ok := a.agent(c)
	if !ok {
		return nil, false
	}
	return func() gate.Reply {
		var d gitbackup.Diff
		if !wanted || info != nil {
			d = a.Git.Diff(c.Request().Context(), repoOf(info), sha)
		}
		files := []any{}
		for _, f := range d.Files {
			files = append(files, map[string]any{"filename": f.Name, "status": f.Status, "old": f.Old, "new": f.New})
		}
		out := map[string]any{"stat": d.Stat, "files": files}
		if d.Cut {
			out["truncated"] = true
		}
		return answer(200, out)
	}, true
}

func (a *API) gitReset(c *gate.Call) (serve, bool) {
	if _, ok := a.readable(); !ok {
		return nil, false
	}
	info, wanted, ok := a.agent(c)
	if !ok {
		return nil, false
	}
	if wanted && info == nil {
		return noAgent(c), true
	}
	return func() gate.Reply {
		if err := a.Git.Reset(c.Request().Context(), repoOf(info)); err != nil {
			c.Error().Print("Git repo reset error")
			return failure(500, err.Error())
		}
		c.Info().Print("Git repo directory reset by user")
		a.note("warning", spec("Git repository reset - re-initialize by pushing again"))
		return answer(200, map[string]any{"ok": true})
	}, true
}

func jsonBody(c *gate.Call) (yamlrt.Map, serve, bool) {
	b, ok := flaskjson.Read(c)
	if !ok {
		return nil, nil, false
	}
	v := flaskjson.Silent(b)
	if !settings.Truthy(v) {
		return yamlrt.Map{}, nil, true
	}
	m, isMap := v.(yamlrt.Map)
	if !isMap {
		return nil, nil, c.RefuseObject()
	}
	return m, nil, true
}

func (a *API) gitTest(c *gate.Call) (serve, bool) {
	s, ok := a.readable()
	if !ok {
		return nil, false
	}
	body, refused, ok := jsonBody(c)
	if !ok || refused != nil {
		return refused, ok
	}
	sent := map[string]string{}
	for _, k := range []string{"repo_url", "username", "token"} {
		v := value(body, k)
		if !settings.Truthy(v) {
			continue
		}
		str, isText := v.(string)
		if !isText {
			return nil, c.RefuseField(k)
		}
		sent[k] = str
	}
	bad := func(msg string) (serve, bool) {
		return fixed(answer(400, map[string]any{"ok": false, "error": msg})), true
	}
	stored := text(s, "git_backup_repo")
	rem := gitbackup.Remote{URL: stored, Username: text(s, "git_backup_username"), Token: settings.PyStrip(sent["token"])}
	if sent["repo_url"] != "" {
		rem.URL = settings.PyStrip(sent["repo_url"])
	}
	if sent["username"] != "" {
		rem.Username = settings.PyStrip(sent["username"])
	}
	if strings.Contains(rem.URL, "***") {
		kept, isBad := secreturl.Kept(rem.URL, stored, secreturl.MaskCredentials(stored))
		if isBad {
			return bad(c.T().Gettext("Type the full URL, or leave the masked one unchanged"))
		}
		rem.URL = kept
	}
	if rem.Token == "" && gitbackup.SameRemote(rem.URL, stored) {
		rem.Token = text(s, "git_backup_token")
	}
	if rem.URL == "" {
		return bad(c.T().Gettext("No repository URL configured"))
	}
	return func() gate.Reply {
		err := a.Git.Test(c.Request().Context(), rem)
		if err == nil {
			return answer(200, map[string]any{"ok": true})
		}
		msg := ""
		var f *gitbackup.Failure
		if errors.As(err, &f) {
			switch f.Reason {
			case gitbackup.BadScheme:
				msg = c.T().Gettext("Unsupported URL - use https://, http://, ssh:// or git://")
			case gitbackup.BadAddress:
				msg = c.T().Gettext("Target address not allowed")
			case "":
				msg = f.Detail
			}
		}
		if msg == "" {
			msg = c.T().Gettext("Could not reach repository")
		}
		return answer(400, map[string]any{"ok": false, "error": msg})
	}, true
}

func (a *API) gitPush(c *gate.Call) (serve, bool) {
	if _, ok := a.readable(); !ok {
		return nil, false
	}
	info, wanted, ok := a.agent(c)
	if !ok {
		return nil, false
	}
	if wanted && info == nil {
		return noAgent(c), true
	}
	if _, ok := a.place(); !ok {
		return nil, false
	}
	if info != nil && !agentURL(info) {
		return fixed(answer(400, map[string]any{"ok": false, "error": c.T().Gettext("Invalid URL")})), true
	}
	body, refused, ok := jsonBody(c)
	if !ok || refused != nil {
		return refused, ok
	}
	message := ""
	if v, has := body.Get("message"); has {
		message = settings.PyStrip(settings.PyStr(v))
	}
	job := gitbackup.Job{Action: "manual", Message: message, Manual: true}
	return func() gate.Reply {
		var out gitbackup.Outcome
		if info == nil {
			out = a.pushHost(job).Wait(c.Request().Context())
		} else {
			out = a.pushAgent(info.ID, job).Wait(c.Request().Context())
		}
		if errors.Is(out.Err, gitbackup.ErrStopped) {
			return answer(400, map[string]any{"ok": false, "error": out.Err.Error()})
		}
		if out.Err != nil {
			why := explain(out.Err)
			a.note("error", spec("Git push failed: %(error)s", param("error", why)))
			return answer(400, map[string]any{"ok": false, "error": shown(c, why)})
		}
		if info != nil {
			a.note("success", spec("Git backup pushed (%(agent)s)", param("agent", info.Name)))
		} else {
			a.note("success", spec("Git backup pushed"))
		}
		body := map[string]any{"ok": true}
		left, _ := out.Note.(leftFiles)
		left.tell(c, body)
		return answer(200, body)
	}, true
}
