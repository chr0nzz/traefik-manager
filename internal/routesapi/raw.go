package routesapi

import (
	"log"
	"path/filepath"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	rawPrefix = "/api/routes/"
	rawSuffix = "/raw"
)

func rawRouteID(c *gate.Call) (string, bool) {
	path := c.Path()
	if !strings.HasPrefix(path, rawPrefix) || !strings.HasSuffix(path, rawSuffix) {
		return "", false
	}
	id := path[len(rawPrefix) : len(path)-len(rawSuffix)]
	if id == "" {
		return "", false
	}
	return id, true
}

func (a *API) lookup(k, def string) string {
	if v, ok := a.Lookup(k); ok {
		return v
	}
	return def
}

type heldLine struct {
	warn bool
	text string
}

type heldLog struct{ lines []heldLine }

type heldWriter struct {
	h    *heldLog
	warn bool
}

func (w heldWriter) Write(p []byte) (int, error) {
	w.h.lines = append(w.h.lines, heldLine{w.warn, strings.TrimSuffix(string(p), "\n")})
	return len(p), nil
}

func (h *heldLog) replay(c *gate.Call) {
	for _, l := range h.lines {
		if l.warn {
			c.Warn().Print(l.text)
		} else {
			c.Info().Print(l.text)
		}
	}
	h.lines = nil
}

func (a *API) rawEnv(c *gate.Call, held *heldLog) (*routes.RawEnv, bool) {
	list, ok := configpaths.Current(a.pathsNow())
	if !ok {
		return nil, false
	}
	backup := a.lookup("BACKUP_DIR", "/app/backups")
	sp, err1 := filepath.Abs(configpaths.SettingsPath(a.Lookup))
	backup, err2 := filepath.Abs(backup)
	if err1 != nil || err2 != nil {
		return nil, false
	}
	pe := settings.PathEnv{SettingsPath: sp, BackupDir: backup, AppDir: a.AppDir, Getenv: c.Getenv}
	dir := ""
	if list.DirSet {
		dir = list.Dir
	}
	now := a.Now
	if now == nil {
		now = time.Now
	}
	return &routes.RawEnv{Ctx: c.Request().Context(), Paths: list.Paths, ActiveDir: dir, OwnState: pe.IsOwnState,
		Realpath: pypath.Realpath, BackupDir: backup, Now: now, Info: log.New(heldWriter{held, false}, "", 0),
		Warn: log.New(heldWriter{held, true}, "", 0), T: c.T(), Held: func() int { return len(held.lines) },
		Rewind: func(mark int) { held.lines = held.lines[:min(mark, len(held.lines))] }}, true
}

type rawState struct {
	held   *heldLog
	reply  gate.Reply
	result *routes.RawSaveResult
	pushes bool
	warned string
	notes  []string
	keep   *routes.Followed
}

type rawHandler struct {
	decide func(c *gate.Call) (*rawState, bool)
	notify *notify.Store
	kept   func(c *gate.Call, agentID string, now *routes.Followed)
}

func (h rawHandler) Prepare(c *gate.Call) bool         { return true }
func (h rawHandler) Limits(c *gate.Call) []*gate.Limit { return nil }

func (h rawHandler) Decide(c *gate.Call) bool {
	st, ok := h.decide(c)
	if !ok {
		return false
	}
	c.State = st
	return true
}

func (h rawHandler) Serve(c *gate.Call) gate.Reply {
	st := c.State.(*rawState)
	st.held.replay(c)
	if st.result == nil || !st.result.Writes() {
		return st.reply
	}
	r := st.result.Commit()
	if st.pushes = r.Status == 200; st.pushes && st.keep != nil {
		h.kept(c, "", st.keep)
	}
	st.held.replay(c)
	if r.Saved != "" && h.notify != nil {
		h.notify.Add("success", notify.Translated(&i18n.Spec{ID: "Route '%(name)s' updated",
			Params: []i18n.Param{{Key: "name", Value: r.Saved}}}), "config", true)
	}
	if st.warned != "" && st.pushes {
		routes.AddWarning(r.Body, st.warned)
	}
	for _, note := range st.notes {
		if st.pushes {
			routes.AddWarning(r.Body, note)
		}
	}
	reply, ok := jsonReply(r.Status, r.Body)
	if !ok {
		return gate.JSONReply(500, map[string]any{"ok": false})
	}
	return reply
}

