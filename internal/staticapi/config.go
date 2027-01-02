package staticapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/agenterrors"
	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/backupsapi"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/staticedit"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	maxFile  = 4 << 20
	maxBody  = 1 << 20
	editors  = 2
	slotWait = 3 * time.Second
	pushNote = "static config save"

	hostOnly = "This saves the static config of the Host only. Save the file of an agent through /api/agents/proxy/<id>/api/static"
)

var slots = make(chan struct{}, editors)

func takeSlot(ctx context.Context) (func(), bool) {
	ctx, cancel := context.WithTimeout(ctx, slotWait)
	defer cancel()
	select {
	case slots <- struct{}{}:
		return func() { <-slots }, true
	case <-ctx.Done():
		return nil, false
	}
}

func param(k string, v any) i18n.Param { return i18n.Param{Key: k, Value: v} }

func failure(c *gate.Call, status int, id string, params ...i18n.Param) gate.Reply {
	return refused(c, &staticedit.Refusal{Status: status, Spec: &i18n.Spec{ID: id, Params: params}})
}

func refused(c *gate.Call, r *staticedit.Refusal) gate.Reply {
	return gate.JSONReply(r.Status, map[string]any{"error": i18n.Render(r.Spec, c.T())})
}

func answer(c *gate.Call, body map[string]any, err error) (gate.Reply, bool) {
	var r *staticedit.Refusal
	var u *staticedit.UnreadableError
	switch {
	case errors.As(err, &u):
		name, _ := body["path"].(string)
		return unreadable(c, name, u.Reason), true
	case errors.As(err, &r):
		return refused(c, r), true
	case err != nil:
		return refused(c, staticedit.Unsafe), true
	}
	b, err := auth.PyJSON(body)
	if err != nil {
		return gate.Reply{}, false
	}
	return gate.Reply{Status: http.StatusOK, Ctype: "application/json", Body: append(b, '\n')}, true
}

func newlines(raw []byte) string {
	raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	return string(bytes.ReplaceAll(raw, []byte("\r"), []byte("\n")))
}

func readText(path string) (string, bool) {
	raw, err := fileio.ReadRegular(path, maxFile)
	if err != nil || !utf8.Valid(raw) {
		return "", false
	}
	return newlines(raw), true
}

const (
	noFile    = "it cannot be opened as a file"
	notUTF8   = "the file is not UTF-8 text"
	unreadMsg = "%(file)s cannot be read: %(error)s"
)

func readShown(path string) (text, why string) {
	raw, err := fileio.ReadRegular(path, maxFile)
	switch {
	case errors.Is(err, fileio.ErrTooLarge):
		return "", staticedit.TooLarge
	case err != nil:
		return "", noFile
	case !utf8.Valid(raw):
		return "", notUTF8
	}
	return newlines(raw), ""
}

func unreadable(c *gate.Call, path, why string) gate.Reply {
	name := configpaths.Basename(path)
	if name == "" {
		name = "traefik.yml"
	}
	return failure(c, http.StatusConflict, unreadMsg, param("file", name), param("error", why))
}

type place struct {
	path    string
	refused *i18n.Spec
}

func (p place) exists() bool {
	if p.path == "" {
		return false
	}
	_, err := os.Stat(p.path)
	return err == nil
}

type later []string

func (l *later) Write(p []byte) (int, error) {
	*l = append(*l, strings.TrimSuffix(string(p), "\n"))
	return len(p), nil
}

func (l later) warn(c *gate.Call) {
	for _, line := range l {
		c.Warn().Print(line)
	}
}

func (a *API) place(warn *log.Logger) (place, bool) {
	s, ok := a.settings()
	if !ok {
		return place{}, false
	}
	path, spec, ok := a.Paths.Configured("static", s, warn)
	if !ok {
		return place{}, false
	}
	return place{path: path, refused: spec}, true
}

