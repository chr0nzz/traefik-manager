package logsapi

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/geoip"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/logtail"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/pqlog"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	defaultLines = int64(100)
	lineFloor    = int64(1000)
	maxAddresses = 5000
	defaultName  = "dbip-country-lite.mmdb"
)

type API struct {
	Settings *settings.Store
	Paths    *settings.Paths
	Configs  configpaths.Env
	Notify   *notify.Store
	Reach    *reach.Client
	Now      func() time.Time
	Traefik  func(c *gate.Call) string
	counter  pqlog.Counter
	days     pqlog.Days
	database geoip.Database
	updater  geoip.Updater
}

func (a *API) updates() *geoip.Updater {
	a.updater.Reach, a.updater.Now = a.Reach, a.Now
	a.updater.Path = func() (string, bool) {
		s, ok := a.settings()
		if !ok {
			return "", false
		}
		path, ok := a.databasePath(s, a.Settings.Warn)
		return a.Paths.Env().Abs(path), ok
	}
	return &a.updater
}

func (a *API) GeoIP() *geoip.Updater { return a.updates() }

func (a *API) Handlers() map[string]gate.Handler {
	return map[string]gate.Handler{
		"api_logs":         view(a.logs),
		"api_logs_pq":      view(a.postQuantum),
		"api_geoip_status": view(a.status),
		"api_geoip_lookup": lookup{a},
		"api_geoip_update": updater{a, a.updates()},
		"api_save_geoip":   saver{a},
	}
}

type view func(c *gate.Call) (gate.Reply, bool)

func (v view) Prepare(c *gate.Call) bool         { return true }
func (v view) Limits(c *gate.Call) []*gate.Limit { return nil }
func (v view) Serve(c *gate.Call) gate.Reply     { return c.State.(gate.Reply) }
func (v view) Decide(c *gate.Call) bool {
	r, ok := v(c)
	c.State = r
	return ok
}

func reply(status int, v any) (gate.Reply, bool) {
	b, err := auth.PyJSON(v)
	if err != nil {
		return gate.Reply{}, false
	}
	return gate.Reply{Status: status, Ctype: "application/json", Body: append(b, '\n')}, true
}

func (a *API) settings() (yamlrt.Map, bool) {
	s, unreadable := a.Settings.LoadState()
	return s, s != nil && unreadable == ""
}

func get(s yamlrt.Map, k string) any {
	v, _ := s.Get(k)
	return v
}

func lineCap(s yamlrt.Map) int64 {
	steps, _ := settings.ParseLogLineSteps(get(s, "log_line_steps"))
	if steps == nil {
		steps = settings.DefaultLogLineSteps()
	}
	top := lineFloor
	for _, n := range steps {
		top = max(top, n.(int64))
	}
	return min(top, settings.LogLineMax)
}

func askedLines(c *gate.Call, lines any) (any, bool) {
	if raw, sent := c.Query("lines"); sent {
		var err error
		if lines, err = settings.PyIntCall(raw); err != nil {
			lines = int64(0)
		}
	}
	return lines, settings.IntCmp(lines, 1) >= 0
}

type place struct {
	real    string
	refused any
}

func (a *API) accessLog(c *gate.Call, s yamlrt.Map) (*place, bool) {
	path, refused, ok := a.Paths.Configured("log", s, c.Warn())
	if !ok {
		return nil, false
	}
	configs, ok := configpaths.Current(a.Configs)
	if !ok {
		return nil, false
	}
	p := &place{real: a.Paths.Reader(configs.Paths, path).Resolve(path, c.Warn())}
	if refused != nil {
		p.refused = refused
	}
	return p, true
}

func (p *place) exists() bool {
	_, err := os.Stat(p.real)
	return p.real != "" && err == nil
}

func (a *API) postQuantum(c *gate.Call) (gate.Reply, bool) {
	s, ok := a.settings()
	if !ok {
		return gate.Reply{}, false
	}
	last := int64(0)
	if raw, sent := c.Query("lines"); sent {
		if last, ok = pqlog.AskedLines(raw, lineCap(s)); !ok {
			return reply(400, map[string]any{"ok": false, "code": "invalid_lines", "error": c.T().Gettext("Invalid lines parameter")})
		}
	}
	p, ok := a.accessLog(c, s)
	if !ok {
		return gate.Reply{}, false
	}
	return reply(200, a.countLog(c, p.real, last))
}

func (a *API) countLog(c *gate.Call, path string, last int64) map[string]any {
	return a.counter.Answer(c.Request().Context(), path, last, func() string {
		if a.Traefik == nil {
			return ""
		}
		return a.Traefik(c)
	})
}

func (a *API) PqCount(c *gate.Call) []byte {
	s, ok := a.settings()
	if !ok {
		return nil
	}
	p, ok := a.accessLog(c, s)
	if !ok {
		return nil
	}
	body, _ := json.Marshal(a.countLog(c, p.real, 0))
	return body
}

