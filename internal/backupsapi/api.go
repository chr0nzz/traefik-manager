package backupsapi

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type Git interface {
	Push(ctx context.Context, repo string, rem gitbackup.Remote, ch gitbackup.Change) gitbackup.Outcome
	Test(ctx context.Context, rem gitbackup.Remote) error
	Allowed(ctx context.Context, repo, url string) bool
	Exists(repo string) bool
	Commits(ctx context.Context, repo string) []gitbackup.Commit
	Last(ctx context.Context, repo string) (gitbackup.Commit, bool)
	Diff(ctx context.Context, repo, sha string) gitbackup.Diff
	Reset(ctx context.Context, repo string) error
	Read(ctx context.Context, repo, sha string, want func(path string) bool) (map[string][]byte, error)
}

type Agents interface {
	AgentInfo(id string) (*routesapi.AgentInfo, bool)
	AgentProblem(c *gate.Call, id string) *gate.Reply
}

type API struct {
	Paths     *settings.Paths
	pathsOnce sync.Once
	Settings  *settings.Store
	Reach     *reach.Client
	Lookup    func(string) (string, bool)
	AppDir    string
	Notify    *notify.Store
	Agents    Agents
	Git       Git
	Certs     func(warn *log.Logger) (*CertStores, bool)
	Control   Restarter
	Limits    *traefikctl.Limits
	Now       func() time.Time
	Way       func(c *gate.Call, agentID string) (live routes.WayLive, hosts []string)
	pushes    gitbackup.Worker
	scans     configpaths.ScanCache
}

func (a *API) Handlers() map[string]gate.Handler {
	return map[string]gate.Handler{
		"api_backups":                    route{decide: a.list},
		"api_backup_create":              route{decide: a.create},
		"api_static_backup_create":       route{decide: a.createStatic},
		"api_backup_static_create_alias": route{decide: a.createStatic},
		"api_backup_delete":              route{decide: a.remove},
		"api_restore":                    route{prepare: a.restorePrepare, decide: a.restore, limit: "10 per minute"},
		"api_git_backup_status":          route{decide: a.gitStatus},
		"api_git_backup_commits":         route{decide: a.gitCommits},
		"api_git_backup_diff":            route{decide: a.gitDiff},
		"api_git_backup_reset":           route{decide: a.gitReset},
		"api_git_backup_test":            route{decide: a.gitTest},
		"api_git_backup_push":            route{decide: a.gitPush},
		"api_git_backup_restore":         route{decide: a.gitRestore},
	}
}

type serve func() gate.Reply

type route struct {
	prepare func(c *gate.Call) bool
	decide  func(c *gate.Call) (serve, bool)
	limit   string
}

func (r route) Prepare(c *gate.Call) bool { return r.prepare == nil || r.prepare(c) }

func (r route) Limits(c *gate.Call) []*gate.Limit {
	if r.limit == "" {
		return nil
	}
	return []*gate.Limit{{Limit: ratelimit.Limit{Value: r.limit, Key: c.Remote}}}
}

func (r route) Decide(c *gate.Call) bool {
	s, ok := r.decide(c)
	if !ok {
		return false
	}
	c.State = s
	return true
}

func (r route) Serve(c *gate.Call) gate.Reply { return c.State.(serve)() }

func answer(status int, v any) gate.Reply {
	b, err := auth.PyJSON(v)
	if err != nil {
		return gate.JSONReply(500, map[string]any{"error": "Internal error"})
	}
	return gate.Reply{Status: status, Ctype: "application/json", Body: append(b, '\n')}
}

func fixed(r gate.Reply) serve { return func() gate.Reply { return r } }

func failure(status int, text string) gate.Reply {
	return answer(status, map[string]any{"error": text})
}

func spec(id string, params ...i18n.Param) *i18n.Spec { return &i18n.Spec{ID: id, Params: params} }

func param(k string, v any) i18n.Param { return i18n.Param{Key: k, Value: v} }

func tr(c *gate.Call, s *i18n.Spec) string { return i18n.Render(s, c.T()) }

func (a *API) note(typ string, s *i18n.Spec) {
	if a.Notify != nil {
		a.Notify.Add(typ, notify.Translated(s), "backup", true)
	}
}

func (a *API) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *API) env(k, def string) string {
	if v, ok := a.Lookup(k); ok {
		return v
	}
	return def
}

func (a *API) backupDir() string { return a.env("BACKUP_DIR", "/app/backups") }

