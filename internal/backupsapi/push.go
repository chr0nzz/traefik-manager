package backupsapi

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	agentTimeout    = 15 * time.Second
	pushTimeout     = 6 * time.Minute
	maxPushed       = 16 << 20
	defaultTemplate = "traefik-manager: {action} at {timestamp}"
)

type refusal struct{ spec *i18n.Spec }

func (r *refusal) Error() string { return i18n.Render(r.spec, i18n.Null) }

func refuse(id string, params ...i18n.Param) error { return &refusal{spec(id, params...)} }

func explain(err error) any {
	var r *refusal
	if errors.As(err, &r) {
		return r.spec
	}
	var f *gitbackup.Failure
	if !errors.As(err, &f) {
		return err.Error()
	}
	detail := any(f.Detail)
	switch f.Reason {
	case gitbackup.BadScheme:
		detail = spec("Unsupported git repository URL scheme")
	case gitbackup.BadAddress:
		detail = spec("Target address not allowed")
	}
	id := "Push failed: %(error)s"
	switch f.Step {
	case gitbackup.StepInit:
		id = "Repo init failed: %(error)s"
	case gitbackup.StepCommit:
		id = "Commit failed: %(error)s"
	}
	return spec(id, param("error", detail))
}

func shown(c *gate.Call, why any) string {
	if s, ok := why.(*i18n.Spec); ok {
		return tr(c, s)
	}
	return settings.PyStr(why)
}

func (a *API) NewRunner(environ func() []string) *gitbackup.Runner {
	return &gitbackup.Runner{BackupDir: a.backupDir(), Author: gitbackup.Host, Environ: environ, Info: a.Settings.Info, Warn: a.Settings.Warn}
}

func (a *API) log(to *log.Logger, format string, args ...any) {
	if to != nil {
		to.Printf(format, args...)
	}
}

func remoteOf(s yamlrt.Map) gitbackup.Remote {
	return gitbackup.Remote{URL: text(s, "git_backup_repo"), Branch: gitbackup.SafeBranch(settings.PyStr(value(s, "git_backup_branch"))),
		Username: text(s, "git_backup_username"), Token: text(s, "git_backup_token")}
}

func (a *API) message(s yamlrt.Map, job gitbackup.Job) string {
	if job.Message != "" {
		return job.Message
	}
	tmpl, _ := value(s, "git_backup_commit_message").(string)
	if tmpl == "" {
		tmpl = defaultTemplate
	}
	tmpl = strings.ReplaceAll(tmpl, "{action}", job.Action)
	return strings.ReplaceAll(tmpl, "{timestamp}", a.now().Local().Format(modifiedLayout))
}

func autoPush(s yamlrt.Map) bool {
	return settings.Truthy(value(s, "git_backup_enabled")) && settings.Truthy(value(s, "git_backup_auto_push")) && text(s, "git_backup_repo") != ""
}

func (a *API) AutoPush(action string) {
	if s, ok := a.readable(); ok && autoPush(s) {
		a.pushHost(gitbackup.Job{Action: action})
	}
}

func (a *API) AutoPushAgent(id, action string) {
	s, ok := a.readable()
	if !ok || !autoPush(s) || a.Agents == nil {
		return
	}
	if info, ok := a.Agents.AgentInfo(id); ok && info != nil && info.GitHost {
		a.pushAgent(id, gitbackup.Job{Action: action})
	}
}

func (a *API) WaitForPushes(ctx context.Context) bool { return a.pushes.Wait(ctx) }

func (a *API) pushHost(job gitbackup.Job) *gitbackup.Ticket {
	return a.pushes.Push(gitbackup.HostRepo, job, func(job gitbackup.Job) gitbackup.Outcome {
		ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
		defer cancel()
		out, msg := a.runHost(ctx, job)
		if out.Err == nil && out.Changed {
			a.log(a.Settings.Info, "Git backup: %s", msg)
		}
		if !job.Manual {
			switch {
			case out.Err != nil:
				why := explain(out.Err)
				a.log(a.Settings.Warn, "Git backup failed: %s", plain(why))
				a.note("error", spec("Git backup failed (%(action)s): %(error)s", param("action", job.Action), param("error", why)))
			case out.Changed:
				a.note("success", spec("Git backup pushed (%(action)s)", param("action", job.Action)))
			}
		}
		return out
	})
}

func plain(why any) string {
	if s, ok := why.(*i18n.Spec); ok {
		return i18n.Render(s, i18n.Null)
	}
	return settings.PyStr(why)
}