func (a *API) read(c *gate.Call) (gate.Reply, bool) {
	release, ok := takeSlot(c.Request().Context())
	if !ok {
		return routesapi.Busy(c, errSlots), true
	}
	defer release()
	if server := settings.PyStrip(c.Args().Get("server")); server != "" {
		return a.readAgent(c, server)
	}
	p, ok := a.place(c.Warn())
	if !ok {
		return gate.Reply{}, false
	}
	path := ""
	if p.path != "" {
		list, ok := configpaths.Current(a.Routes.ConfigEnv())
		if !ok {
			return gate.Reply{}, false
		}
		path = a.Paths.Reader(list.Paths, p.path).Resolve(p.path, c.Warn())
	}
	if !(place{path: path}).exists() {
		if p.refused != nil {
			return failure(c, 404, "Static config path refused: %(refused)s", param("refused", p.refused)), true
		}
		return failure(c, 404, "Static config not found or STATIC_CONFIG_PATH not set"), true
	}
	raw, why := readShown(path)
	if why != "" {
		return unreadable(c, path, why), true
	}
	return shown(c, raw, path)
}

func shown(c *gate.Call, raw string, path any) (gate.Reply, bool) {
	parsed, err := staticedit.Shown(staticedit.NewBudget(), raw)
	return answer(c, map[string]any{"raw": raw, "parsed": staticedit.OrEmpty(parsed), "path": path}, err)
}

func (a *API) readAgent(c *gate.Call, server string) (gate.Reply, bool) {
	agent, ok := a.Routes.Agent(c, server)
	if !ok {
		return gate.Reply{}, false
	}
	if agent == nil {
		return failure(c, 404, "Agent not found"), true
	}
	resp, err := agent.Send(c.Request().Context(), "GET", "/api/static", nil)
	if err != nil {
		return failure(c, 502, "Cannot reach agent: %(error)s", param("error", agent.FailureText(err, c.T()))), true
	}
	if resp.Status >= 300 && resp.Status < 400 {
		why := agentcfg.RedirectSpec(resp.Status)
		return failure(c, 502, "Cannot reach agent: %(error)s", param("error", i18n.Render(why, i18n.Null))), true
	}
	if len(resp.Body) > maxFile {
		return failure(c, 502, "Cannot reach agent: %(error)s", param("error", agentcfg.NotUsable)), true
	}
	res, _ := traefikapi.Decode(resp)
	body, isMap := res.Value.(yamlrt.Map)
	if resp.Status != http.StatusOK {
		if v, _ := agenterrors.Localize(body, c.T()).Get("error"); settings.Truthy(v) {
			return gate.JSONReply(resp.Status, map[string]any{"error": settings.PyStr(v)}), true
		}
		return failure(c, resp.Status, "Static config not available on this agent"), true
	}
	content, path := any(""), any("")
	if v, has := body.Get("content"); has {
		content = v
	}
	if v, has := body.Get("path"); has {
		path = traefikapi.Plain(v)
	}
	raw, isText := content.(string)
	if !isText || res.None || !isMap && settings.Truthy(res.Value) {
		return failure(c, 502, "Cannot reach agent: %(error)s", param("error", agentcfg.NotUsable)), true
	}
	return shown(c, raw, path)
}

type edit struct {
	decide func(c *gate.Call, req yamlrt.Map, warn *log.Logger) (gate.Reply, bool)
}

type edited struct {
	reply gate.Reply
	held  later
}

func (h edit) BodyLimit() int                    { return maxBody }
func (h edit) Limits(c *gate.Call) []*gate.Limit { return nil }

func (h edit) Prepare(c *gate.Call) bool {
	b, ok := flaskjson.Read(c)
	c.State = b
	return ok
}

func request(c *gate.Call) (yamlrt.Map, bool) {
	d := flaskjson.AsDict(flaskjson.Silent(c.State.(flaskjson.Body)))
	return d.M, d.OK
}

func (h edit) Serve(c *gate.Call) gate.Reply {
	st := c.State.(*edited)
	st.held.warn(c)
	return st.reply
}

func (h edit) Decide(c *gate.Call) bool {
	req, ok := request(c)
	if !ok {
		return c.RefuseObject()
	}
	st := &edited{}
	c.State = st
	release, ok := takeSlot(c.Request().Context())
	if !ok {
		st.reply = routesapi.Busy(c, errSlots)
		return true
	}
	defer release()
	st.reply, ok = h.decide(c, req, log.New(&st.held, "", 0))
	return ok
}

func (a *API) current(c *gate.Call, req yamlrt.Map, warn *log.Logger) (string, *gate.Reply, bool) {
	text, err := staticedit.CurrentText(req)
	if err != nil {
		r, ok := answer(c, nil, err)
		return "", &r, ok
	}
	p, ok := a.place(warn)
	if !ok || text != "" {
		return text, nil, ok
	}
	if !p.exists() {
		r := failure(c, 404, "Static config not found")
		return "", &r, true
	}
	text, why := readShown(p.path)
	if why != "" {
		r := unreadable(c, p.path, why)
		return "", &r, true
	}
	return text, nil, true
}