func (a *API) rawGet(c *gate.Call) (*rawState, bool) {
	id, ok := rawRouteID(c)
	if !ok {
		return nil, c.RefuseWith(gate.NotFound())
	}
	if !a.settingsReadable() {
		return nil, false
	}
	release, ok := acquireEditSlot(c.Request().Context(), false)
	if !ok {
		return &rawState{held: &heldLog{}, reply: Busy(c, errSlots)}, true
	}
	defer release()
	held := &heldLog{}
	env, ok := a.rawEnv(c, held)
	if !ok {
		return nil, false
	}
	query := c.Request().URL.Query()
	env.Protocol, env.File = query.Get("protocol"), settings.PyStrip(query.Get("configFile"))
	r := routes.RawGet(env, id)
	reply, ok := jsonReply(r.Status, r.Body)
	if !ok {
		return nil, false
	}
	return &rawState{held: held, reply: reply}, true
}

func (a *API) rawSaveInput(c *gate.Call) (routes.RawSaveInput, bool) {
	in := routes.RawSaveInput{}
	b, ok := flaskjson.Forced(c)
	if !ok {
		return in, false
	}
	d, ok := flaskjson.Object(c, b)
	if !ok {
		return in, false
	}
	if in.Content, ok = d.Get("content", "").(string); !ok {
		return in, c.RefuseField("content")
	}
	body := d.M
	for _, name := range []string{"server", "agent_id"} {
		if settings.Truthy(d.Get(name, "")) {
			return in, c.RefuseField(name)
		}
	}
	ar, _ := body.Get("applyRename")
	as, _ := body.Get("applyShared")
	in.ApplyRename, in.ApplyShared = settings.Truthy(ar), settings.Truthy(as)
	in.Fingerprints, _ = body.Get("fingerprints")
	in.Protocol, _ = d.Get("protocol", "").(string)
	file, isText := d.Get("configFile", "").(string)
	if !isText && settings.Truthy(d.Get("configFile", "")) {
		return in, c.RefuseField("configFile")
	}
	in.File = settings.PyStrip(file)
	return in, true
}

func keepCount(s yamlrt.Map, lookup func(string) (string, bool)) int {
	v, _ := setting(s, "backup_keep_count")
	if v == nil || v == "" {
		env, ok := lookup("BACKUP_KEEP_COUNT")
		if !ok {
			env = "0"
		}
		v = env
	}
	n, err := settings.PyIntCall(v)
	if err != nil {
		return 0
	}
	i, ok := n.(int64)
	if !ok || i < 0 {
		return 0
	}
	if i > 1<<30 {
		i = 1 << 30
	}
	return int(i)
}

func (a *API) rawSave(c *gate.Call) (st *rawState, decided bool) {
	id, ok := rawRouteID(c)
	if !ok {
		return nil, c.RefuseWith(gate.NotFound())
	}
	if !a.settingsReadable() {
		return nil, false
	}
	in, ok := a.rawSaveInput(c)
	if !ok {
		return nil, false
	}
	version := a.versionOnce(c, "")
	if len(routes.NewCurves("", in.Content)) > 0 {
		version()
	}
	release, err := a.editTurn(c.Request().Context(), false, "config:local")
	if err != nil {
		return &rawState{held: &heldLog{}, reply: Busy(c, err)}, true
	}
	defer func() {
		if !decided {
			release()
		}
	}()
	s, ok := a.readableSettings()
	if !ok {
		return nil, false
	}
	held := &heldLog{}
	env, ok := a.rawEnv(c, held)
	if !ok {
		return nil, false
	}
	env.Keep = keepCount(s, a.Lookup)
	if d, ok := setting(s, "disabled_routes"); ok {
		env.Disabled, _ = d.(yamlrt.Map)
	}
	env.EntryPoints = func() ([]routes.EntryPoint, bool) { return a.entryPoints(c, s, nil, nil) }
	env.Live = func(proto string, names []string) (users []string) {
		res := a.client(c).GetAll(c.Request().Context(), "/api/"+proto+"/middlewares", nil)
		for _, name := range names {
			users = append(users, routes.LiveMiddlewareUsers(res.Value, name)...)
		}
		return users
	}
	res := routes.RawSave(env, id, in)
	st = &rawState{held: held, result: res}
	if !res.Writes() {
		reply, ok := jsonReply(res.Reply.Status, res.Reply.Body)
		if !ok {
			return nil, false
		}
		st.reply = reply
		release()
		return st, true
	}
	if v := judgeCurves(version, res.NewCurves()); v != nil && v.Refused {
		release()
		return &rawState{held: held, reply: mustJSON(400, v.Body(c.T()))}, true
	} else if v != nil {
		st.warned = v.Text(c.T())
	}
	if no := a.guardRaw(c, st, env); no != nil {
		release()
		return &rawState{held: held, reply: *no}, true
	}
	c.OnDone(func() {
		if st.pushes {
			a.push("", "route raw save")
		}
	})
	c.OnDone(release)
	return st, true
}