func (a *API) runHost(ctx context.Context, job gitbackup.Job) (gitbackup.Outcome, string) {
	s, ok := a.readable()
	if !ok {
		return gitbackup.Outcome{Err: errors.New(i18n.SettingsFile() + " cannot be read")}, ""
	}
	rem := remoteOf(s)
	if rem.URL == "" {
		return gitbackup.Outcome{Err: refuse("No repository configured")}, ""
	}
	msg := a.message(s, job)
	var left leftFiles
	out := a.Git.Push(ctx, gitbackup.HostRepo, rem, gitbackup.Change{Message: msg, Files: func(context.Context) (set gitbackup.FileSet, err error) {
		set, left, err = a.hostFiles()
		set.Left = left.byGit
		return set, err
	}})
	out.Note = left
	return out, msg
}

type private int

const (
	notPrivate private = iota
	ownState
	certStore
)

func (p private) spec(name string) *i18n.Spec {
	if p == ownState {
		return spec("%(file)s holds Traefik Manager's own settings, not Traefik config", param("file", name))
	}
	return spec("%(file)s is a certificate store", param("file", name))
}

func (a *API) privateFiles(p *place) func(path string) private {
	stores, names, env := map[string]bool{}, map[string]bool{}, a.pathEnv()
	if acme, ok := a.acmePaths(p.settings); ok {
		for _, s := range acme {
			stores[pypath.Realpath(s)] = true
			names[configpaths.Basename(s)] = true
		}
	}
	return func(path string) private {
		switch {
		case env.IsOwnState(path):
			return ownState
		case names[configpaths.Basename(path)] || stores[pypath.Realpath(path)]:
			return certStore
		}
		return notPrivate
	}
}

func (a *API) hostFiles() (set gitbackup.FileSet, left leftFiles, err error) {
	p, ok := a.place()
	if !ok {
		return set, left, errors.New("the config files cannot be listed")
	}
	hidden := a.privateFiles(p)
	add := func(src, dest string) error {
		name := configpaths.Basename(src)
		if why := hidden(src); why != notPrivate {
			if _, err := os.Lstat(src); err == nil {
				left.add(name, why.spec(name))
			}
			a.log(a.Settings.Warn, "Not pushing %s: it %s", name, strings.TrimPrefix(i18n.Render(why.spec(name), i18n.Null), name+" "))
			return nil
		}
		st, err := os.Stat(src)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		data, err := fileio.ReadRegular(src, maxPushed)
		if err != nil {
			return &gitbackup.Failure{Step: gitbackup.StepCommit, Detail: name + ": " + reason(err)}
		}
		exec := st.Mode()&0o100 != 0
		set.Files = append(set.Files, gitbackup.File{Path: dest, Data: data, Exec: &exec})
		return nil
	}
	for _, path := range p.list.Paths {
		if err := add(path, gitbackup.DynamicDir+"/"+p.keys[path]); err != nil {
			return set, left, err
		}
	}
	if p.static != "" {
		if err := add(p.static, gitbackup.StaticDir+"/"+configpaths.Basename(p.static)); err != nil {
			return set, left, err
		}
	}
	return set, left, nil
}