func (a *API) section(c *gate.Call, req yamlrt.Map, warn *log.Logger) (gate.Reply, bool) {
	text, r, ok := a.current(c, req, warn)
	if !ok || r != nil {
		return orNone(r), ok
	}
	ed, err := staticedit.FromRequest(req)
	if err != nil {
		return answer(c, nil, err)
	}
	res, err := staticedit.Apply(staticedit.NewBudget(), text, ed)
	if err != nil {
		return answer(c, nil, err)
	}
	return answer(c, map[string]any{"ok": true, "raw": res.Raw, "parsed": res.Parsed}, nil)
}

func orNone(r *gate.Reply) gate.Reply {
	if r == nil {
		return gate.Reply{}
	}
	return *r
}

func (a *API) preview(c *gate.Call, req yamlrt.Map, warn *log.Logger) (gate.Reply, bool) {
	text, r, ok := a.current(c, req, warn)
	if !ok || r != nil {
		return orNone(r), ok
	}
	body, err := staticedit.TrustedIPs(staticedit.NewBudget(), text, staticedit.PreviewRequest(req))
	return answer(c, body, err)
}

type save struct {
	a        *API
	reply    *gate.Reply
	held     later
	target   string
	was      string
	before   string
	content  string
	warnings []*i18n.Spec
	curves   *routes.CurveVerdict
	refs     *routesapi.PluginRefs
	backup   *backupsapi.Backup
}

type saver struct{ a *API }

func (h saver) BodyLimit() int                    { return maxBody }
func (h saver) Limits(c *gate.Call) []*gate.Limit { return nil }

func (h saver) Prepare(c *gate.Call) bool {
	b, ok := flaskjson.Read(c)
	c.State = b
	return ok || forAgent(c, nil)
}

const changedMsg = "%(file)s changed on disk during the save, so nothing was written. Try again."

var errSlots = errors.New("staticapi: every slot is taken")