func (a *API) readable() (yamlrt.Map, bool) {
	s, unreadable := a.Settings.LoadState()
	return s, s != nil && unreadable == ""
}

func value(m yamlrt.Map, k string) any {
	v, _ := m.Get(k)
	return v
}

func text(m yamlrt.Map, k string) string {
	v := value(m, k)
	if !settings.Truthy(v) {
		return ""
	}
	return settings.PyStrip(settings.PyStr(v))
}

func (a *API) pathEnv() settings.PathEnv {
	return settings.PathEnv{SettingsPath: a.Settings.Path, BackupDir: a.backupDir(), AppDir: a.AppDir, Getenv: func(k string) string { return a.env(k, "") }}
}

func (a *API) savedPath(s yamlrt.Map, kind string) string {
	a.pathsOnce.Do(func() {
		if a.Paths == nil {
			a.Paths = &settings.Paths{Store: a.Settings, AppDir: a.AppDir}
		}
	})
	path, _, _ := a.Paths.Configured(kind, s, a.Settings.Warn)
	return path
}

func (a *API) staticPath(s yamlrt.Map) (string, bool) {
	return a.savedPath(s, "static"), true
}

func (a *API) acmePaths(s yamlrt.Map) ([]string, bool) {
	raw := a.savedPath(s, "acme")
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, part := range strings.Split(raw, ",") {
		if part = settings.PyStrip(part); part == "" {
			continue
		}
		if st, err := os.Stat(part); err != nil || !st.IsDir() {
			add(part)
			continue
		}
		entries, err := os.ReadDir(part)
		if err != nil {
			return nil, false
		}
		for _, e := range entries {
			full := filepath.Join(part, e.Name())
			if st, err := os.Stat(full); strings.HasSuffix(e.Name(), ".json") && err == nil && st.Mode().IsRegular() {
				add(full)
			}
		}
	}
	return out, true
}

type place struct {
	settings yamlrt.Map
	list     configpaths.List
	keys     map[string]string
	static   string
	dir      string
}

func (a *API) place() (*place, bool) {
	s, ok := a.readable()
	if !ok {
		return nil, false
	}
	p := &place{settings: s, dir: a.backupDir()}
	p.list, ok = configpaths.Current(configpaths.Env{Lookup: a.Lookup, AppDir: a.AppDir, Cache: &a.scans})
	if !ok {
		return nil, false
	}
	p.keys = p.list.Keys()
	p.static, ok = a.staticPath(s)
	return p, ok
}

func (a *API) keepCount(s yamlrt.Map) int {
	v := value(s, "backup_keep_count")
	if v == nil || v == "" {
		v = a.env("BACKUP_KEEP_COUNT", "0")
	}
	n, err := settings.PyIntCall(v)
	i, ok := n.(int64)
	if err != nil || !ok || i < 0 {
		return 0
	}
	return int(min(i, 1<<30))
}

const (
	execOK  = 1
	writeOK = 2
	readOK  = 4
)

func can(path string, mode uint32) bool { return syscall.Access(path, mode) == nil }

func writableDir(dir string) bool {
	for {
		st, err := os.Stat(dir)
		if err == nil {
			return st.IsDir() && can(dir, writeOK|execOK)
		}
		up := filepath.Dir(dir)
		if !os.IsNotExist(err) || up == dir {
			return false
		}
		dir = up
	}
}

func regular(path string) (os.FileInfo, bool, bool) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, false, os.IsNotExist(err)
	}
	return st, true, st.Mode().IsRegular() && can(path, readOK)
}

func (a *API) editLock(c *gate.Call, scope string) bool {
	unlock, err := fileio.EditLockWithin(c.Request().Context(), a.Settings.Path, scope, routesapi.EditWait)
	if err != nil {
		return c.RefuseWith(routesapi.Busy(c, err))
	}
	c.OnDone(unlock)
	return true
}

func lastSegment(c *gate.Call, prefix string) (string, bool) {
	name, ok := strings.CutPrefix(c.Path(), prefix)
	return name, ok && name != "" && !strings.Contains(name, "/")
}

func query(c *gate.Call, name string) string {
	v, _ := c.Query(name)
	return settings.PyStrip(v)
}

func (a *API) keptWay(c *gate.Call, agentID string) (live routes.WayLive, hosts []string) {
	if a.Way == nil {
		return live, nil
	}
	return a.Way(c, agentID)
}