func (a *API) DayCounts(c *gate.Call) (*pqlog.Daily, bool) {
	s, ok := a.settings()
	if !ok {
		return nil, false
	}
	p, ok := a.accessLog(c, s)
	if !ok || p.real == "" {
		return nil, false
	}
	return a.days.Ask(p.real, c.Now()), true
}

func (a *API) LastLines(c *gate.Call, n int64) ([]string, bool) {
	s, ok := a.settings()
	if !ok {
		return nil, false
	}
	p, ok := a.accessLog(c, s)
	if !ok || p.real == "" {
		return nil, false
	}
	lines, err := readLog(p.real, n)
	return lines, err == nil
}

func (a *API) logs(c *gate.Call) (gate.Reply, bool) {
	lines, valid := askedLines(c, defaultLines)
	if !valid {
		return reply(400, map[string]any{"error": c.T().Gettext("Invalid lines parameter")})
	}
	s, ok := a.settings()
	if !ok {
		return gate.Reply{}, false
	}
	limit := lineCap(s)
	if settings.IntCmp(lines, limit) < 0 {
		limit = lines.(int64)
	}
	p, ok := a.accessLog(c, s)
	if !ok {
		return gate.Reply{}, false
	}
	failed := func(msg string) (gate.Reply, bool) {
		return reply(200, map[string]any{"error": msg, "lines": []any{}})
	}
	missing := c.T().Gettext("Access log not found. Set ACCESS_LOG_PATH env var or configure the path in Settings.")
	real := p.real
	if !p.exists() {
		if p.refused != nil {
			return failed(i18n.Render(&i18n.Spec{ID: "Access log path refused: %(refused)s",
				Params: []i18n.Param{{Key: "refused", Value: p.refused}}}, c.T()))
		}
		return failed(missing)
	}
	found, err := readLog(real, limit)
	switch {
	case errors.Is(err, os.ErrPermission):
		return failed("[Errno 13] Permission denied: " + settings.PyRepr(real))
	case errors.Is(err, syscall.EISDIR):
		return failed("[Errno 21] Is a directory: " + settings.PyRepr(real))
	case err != nil:
		return failed(missing)
	}
	out := make([]any, len(found))
	for i, l := range found {
		out[i] = l
	}
	return reply(200, map[string]any{"lines": out})
}

func readLog(path string, limit int64) ([]string, error) {
	f, st, err := fileio.OpenRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return logtail.Lines(f, st.Size(), limit, logtail.MaxBytes)
}

func (a *API) databasePath(s yamlrt.Map, warn *log.Logger) (string, bool) {
	path, spec, ok := a.Paths.Configured("geoip", s, warn)
	if !ok {
		return "", false
	}
	if spec != nil {
		path = a.Paths.FromEnv("geoip")
	}
	if path = settings.PyStrip(path); path == "" {
		path = filepath.Join(filepath.Dir(a.Paths.Env().Abs(a.Settings.Path)), "geoip", defaultName)
	}
	return path, true
}

func (a *API) statusOf(s yamlrt.Map, path string) map[string]any {
	out := map[string]any{"enabled": settings.Truthy(get(s, "geoip_enabled")), "available": false, "db_path": path, "db_date": nil}
	if st, err := os.Stat(a.Paths.Env().Abs(path)); err == nil {
		out["available"], out["db_date"] = true, st.ModTime().UTC().Format("2006-01-02")
	}
	return out
}

func (a *API) status(c *gate.Call) (gate.Reply, bool) {
	s, ok := a.settings()
	if !ok {
		return gate.Reply{}, false
	}
	path, ok := a.databasePath(s, c.Warn())
	if !ok {
		return gate.Reply{}, false
	}
	return reply(200, a.statusOf(s, path))
}

type lookup struct{ a *API }

type found struct {
	reply gate.Reply
	bad   bool
}

func (l lookup) Prepare(c *gate.Call) bool         { return true }
func (l lookup) Limits(c *gate.Call) []*gate.Limit { return nil }

func (l lookup) Decide(c *gate.Call) bool {
	r, bad, ok := l.a.lookup(c)
	c.State = found{r, bad}
	return ok
}

func (l lookup) Serve(c *gate.Call) gate.Reply {
	st := c.State.(found)
	if s, ok := l.a.settings(); ok && settings.Truthy(get(s, "geoip_enabled")) {
		l.a.databasePath(s, c.Warn())
	}
	if st.bad {
		c.Error().Print("GeoIP database open failed")
	}
	return st.reply
}

