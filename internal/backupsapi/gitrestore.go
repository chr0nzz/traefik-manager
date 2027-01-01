package backupsapi

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
)

const gitRestorePrefix = "/api/backup/git/restore/"

func (a *API) gitRestore(c *gate.Call) (serve, bool) {
	sha, ok := strings.CutPrefix(c.Path(), gitRestorePrefix)
	if !ok || sha == "" || strings.Contains(sha, "/") {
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
	if wanted && info == nil {
		return noAgent(c), true
	}
	if !a.Git.Exists(repoOf(info)) {
		return fixed(failure(400, c.T().Gettext("Git repo not initialized"))), true
	}
	scope := "config:local"
	if info != nil {
		scope = "config:agent:" + info.ID
	}
	if !a.editLock(c, scope) {
		return nil, false
	}
	if info != nil {
		return func() gate.Reply { return a.restoreAgent(c, info, sha) }, true
	}
	p, ok := a.place()
	if !ok {
		return nil, false
	}
	return func() gate.Reply { return a.restoreHost(c, p, sha) }, true
}

func short(sha string) string { return sha[:min(8, len(sha))] }

func (a *API) restoreFailed(c *gate.Call, status int, why any) gate.Reply {
	c.Error().Print("Git restore error")
	a.note("error", spec("Git restore failed: %(error)s", param("error", why)))
	return failure(status, shown(c, why))
}

func (a *API) unreadCommit(c *gate.Call, err error) gate.Reply {
	if errors.Is(err, gitbackup.ErrNoCommit) {
		return failure(404, c.T().Gettext("Commit not found"))
	}
	return a.restoreFailed(c, 500, explain(err))
}

func stopped(name string, err error) *i18n.Spec {
	return spec("Restore stopped at %(file)s: %(detail)s. A backup was taken before the restore", param("file", name), param("detail", reason(err)))
}

type restoreWrite struct {
	name, path, from string
	data             []byte
}

func (a *API) hostWrites(p *place, files map[string][]byte) (writes []restoreWrite) {
	private, bases := a.privateFiles(p), map[string]int{}
	for _, path := range p.list.Paths {
		bases[configpaths.Basename(path)]++
	}
	add := func(path string, candidates ...string) {
		if private(path) != notPrivate || notConfig(path, pypath.Realpath(path)) {
			return
		}
		name := configpaths.Basename(path)
		for _, from := range candidates {
			if data := files[from]; len(bytes.TrimSpace(data)) > 0 {
				writes = append(writes, restoreWrite{name, path, from, data})
				return
			}
		}
	}
	seen := map[string]bool{}
	for _, path := range p.list.Paths {
		if seen[path] {
			continue
		}
		seen[path] = true
		key, base := p.keys[path], configpaths.Basename(path)
		if key == base && bases[base] == 1 {
			add(path, gitbackup.DynamicDir+"/"+key, base)
		} else {
			add(path, gitbackup.DynamicDir+"/"+key)
		}
	}
	if p.static != "" {
		base := configpaths.Basename(p.static)
		add(p.static, gitbackup.StaticDir+"/"+base, base)
	}
	return writes
}

func inBackup(path string) string {
	_, name, _ := strings.Cut(path, "/")
	return name
}

func notWritten(files map[string][]byte, writes []restoreWrite) (out []string) {
	used := map[string]bool{}
	for _, w := range writes {
		used[w.from] = true
	}
	for path := range files {
		if gitbackup.SafePath(path) && !used[path] {
			out = append(out, inBackup(path))
		}
	}
	return out
}

func writableTarget(path string) error {
	_, exists, usable := regular(path)
	if usable && (exists && can(path, writeOK) || can(filepath.Dir(pypath.Realpath(path)), writeOK|execOK)) {
		return nil
	}
	return &os.PathError{Op: "open", Path: path, Err: os.ErrPermission}
}

func (a *API) restoreHost(c *gate.Call, p *place, sha string) gate.Reply {
	names := map[string]bool{}
	for _, path := range p.list.Paths {
		names[gitbackup.DynamicDir+"/"+p.keys[path]] = true
		names[configpaths.Basename(path)] = true
	}
	if p.static != "" {
		names[gitbackup.StaticDir+"/"+configpaths.Basename(p.static)] = true
		names[configpaths.Basename(p.static)] = true
	}
	var skipped []string
	files, err := a.Git.Read(c.Request().Context(), gitbackup.HostRepo, sha, func(path string) bool {
		if !names[path] && gitbackup.SafePath(path) && configName(path) {
			skipped = append(skipped, inBackup(path))
		}
		return names[path]
	})
	if err != nil {
		return a.unreadCommit(c, err)
	}
	writes := a.hostWrites(p, files)
	if len(writes) == 0 {
		return failure(404, tr(c, spec("The commit holds none of the config files used here, nothing was restored")))
	}
	unsaved := func(name string, err error) gate.Reply {
		return a.restoreFailed(c, 500, spec("Backup failed, nothing was restored: %(detail)s", param("detail", name+": "+reason(err))))
	}
	for _, w := range writes {
		if err := writableTarget(w.path); err != nil {
			return a.restoreFailed(c, 500, spec("%(file)s cannot be written, nothing was restored", param("file", w.name)))
		}
	}
	targets := append([]string{}, p.list.Paths...)
	if p.static != "" {
		targets = append(targets, p.static)
	}
	for _, path := range targets {
		if _, err := a.backup(c, p, path); err != nil {
			return unsaved(configpaths.Basename(path), err)
		}
	}
	body := map[string]any{"ok": true}
	was := hostTexts(p.list.Paths)
	live, hosts := a.keptWay(c, "")
	private := a.privateFiles(p)
	for _, w := range writes {
		if err := fileio.WriteThroughIf(w.path, w.data, func(real string) bool { return private(real) != notPrivate || notConfig(w.path, real) }, c.Info()); err != nil {
			return a.restoreFailed(c, 500, stopped(w.name, err))
		}
	}
	a.note("warning", spec("Restored from git commit %(sha)s", param("sha", short(sha))))
	for _, w := range writes {
		if problem := unusable(w.path, w.data); problem != nil {
			c.Warn().Printf("The restored %s cannot be used by Traefik: %s", w.name, i18n.Render(problem, i18n.Null))
			a.note("warning", problem)
			addWarning(body, tr(c, problem))
		}
	}
	for _, note := range routes.WayAfterRestore(c.Request().Context(), c.T(), was, hostTexts(p.list.Paths), live, hosts) {
		addWarning(body, note)
	}
	if left := nameList(append(skipped, notWritten(files, writes)...)); len(left) > 0 {
		body["skipped"] = left
		notice := spec("These files were not restored from git commit %(sha)s, because Traefik Manager does not use them or they are empty: %(files)s",
			param("sha", short(sha)), param("files", joined(left)))
		addWarning(body, tr(c, notice))
	}
	return answer(200, body)
}

func hostTexts(paths []string) (out [][2]string) {
	for _, path := range paths {
		if raw, err := fileio.ReadRegular(path, maxParsed); err == nil {
			out = append(out, [2]string{path, string(raw)})
		}
	}
	return out
}

func agentFile(path string) (string, bool) {
	name, ok := strings.CutPrefix(path, gitbackup.DynamicDir+"/")
	return name, ok && !strings.Contains(name, "/") && gitbackup.SafePath(path) && !strings.HasSuffix(strings.ToLower(name), ".json")
}

func agentWrites(files map[string][]byte, now agentcfg.Listing) (writes []routes.AgentWrite, skipped []string, problem *i18n.Spec) {
	current := map[string]*string{}
	for i := range now.Files {
		current[now.Files[i][0]] = &now.Files[i][1]
	}
	for path, data := range files {
		name, _ := agentFile(path)
		base := current[name]
		if len(bytes.TrimSpace(data)) == 0 || (base == nil && len(current) > 0) {
			skipped = append(skipped, name)
			continue
		}
		if !utf8.Valid(data) {
			return nil, nil, spec("%(file)s is not valid UTF-8, nothing was changed", param("file", name))
		}
		writes = append(writes, routes.AgentWrite{Name: name, Content: string(data), Base: base})
	}
	if len(writes) > 1 && len(current) == 0 && !now.Gone && (now.Single || !now.Known) {
		return nil, nil, spec("The agent has no config file now and may only keep one, but the commit holds several. Nothing was restored")
	}
	slices.SortFunc(writes, func(x, y routes.AgentWrite) int { return strings.Compare(x.Name, y.Name) })
	return writes, skipped, nil
}

func (a *API) restoreAgent(c *gate.Call, info *routesapi.AgentInfo, sha string) gate.Reply {
	files, err := a.Git.Read(c.Request().Context(), gitbackup.AgentRepo(info.ID), sha, func(path string) bool {
		_, ok := agentFile(path)
		return ok
	})
	if err != nil {
		return a.unreadCommit(c, err)
	}
	if len(files) == 0 {
		return failure(404, c.T().Gettext("The commit holds no config files for this agent"))
	}
	if !agentURL(info) {
		return a.restoreFailed(c, 500, spec("Could not read agent configs: %(error)s", param("error", "the agent URL cannot be used")))
	}
	client := agentcfg.Client{Reach: a.Reach, Agent: &agentcfg.Agent{ID: info.ID, Name: info.Name, URL: info.URL, APIKey: info.APIKey, Strong: info.Strong}}
	live, hosts := a.keptWay(c, info.ID)
	now, ok := client.List(c.Request().Context(), routes.NewBudget())
	if !ok && now.Gone {
		now.Single, now.Known = true, true
		now.Gone = client.RefusesOtherFiles(c.Request().Context())
		ok = true
	}
	if !ok {
		return a.restoreFailed(c, 500, spec("Could not read agent configs: %(error)s", param("error", "the agent did not answer with its files")))
	}
	writes, skipped, problem := agentWrites(files, now)
	if problem != nil {
		return a.restoreFailed(c, 409, problem)
	}
	if len(writes) == 0 {
		return failure(404, tr(c, spec("The commit holds none of the config files this agent has, nothing was restored")))
	}
	ctx := context.WithoutCancel(c.Request().Context())
	restored := 0
	for i, w := range writes {
		err := error(nil)
		if i > 0 && !now.Gone && !client.Unchanged(ctx, routes.NewBudget(), writes[i:i+1]) {
			err = errors.New("the file changed or could not be read again")
		}
		if err == nil {
			err = client.Write(ctx, w, i18n.Null)
		}
		if err == nil {
			restored++
			continue
		}
		if other := (*agentcfg.OtherFileError)(nil); now.Gone && errors.As(err, &other) {
			skipped = append(skipped, w.Name)
			continue
		}
		if restored == 0 {
			return a.restoreFailed(c, 500, reason(err))
		}
		return a.restoreFailed(c, 500, stopped(w.Name, err))
	}
	if restored == 0 {
		return failure(404, tr(c, spec("The commit holds none of the config files this agent has, nothing was restored")))
	}
	many := "Restored %(agent)s from git commit %(sha)s (%(num)d files)"
	a.note("warning", &i18n.Spec{ID: "Restored %(agent)s from git commit %(sha)s (%(num)d file)", Plural: &many, N: int64(restored),
		Params: []i18n.Param{param("agent", info.Name), param("sha", short(sha))}})
	body := map[string]any{"ok": true}
	if after, ok := client.List(ctx, routes.NewBudget()); ok {
		for _, note := range routes.WayAfterRestore(ctx, c.T(), now.Files, after.Files, live, hosts) {
			addWarning(body, note)
		}
	}
	if len(skipped) > 0 {
		list := nameList(skipped)
		notice := spec("These files were not restored from git commit %(sha)s, because the agent does not have them or they are empty: %(files)s", param("sha", short(sha)), param("files", joined(list)))
		body["skipped"] = list
		addWarning(body, tr(c, notice))
		a.note("warning", notice)
	}
	return answer(200, body)
}
