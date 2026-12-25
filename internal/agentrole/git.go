package agentrole

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
)

type gitArea interface {
	status(http.ResponseWriter, *call)
	push(http.ResponseWriter, *call)
	test(http.ResponseWriter, *call)
	commits(http.ResponseWriter, *call)
	diff(http.ResponseWriter, *call)
	restore(http.ResponseWriter, *call)
	reset(http.ResponseWriter, *call)

	changed(action string)
}

type git struct {
	*App
	repo   *gitbackup.Runner
	pushes gitbackup.Worker
}

const (
	pushTime     = 6 * time.Minute
	stampLayout  = "2006-01-02 15:04:05"
	noRepository = "no repository configured"
)

var errNotConfig = errors.New("it is not a .yml, .yaml or .toml file")

func newGit(a *App) gitArea {
	dir := a.cfg.BackupDir
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return &git{App: a, repo: &gitbackup.Runner{BackupDir: dir, Author: gitbackup.Agent, Environ: a.cfg.Environ, Warn: a.log}}
}

func gitName(name string) bool {
	name = strings.ToLower(name)
	return yamlFile(name) || strings.HasSuffix(name, ".toml")
}

func (s *git) remote() gitbackup.Remote {
	return gitbackup.Remote{URL: s.cfg.GitBackupRepo, Branch: s.cfg.GitBackupBranch, ExactBranch: true,
		Username: s.cfg.GitBackupUsername, Token: s.cfg.GitBackupToken}
}

func (s *git) status(w http.ResponseWriter, c *call) {
	out := map[string]any{"enabled": s.cfg.GitBackupEnabled, "configured": s.cfg.GitBackupRepo != "", "last_sha": nil, "last_push": nil}
	if last, ok := s.repo.Last(c.Context(), gitbackup.HostRepo); ok {
		out["last_sha"], out["last_push"] = last.SHA[:8], last.Time
	}
	reply(w, out)
}

func (s *git) private() func(path string) bool {
	paths, names := map[string]bool{}, map[string]bool{}
	for _, store := range s.stores() {
		paths[pypath.Realpath(store)] = true
		names[filepath.Base(store)] = true
	}
	return func(path string) bool {
		real := pypath.Realpath(path)
		return names[filepath.Base(path)] || paths[real] || s.ownFile(real)
	}
}

func (s *git) dynamicFiles() ([]string, error) {
	folder, err := s.configFolder()
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !folder {
		return []string{s.cfg.ConfigPath}, nil
	}
	entries, err := os.ReadDir(s.cfg.ConfigPath)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		path := filepath.Join(s.cfg.ConfigPath, e.Name())
		if !gitName(e.Name()) || e.IsDir() {
			continue
		}
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			continue
		}
		out = append(out, path)
	}
	return out, nil
}

func (s *git) toPush() (set gitbackup.FileSet, missed []any, err error) {
	s.files.Lock()
	defer s.files.Unlock()
	paths, err := s.dynamicFiles()
	if err != nil {
		return set, nil, &gitbackup.Failure{Step: gitbackup.StepCommit, Detail: "cannot read config dir: " + err.Error()}
	}
	private := s.private()
	add := func(path, dir string) {
		name := filepath.Base(path)
		if private(path) {
			return
		}
		err := error(errNotConfig)
		var data []byte
		if gitName(name) {
			data, err = s.readFile(path)
		}
		switch {
		case err == nil:
			set.Files = append(set.Files, gitbackup.File{Path: dir + "/" + name, Data: data})
		case !errors.Is(err, fs.ErrNotExist):
			set.Keep = append(set.Keep, dir+"/"+name)
			missed = append(missed, unreadable(name, err))
		}
	}
	for _, path := range paths {
		add(path, gitbackup.DynamicDir)
	}
	if s.cfg.StaticConfigPath != "" {
		add(s.cfg.StaticConfigPath, gitbackup.StaticDir)
	}
	return set, missed, nil
}