func printOf(path string) string {
	raw, err := fileio.ReadRegular(path, maxFile)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func forAgent(c *gate.Call, req yamlrt.Map) bool {
	vals := c.Args()
	for _, name := range []string{"server", "agent_id"} {
		for _, v := range vals[name] {
			if settings.PyStrip(v) != "" {
				return true
			}
		}
		if v, _ := req.Get(name); settings.Truthy(v) && settings.PyStrip(settings.PyStr(v)) != "" {
			return true
		}
	}
	return false
}

func (h saver) Decide(c *gate.Call) bool {
	req, ok := request(c)
	s := &save{a: h.a}
	c.State = s
	if forAgent(c, req) {
		return s.done(gate.JSONReply(400, map[string]any{"error": hostOnly}))
	}
	if !ok {
		return c.RefuseObject()
	}
	return h.a.plan(c, req, s)
}

func (s *save) done(r gate.Reply) bool {
	s.reply = &r
	return true
}

func (a *API) plan(c *gate.Call, req yamlrt.Map, s *save) bool {
	version := sync.OnceValue(func() string { return a.Routes.HostTraefik(c) })
	if sent, isText := contentOf(req); isText && len(routes.NewCurves("", sent)) > 0 {
		version()
	}
	unlock, err := a.Routes.EditLock(c.Request().Context(), "config:local")
	if err != nil {
		return s.done(routesapi.Busy(c, err))
	}
	c.OnDone(unlock)
	release, ok := takeSlot(c.Request().Context())
	if !ok {
		return s.done(routesapi.Busy(c, errSlots))
	}
	defer release()
	p, ok := a.place(log.New(&s.held, "", 0))
	if !ok {
		return false
	}
	switch {
	case p.refused != nil:
		return s.done(failure(c, 400, "Static config path refused: %(refused)s", param("refused", p.refused)))
	case p.path == "":
		return s.done(failure(c, 400, "STATIC_CONFIG_PATH not configured"))
	}
	s.target = pypath.Realpath(p.path)
	if a.Paths.Env().IsOwnState(s.target) {
		return s.done(failure(c, 403, "Static config path is outside allowed directories"))
	}
	content, ok := contentOf(req)
	if !ok {
		return c.RefuseField("content")
	}
	if s.content = content; content == "" {
		return s.done(failure(c, 400, "No content provided"))
	}
	before := ""
	if _, err := os.Stat(s.target); err == nil {
		raw, why := readShown(s.target)
		if why != "" && why != notUTF8 {
			return s.done(unreadable(c, s.target, why))
		}
		before = raw
	} else if !errors.Is(err, fs.ErrNotExist) {
		return s.done(unreadable(c, s.target, noFile))
	}
	s.was, s.before = printOf(s.target), before
	budget := staticedit.NewBudget()
	checked, err := staticedit.Check(budget, before, content)
	var r *staticedit.Refusal
	if errors.As(err, &r) {
		return s.done(refused(c, r))
	}
	if err != nil {
		return s.done(refused(c, staticedit.Unsafe))
	}
	if s.refs, ok = a.Routes.PluginRefs(c, budget, checked.Gone, checked.Renames); !ok {
		return false
	}
	if s.refs.No != nil {
		return s.done(*s.refs.No)
	}
	if len(s.refs.Users) > 0 {
		users := make([]any, len(s.refs.Users))
		for i, u := range s.refs.Users {
			users[i] = u
		}
		msg := i18n.Render(&i18n.Spec{ID: "%(name)s is still used by %(users)s. Delete those middlewares first",
			Params: []i18n.Param{param("name", s.refs.Plugin), param("users", nameList(s.refs.Users))}}, c.T())
		return s.done(gate.JSONReply(409, map[string]any{"error": msg, "inUseBy": users}))
	}
	s.warnings = checked.Warnings
	if names := routes.NewCurves(before, content); len(names) > 0 {
		s.curves = routes.JudgeCurves(version(), names)
	}
	if s.curves != nil && s.curves.Refused {
		return s.done(gate.JSONReply(400, s.curves.Body(c.T())))
	}
	if s.backup, ok = a.Backups.BeforeWrite(s.target); !ok {
		return s.done(noBackup(c, s.target))
	}
	return true
}

func noBackup(c *gate.Call, path string) gate.Reply {
	return failure(c, 409, "%(file)s was not changed: %(error)s", param("file", configpaths.Basename(path)),
		param("error", &i18n.Spec{ID: "the file or the backup folder cannot be written"}))
}

func contentOf(req yamlrt.Map) (string, bool) {
	for _, key := range []string{"content", "raw"} {
		if v, _ := req.Get(key); settings.Truthy(v) {
			s, ok := v.(string)
			if !ok {
				return "", false
			}
			return settings.PyStrip(s), true
		}
	}
	return "", true
}

const namesShown = 5

func nameList(names []string) string {
	if len(names) <= namesShown {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:namesShown], ", ") + " (+" + settings.PyStr(int64(len(names)-namesShown)) + ")"
}

func (h saver) Serve(c *gate.Call) gate.Reply {
	s := c.State.(*save)
	s.held.warn(c)
	if s.reply != nil {
		return *s.reply
	}
	fail := func(err error) gate.Reply {
		c.Error().Print("Failed to write static config")
		return gate.JSONReply(500, map[string]any{"error": err.Error()})
	}
	if printOf(s.target) != s.was {
		return failure(c, http.StatusConflict, changedMsg, param("file", configpaths.Basename(s.target)))
	}
	if err := s.backup.Create(c, s.target); err != nil {
		return fail(err)
	}
	if err := fileio.WriteThroughIf(s.target, []byte(s.content), h.a.Paths.Env().IsOwnState, c.Info()); err != nil {
		return fail(err)
	}
	if err := s.refs.Apply(c); err != nil {
		if back := fileio.WriteThroughIf(s.target, []byte(s.before), h.a.Paths.Env().IsOwnState, c.Info()); back != nil {
			c.Error().Printf("The static config could not be put back after a failed save: %v", back)
		}
		return fail(err)
	}
	c.Info().Printf("Static config saved by %s: %s", c.Remote(), s.target)
	h.a.Notify.Add("success", notify.Translated(&i18n.Spec{ID: "Static config saved"}), "config", true)
	h.a.Backups.AutoPush(pushNote)
	body := map[string]any{"ok": true}
	if len(s.warnings) > 0 {
		list := make([]any, len(s.warnings))
		for i, w := range s.warnings {
			list[i] = i18n.Render(w, c.T())
		}
		body["warnings"] = list
	}
	if s.curves != nil {
		routes.AddWarning(body, s.curves.Text(c.T()))
	}
	return gate.JSONReply(200, body)
}