func reason(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

func agentURL(info *routesapi.AgentInfo) bool { return reach.Usable(info.URL + "/api/configs") }

func (a *API) agentGet(ctx context.Context, info *routesapi.AgentInfo, path string) (*reach.Response, error) {
	return a.Reach.Send(ctx, &reach.Request{Method: "GET", URL: info.URL + path, Header: map[string]string{"X-Api-Key": settings.PyStrip(info.APIKey)},
		Timeout: agentTimeout, Open: true, Strong: info.Strong})
}

func redirected(r *reach.Response) bool { return r.Status >= 300 && r.Status < 400 }

func configName(name string) bool {
	low := strings.ToLower(name)
	return strings.HasSuffix(low, ".yml") || strings.HasSuffix(low, ".yaml") || strings.HasSuffix(low, ".toml")
}

func (a *API) agentFiles(ctx context.Context, info *routesapi.AgentInfo) (set gitbackup.FileSet, left leftFiles, err error) {
	unread := func(why string) error {
		return refuse("Could not read agent configs: %(error)s", param("error", why))
	}
	resp, err := a.agentGet(ctx, info, "/api/configs")
	if err != nil {
		return set, left, unread(reach.FailureText(err, info.URL, i18n.Null))
	}
	if redirected(resp) {
		return set, left, unread(i18n.Render(spec("The agent URL answers with a redirect (HTTP %(status)s). Set it to the final URL, for example https:// instead of http://",
			param("status", int64(resp.Status))), i18n.Null))
	}
	if msg := reach.HTTPError(resp); msg != "" {
		return set, left, unread(msg)
	}
	var body struct {
		Files []struct{ Name, Content *string } `json:"files"`
	}
	if err := json.Unmarshal(resp.Body, &body); err != nil {
		msg := flaskjson.PyJSONError(resp.Body)
		if msg == "" {
			msg = "the answer is not a list of files"
		}
		return set, left, unread(msg)
	}
	for _, f := range body.Files {
		if f.Name == nil {
			continue
		}
		name := configpaths.Basename(settings.PyStrip(*f.Name))
		if name == "" {
			continue
		}
		if !configName(name) {
			a.log(a.Settings.Warn, "Not pushing %s from the agent: it is not a .yml, .yaml or .toml file", settings.PyRepr(name))
			left.add(name, spec("%(file)s is not a .yml, .yaml or .toml file", param("file", name)))
			continue
		}
		dest := gitbackup.DynamicDir + "/" + name
		if f.Content == nil {
			set.Keep = append(set.Keep, dest)
			left.add(name, spec("%(file)s could not be read by the agent, the backup keeps its last version", param("file", name)))
			continue
		}
		set.Files = append(set.Files, gitbackup.File{Path: dest, Data: []byte(*f.Content)})
	}
	for _, f := range agentcfg.UnreadableFiles(resp.Body) {
		set.Keep = append(set.Keep, gitbackup.DynamicDir+"/"+f.Name)
		left = append(left, leftOut{f.Name, named(f)})
	}
	static, err := a.agentGet(ctx, info, "/api/static")
	if err != nil || static.Status != 200 {
		return set, left, nil
	}
	var st struct{ Content string }
	if json.Unmarshal(static.Body, &st) != nil || st.Content == "" {
		return set, left, nil
	}
	name := configpaths.Basename(info.StaticPath)
	if name == "" {
		name = "traefik.yml"
	}
	if !configName(name) {
		return set, left, nil
	}
	set.Files = append(set.Files, gitbackup.File{Path: gitbackup.StaticDir + "/" + name, Data: []byte(st.Content)})
	return set, left, nil
}

func (a *API) pushAgent(id string, job gitbackup.Job) *gitbackup.Ticket {
	return a.pushes.Push(gitbackup.AgentRepo(id), job, func(job gitbackup.Job) gitbackup.Outcome {
		ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
		defer cancel()
		info, ok := a.Agents.AgentInfo(id)
		if !ok || info == nil {
			return gitbackup.Outcome{Err: refuse("Agent not found")}
		}
		out, msg := a.runAgent(ctx, info, job)
		if out.Err == nil && out.Changed {
			a.log(a.Settings.Info, "Git backup (%s): %s", info.Name, msg)
		}
		if !job.Manual {
			switch {
			case out.Err != nil:
				why := explain(out.Err)
				a.log(a.Settings.Warn, "Agent git backup failed: %s", plain(why))
				a.note("error", spec("Git backup failed (%(agent)s): %(error)s", param("agent", info.Name), param("error", why)))
			case out.Changed:
				a.note("success", spec("Git backup pushed (%(agent)s: %(action)s)", param("agent", info.Name), param("action", job.Action)))
			}
		}
		return out
	})
}

func (a *API) runAgent(ctx context.Context, info *routesapi.AgentInfo, job gitbackup.Job) (gitbackup.Outcome, string) {
	stop := func(err error) (gitbackup.Outcome, string) { return gitbackup.Outcome{Err: err}, "" }
	s, ok := a.readable()
	if !ok {
		return stop(errors.New(i18n.SettingsFile() + " cannot be read"))
	}
	rem := remoteOf(s)
	if rem.URL == "" {
		return stop(refuse("No repository configured on the Host"))
	}
	if !gitbackup.ValidURL(rem.URL) {
		return stop(refuse("Unsupported git repository URL scheme"))
	}
	host := rem.Branch
	rem.Branch = branchOf(info)
	if rem.Branch == host {
		return stop(refuse(`Agent branch "%(branch)s" must differ from the Host branch`, param("branch", host)))
	}
	repo := gitbackup.AgentRepo(info.ID)
	if !a.Git.Allowed(ctx, repo, rem.URL) {
		return stop(&gitbackup.Failure{Step: gitbackup.StepInit, Reason: gitbackup.BadAddress})
	}
	if !agentURL(info) {
		return stop(refuse("Could not read agent configs: %(error)s", param("error", "the agent URL cannot be used")))
	}
	set, left, err := a.agentFiles(ctx, info)
	if err != nil {
		return stop(err)
	}
	set.Left = left.byGit
	msg := a.message(s, job)
	out := a.Git.Push(ctx, repo, rem, gitbackup.Change{Message: msg, Files: func(context.Context) (gitbackup.FileSet, error) { return set, nil }})
	out.Note = left
	return out, msg
}