func (s *git) message(job gitbackup.Job) string {
	if job.Message != "" {
		return job.Message
	}
	return strings.NewReplacer("{action}", job.Action, "{timestamp}", time.Now().Format(stampLayout)).Replace(s.cfg.GitBackupCommitMsg)
}

func pushFailure(err error) string {
	var f *gitbackup.Failure
	if !errors.As(err, &f) {
		return "push failed: " + err.Error()
	}
	switch {
	case f.Reason == gitbackup.BadScheme:
		return "invalid repository URL scheme"
	case f.Reason == gitbackup.BadAddress:
		return "repo init failed: target address not allowed"
	case f.Step == gitbackup.StepInit:
		return "repo init failed: " + f.Error()
	case f.Step == gitbackup.StepCommit:
		return "commit failed: " + f.Error()
	}
	return "push failed: " + f.Error()
}

func (s *git) run(job gitbackup.Job) gitbackup.Outcome {
	ctx, cancel := context.WithTimeout(s.ctx, pushTime)
	defer cancel()
	msg := s.message(job)
	var missed []any
	out := s.repo.Push(ctx, gitbackup.HostRepo, s.remote(), gitbackup.Change{Message: msg, Files: func(context.Context) (set gitbackup.FileSet, err error) {
		set, missed, err = s.toPush()
		return set, err
	}})
	out.Note = missed
	for _, m := range missed {
		s.log.Printf("git: the backup keeps the last version of a file: %v", m.(map[string]any)["error"])
	}
	switch {
	case out.Err != nil && !job.Manual:
		s.failed("git", "auto-push failed: %s", pushFailure(out.Err))
	case out.Err == nil && out.Changed:
		s.log.Printf("git backup pushed: %s", msg)
	}
	return out
}

func (s *git) start(job gitbackup.Job) *gitbackup.Ticket {
	ticket := s.pushes.Push(gitbackup.HostRepo, job, s.run)
	s.background(func(ctx context.Context) { ticket.Wait(ctx) })
	return ticket
}

func (s *git) changed(action string) {
	if s.cfg.GitBackupEnabled && s.cfg.GitBackupAutoPush && s.cfg.GitBackupRepo != "" {
		s.start(gitbackup.Job{Action: action})
	}
}

func gitFailed(w http.ResponseWriter, status int, text string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": text})
}

func (s *git) push(w http.ResponseWriter, c *call) {
	var body struct {
		Message string `json:"message"`
	}
	readJSON(c, &body)
	if s.cfg.GitBackupRepo == "" {
		gitFailed(w, http.StatusInternalServerError, noRepository)
		return
	}
	done := s.start(gitbackup.Job{Action: "manual", Message: strings.TrimSpace(body.Message), Manual: true}).Wait(c.Context())
	if done.Err != nil {
		gitFailed(w, http.StatusInternalServerError, pushFailure(done.Err))
		return
	}
	out := map[string]any{"ok": true}
	if missed, _ := done.Note.([]any); len(missed) > 0 {
		out["unreadable"] = missed
	}
	reply(w, out)
}

func (s *git) test(w http.ResponseWriter, c *call) {
	var body struct {
		RepoURL  string `json:"repo_url"`
		Username string `json:"username"`
		Token    string `json:"token"`
	}
	readJSON(c, &body)
	rem := s.remote()
	if body.RepoURL != "" {
		rem.URL = body.RepoURL
	}
	if body.Username != "" {
		rem.Username = body.Username
	}
	if body.Token != "" || !gitbackup.SameRemote(rem.URL, s.cfg.GitBackupRepo) {
		rem.Token = body.Token
	}
	if rem.URL == "" {
		fail(w, http.StatusBadRequest, "git_no_repo", nil, "no repository URL configured")
		return
	}
	err := s.repo.Test(c.Context(), rem)
	var f *gitbackup.Failure
	switch {
	case err == nil:
		reply(w, map[string]any{"ok": true})
	case errors.As(err, &f) && f.Reason == gitbackup.BadScheme:
		fail(w, http.StatusBadRequest, "git_bad_scheme", nil, "invalid repository URL scheme")
	case errors.As(err, &f) && f.Reason == gitbackup.BadAddress:
		fail(w, http.StatusBadRequest, "target_not_allowed", nil, "target address not allowed")
	default:
		gitFailed(w, http.StatusBadRequest, err.Error())
	}
}