func (a *API) lookup(c *gate.Call) (r gate.Reply, bad, ok bool) {
	s, ok := a.settings()
	if !ok {
		return r, false, false
	}
	if !settings.Truthy(get(s, "geoip_enabled")) {
		r, ok = reply(200, map[string]any{"enabled": false, "available": false, "results": map[string]any{}})
		return r, false, ok
	}
	body, ok := flaskjson.Read(c)
	if !ok {
		return r, false, false
	}
	d := flaskjson.AsDict(flaskjson.Silent(body))
	if !d.OK {
		return r, false, c.RefuseObject()
	}
	path, ok := a.databasePath(s, nil)
	if !ok {
		return r, false, false
	}
	reader, err := a.database.Open(a.Paths.Env().Abs(path))
	out := map[string]any{"enabled": true, "available": reader != nil}
	results, counts, codes := map[string]any{}, map[string]any{}, map[string]any{}
	if reader != nil {
		ips, _ := d.Get("ips", nil).([]any)
		for _, ip := range geoip.Addresses(ips, maxAddresses) {
			if strings.Contains(ip, "%") {
				continue
			}
			country := geoip.Lookup(reader, ip)
			if country == nil {
				continue
			}
			results[ip] = map[string]any{"country_code": country.Code, "country_name": country.Name}
			codes[ip] = country.Code
			entry, _ := counts[country.Code].(map[string]any)
			if entry == nil {
				entry = map[string]any{"count": int64(0), "country": nil}
				counts[country.Code] = entry
			}
			entry["count"] = entry["count"].(int64) + 1
		}
	}
	if settings.Truthy(d.Get("aggregate", nil)) {
		out["counts"], out["codes"] = counts, codes
	} else {
		out["results"] = results
	}
	r, ok = reply(200, out)
	return r, err != nil, ok
}

type updater struct {
	a      *API
	update *geoip.Updater
}

func (u updater) Prepare(c *gate.Call) bool { _, ok := u.a.settings(); return ok }

func (u updater) Limits(c *gate.Call) []*gate.Limit {
	return []*gate.Limit{{Limit: ratelimit.Limit{Value: "6 per hour", Key: c.Remote}}}
}

func (u updater) Serve(c *gate.Call) gate.Reply {
	fail := func(info string) gate.Reply {
		return gate.JSONReply(502, map[string]any{"success": false, "error": i18n.Render(&i18n.Spec{ID: "Download failed: %(info)s",
			Params: []i18n.Param{{Key: "info", Value: info}}}, c.T())})
	}
	month, ok := u.update.Update(c.Request().Context(), c.Info())
	if !ok {
		return fail(month)
	}
	u.a.Notify.Add("success", notify.Translated(&i18n.Spec{ID: "GeoIP database updated (DB-IP %(db_month)s)",
		Params: []i18n.Param{{Key: "db_month", Value: month}}}), "update", true)
	s, _ := u.a.settings()
	path, _ := u.a.databasePath(s, c.Warn())
	return gate.JSONReply(200, map[string]any{"success": true, "db_month": month, "status": u.a.statusOf(s, path)})
}

type saver struct{ a *API }

type saveState struct {
	reply   *gate.Reply
	changes settings.Changes
}

func (h saver) Prepare(c *gate.Call) bool         { return true }
func (h saver) Limits(c *gate.Call) []*gate.Limit { return nil }

func failedSave(c *gate.Call) gate.Reply {
	c.Error().Print("GeoIP settings save error")
	return gate.JSONReply(500, map[string]any{"success": false, "error": c.T().Gettext("Save failed")})
}

func (h saver) Decide(c *gate.Call) bool {
	s, ok := h.a.settings()
	if !ok {
		return false
	}
	body, ok := flaskjson.Read(c)
	if !ok {
		return false
	}
	d := flaskjson.AsDict(flaskjson.Silent(body))
	if !d.OK {
		return c.RefuseObject()
	}
	enabled := settings.Truthy(d.Get("geoip_enabled", get(s, "geoip_enabled")))
	saved := get(s, "geoip_db_path")
	path := settings.PyStrip(settings.PyStr(d.Get("geoip_db_path", saved)))
	for _, ch := range path {
		if ch == 0 {
			return c.RefuseField("geoip_db_path")
		}
	}
	if path != saved {
		spec, ok := h.a.Paths.Problem("geoip", path, s)
		if !ok {
			return false
		}
		if spec != nil {
			r := gate.JSONReply(400, map[string]any{"success": false, "error": i18n.Render(&i18n.Spec{ID: "GeoIP database path: %(problem)s",
				Params: []i18n.Param{{Key: "problem", Value: spec}}}, c.T())})
			c.State = saveState{reply: &r}
			return true
		}
	}
	c.State = saveState{changes: settings.Changes{{Key: "geoip_enabled", Value: enabled}, {Key: "geoip_db_path", Value: path}}}
	return true
}

func (h saver) Serve(c *gate.Call) gate.Reply {
	st := c.State.(saveState)
	if st.reply != nil {
		return *st.reply
	}
	if err := h.a.Settings.Update(st.changes); err != nil {
		return failedSave(c)
	}
	s := h.a.Settings.Load()
	path, _ := h.a.databasePath(s, c.Warn())
	return gate.JSONReply(200, map[string]any{"success": true, "status": h.a.statusOf(s, path)})
}