func (s *git) commits(w http.ResponseWriter, c *call) {
	list := []any{}
	for _, k := range s.repo.Commits(c.Context(), gitbackup.HostRepo) {
		list = append(list, map[string]any{"sha": k.SHA, "sha_short": k.SHA[:8], "timestamp": k.Time, "message": k.Subject})
	}
	reply(w, list)
}

func badCommit(w http.ResponseWriter) {
	fail(w, http.StatusBadRequest, "invalid_sha", nil, "invalid sha")
}

func (s *git) diff(w http.ResponseWriter, c *call) {
	if !gitbackup.ValidSHA(c.Arg) {
		badCommit(w)
		return
	}
	if !s.repo.Exists(gitbackup.HostRepo) {
		reply(w, map[string]any{"stat": "", "files": []any{}})
		return
	}
	if _, err := s.repo.Read(c.Context(), gitbackup.HostRepo, c.Arg, func(string) bool { return false }); errors.Is(err, gitbackup.ErrNoCommit) {
		fail(w, http.StatusInternalServerError, "diff_failed", nil, "diff failed")
		return
	}
	d := s.repo.Diff(c.Context(), gitbackup.HostRepo, c.Arg)
	var files []any
	for _, f := range d.Files {
		files = append(files, map[string]any{"filename": f.Name, "status": f.Status, "old": f.Old, "new": f.New})
	}
	out := map[string]any{"stat": d.Stat, "files": files}
	if d.Cut {
		out["truncated"] = true
	}
	reply(w, out)
}

type restored struct {
	from, path string
	data       []byte
	was        *fileio.Content
}

func blank(data []byte) bool { return len(bytes.TrimSpace(data)) == 0 }

func (s *git) ownPlaces(folder bool) map[string][]string {
	out := map[string][]string{}
	add := func(path, dir string) {
		if base := filepath.Base(path); path != "" && gitName(base) {
			out[path] = []string{dir + "/" + base, base}
		}
	}
	if !folder {
		add(s.cfg.ConfigPath, gitbackup.DynamicDir)
	}
	add(s.cfg.StaticConfigPath, gitbackup.StaticDir)
	return out
}

func dynamicName(path string) (string, bool) {
	name, ok := strings.CutPrefix(path, gitbackup.DynamicDir+"/")
	return name, ok && plainName(name) && gitName(name)
}

func (s *git) plan(folder bool, files map[string][]byte) (writes []restored, skipped []string, err error) {
	private := s.private()
	if folder {
		paths, err := s.dynamicFiles()
		if err != nil {
			return nil, nil, err
		}
		paths = slices.DeleteFunc(paths, private)
		for from, data := range files {
			name, ok := dynamicName(from)
			if !ok {
				continue
			}
			path := filepath.Join(s.cfg.ConfigPath, name)
			if private(path) || blank(data) || len(paths) > 0 && !slices.Contains(paths, path) {
				skipped = append(skipped, name)
				continue
			}
			writes = append(writes, restored{from: from, path: path, data: data})
		}
		slices.SortFunc(writes, func(x, y restored) int { return strings.Compare(x.from, y.from) })
	}
	places := s.ownPlaces(folder)
	for _, path := range []string{s.cfg.ConfigPath, s.cfg.StaticConfigPath} {
		held, taken := false, false
		for _, from := range places[path] {
			data, ok := files[from]
			held = held || ok
			if ok && !taken && !blank(data) && !private(path) {
				writes, taken = append(writes, restored{from: from, path: path, data: data}), true
			}
		}
		if held && !taken {
			skipped = append(skipped, filepath.Base(path))
		}
	}
	slices.Sort(skipped)
	return writes, skipped, nil
}

func (s *git) save(r restored) error {
	p, err := s.open(r.path)
	if err != nil {
		return err
	}
	defer p.Close()
	if now, err := read(r.path, p); (err == nil || errors.Is(err, fs.ErrNotExist)) && sameContent(now, r.was) {
		return s.put(p, r.data, 0o644)
	}
	if problem := s.replaceAt(p, r.path, filepath.Base(r.path), r.data, 0o644); problem != nil {
		return problem.err
	}
	return nil
}

func (s *git) restore(w http.ResponseWriter, c *call) {
	if !gitbackup.ValidSHA(c.Arg) {
		badCommit(w)
		return
	}
	if !s.repo.Exists(gitbackup.HostRepo) {
		fail(w, http.StatusBadRequest, "git_not_initialized", nil, "git repo not initialized")
		return
	}
	folder, _ := s.configFolder()
	wanted := map[string]bool{}
	for _, names := range s.ownPlaces(folder) {
		for _, name := range names {
			wanted[name] = true
		}
	}
	files, err := s.repo.Read(c.Context(), gitbackup.HostRepo, c.Arg, func(path string) bool {
		_, dynamic := dynamicName(path)
		return wanted[path] || folder && dynamic
	})
	if errors.Is(err, gitbackup.ErrNoCommit) {
		fail(w, http.StatusNotFound, "commit_not_found", nil, "commit not found")
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "restore_failed", detail(err), "restore failed: "+err.Error())
		return
	}
	s.withFiles(w, func(w http.ResponseWriter) {
		writes, skipped, err := s.plan(folder, files)
		if err != nil {
			fail(w, http.StatusInternalServerError, "restore_failed", detail(err), "restore failed: "+err.Error())
			return
		}
		if len(writes) == 0 {
			var params map[string]any
			if len(skipped) > 0 {
				params = map[string]any{"skipped": skipped}
			}
			fail(w, http.StatusNotFound, "commit_no_configs", params, "the commit holds no config files for this agent")
			return
		}
		changes, err := s.beforeRestore(writes)
		if err != nil {
			s.failed("backup", "pre-restore backup failed: %v", err)
			fail(w, http.StatusInternalServerError, "backup_failed_nothing_restored", detail(err), "backup failed, nothing was restored: "+err.Error())
			return
		}
		for _, r := range changes {
			if err := s.save(r); err != nil {
				s.failed("git", "restore of %s stopped at %s: %v", c.Arg, r.from, err)
				fail(w, http.StatusInternalServerError, "restore_stopped", map[string]any{"file": r.from, "detail": err.Error()},
					"restore stopped at "+r.from+": "+err.Error()+". A backup was taken before the restore")
				return
			}
		}
		out := map[string]any{"ok": true, "restored": len(writes)}
		if len(skipped) > 0 {
			out["skipped"] = skipped
			out["warning"] = fmt.Sprintf("Not restored, the agent does not have them or they are empty: %s", strings.Join(skipped, ", "))
		}
		reply(w, out)
	})
}

func (s *git) beforeRestore(writes []restored) (changes []restored, err error) {
	for _, r := range writes {
		was, err := s.readContent(r.path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		r.was = was
		if was == nil || !bytes.Equal(was.Data, r.data) {
			changes = append(changes, r)
		}
	}
	for _, r := range changes {
		if r.was == nil {
			continue
		}
		if err := s.backups.before(r.was, filepath.Base(r.path)); err != nil {
			return nil, err
		}
	}
	return changes, nil
}

func (s *git) reset(w http.ResponseWriter, c *call) {
	if err := s.repo.Reset(c.Context(), gitbackup.HostRepo); err != nil {
		fail(w, http.StatusInternalServerError, "reset_failed", detail(err), "reset failed: "+err.Error())
		return
	}
	s.log.Printf("git repo directory reset by user")
	reply(w, map[string]any{"ok": true})
}
