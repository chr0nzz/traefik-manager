package routesapi

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const defaultSelfRouter = "traefik-manager"

func textItems(m yamlrt.Map) map[string]any {
	out := make(map[string]any, len(m))
	for _, it := range m {
		out[it.Key] = settings.PyStr(it.Value)
	}
	return out
}

func (a *API) bestEntrypoint(c *gate.Call) string {
	res := a.client(c).GetAll(c.Request().Context(), "/api/entrypoints", nil)
	eps, _ := res.Value.([]any)
	first := "websecure"
	for i, e := range eps {
		ep, _ := e.(yamlrt.Map)
		name, addr := "websecure", ""
		if v, has := ep.Get("name"); has {
			if text, isText := v.(string); isText {
				name = text
			}
		}
		if v, _ := ep.Get("address"); v != nil {
			addr, _ = v.(string)
		}
		if strings.Contains(addr, ":443") || strings.Contains(addr, "/443") {
			return name
		}
		if i == 0 {
			first = name
		}
	}
	return first
}

func (a *API) selfRouteSetting() (yamlrt.Map, map[string]any, bool) {
	s, ok := a.readableSettings()
	if !ok {
		return nil, nil, false
	}
	v, _ := setting(s, "self_route")
	sr, _ := v.(yamlrt.Map)
	return s, textItems(sr), true
}

func (a *API) selfRouteGet(c *gate.Call) (gate.Reply, bool) {
	_, sr, ok := a.selfRouteSetting()
	if !ok {
		return gate.Reply{}, false
	}
	ep := a.bestEntrypoint(c)
	if domain, _ := sr["domain"].(string); domain == "" {
		hostname := pyurl.PyLower(settings.PyStrip(queryArg(c, "hostname")))
		if hostname != "" {
			files, release, ok := a.ConfigFiles(c)
			if !ok {
				return gate.Reply{}, false
			}
			found := routes.FindSelfRoute(files.Parsed, hostname)
			release()
			if found != nil {
				return jsonReply(200, map[string]any{"domain": found.Domain, "service_url": found.ServiceURL,
					"router_name": found.RouterName, "entry_point": found.EntryPoint, "found": true, "default_entry_point": ep})
			}
		}
	}
	sr["default_entry_point"] = ep
	return jsonReply(200, sr)
}

func bodyText(c *gate.Call, d yamlrt.Map, key, def string) (string, bool) {
	v, has := d.Get(key)
	if !has {
		return def, true
	}
	switch v.(type) {
	case yamlrt.Map, []any:
		return "", c.RefuseField(key)
	}
	return settings.PyStrip(settings.PyStr(v)), true
}

type selfRouteState struct {
	held     *heldLog
	reply    gate.Reply
	res      *routes.EditResult
	sr       yamlrt.Map
	after    string
	remove   string
	removeOK bool
	notes    []string
	keep     *routes.Followed
}

type selfRouteHandler struct{ a *API }

func (h selfRouteHandler) Prepare(c *gate.Call) bool {
	b, ok := flaskjson.Read(c)
	if !ok {
		return false
	}
	c.State = b
	return true
}

func (h selfRouteHandler) Limits(c *gate.Call) []*gate.Limit { return nil }

func (h selfRouteHandler) Decide(c *gate.Call) bool {
	st, ok := h.a.selfRoutePost(c, c.State.(flaskjson.Body))
	if !ok {
		return false
	}
	c.State = st
	return true
}

func (h selfRouteHandler) Serve(c *gate.Call) gate.Reply {
	st := c.State.(*selfRouteState)
	st.held.replay(c)
	if st.res == nil && st.remove == "" && st.sr == nil {
		return st.reply
	}
	if st.res != nil {
		if err := st.res.Apply(); err != nil {
			st.held.replay(c)
			if r, refused := writeAnswer(err); refused {
				return r
			}
			return flaskjson.ServerError(c)
		}
		st.held.replay(c)
		if st.res.Status != 200 {
			return mustJSON(st.res.Status, st.res.Body)
		}
	}
	if st.remove != "" {
		if err := os.Remove(st.remove); err != nil {
			return flaskjson.ServerError(c)
		}
	}
	if st.after != "" {
		c.Info().Print(st.after)
	}
	if err := h.a.Settings.Update(settings.Changes{{Key: "self_route", Value: st.sr}}); err != nil {
		return flaskjson.ServerError(c)
	}
	h.a.NoteKept(c, "", st.keep)
	body := map[string]any{"ok": true}
	for _, note := range st.notes {
		routes.AddWarning(body, note)
	}
	return mustJSON(200, body)
}

func dirWritable(dir string) bool {
	return syscall.Access(dir, 0x2|0x1) == nil
}

func (a *API) selfRoutePost(c *gate.Call, b flaskjson.Body) (*selfRouteState, bool) {
	held := &heldLog{}
	v := flaskjson.Silent(b)
	if settings.Truthy(v) {
		if _, isMap := v.(yamlrt.Map); !isMap {
			return nil, c.RefuseObject()
		}
	}
	data, _ := v.(yamlrt.Map)
	domain, ok1 := bodyText(c, data, "domain", "")
	svcURL, ok2 := bodyText(c, data, "service_url", "")
	router, ok3 := bodyText(c, data, "router_name", defaultSelfRouter)
	ep, ok4 := bodyText(c, data, "entry_point", "")
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return nil, false
	}
	if svcURL == "" {
		svcURL = "http://traefik-manager:5000"
	}
	if router == "" {
		router = defaultSelfRouter
	}
	if ep == "" {
		ep = a.bestEntrypoint(c)
	}
	s, saved, ok := a.selfRouteSetting()
	if !ok {
		return nil, false
	}
	list, ok := configpaths.Current(a.paths())
	if !ok || len(list.Paths) == 0 {
		return nil, false
	}
	if list.DirSet {
		if dir, err := filepath.Abs(list.Dir); err == nil {
			list.Dir = dir
		}
	}
	release, err := a.editTurn(c.Request().Context(), false, "config:local")
	if err != nil {
		return &selfRouteState{held: held, reply: Busy(c, err)}, true
	}
	kept := false
	defer func() {
		if !kept {
			release()
		}
	}()
	refuse := func(r gate.Reply) (*selfRouteState, bool) {
		return &selfRouteState{held: held, reply: r}, true
	}
	if s, ok = a.readableSettings(); !ok {
		return nil, false
	}
	resolver := "cloudflare"
	if rv, has := setting(s, "cert_resolver"); has {
		resolver = settings.PyStr(rv)
	}
	raw, ok := a.rawEnv(c, held)
	if !ok {
		return nil, false
	}
	raw.Budget = routes.NewBudget()
	env := &routes.EditEnv{Raw: raw, Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
	st := &selfRouteState{held: held}
	in := routes.SelfRoute{Domain: domain, ServiceURL: svcURL, CertResolver: resolver, RouterName: router, EntryPoint: ep}
	in.Was, _ = saved["router_name"].(string)
	switch {
	case list.DirSet && domain != "":
		path := filepath.Join(list.Dir, routes.SelfRouteFile)
		if os.MkdirAll(list.Dir, 0o755) != nil {
			return refuse(ownFileStuck(c, "its folder cannot be made"))
		}
		if fi, lerr := os.Lstat(path); lerr == nil && fi.Mode()&fs.ModeSymlink != 0 {
			if os.Remove(path) != nil {
				return refuse(ownFileStuck(c, "it is a link that cannot be removed"))
			}
		} else if lerr == nil && !fi.Mode().IsRegular() {
			return refuse(ownFileStuck(c, "it is not a normal file"))
		}
		st.res, err = routes.WriteSelfRouteFile(env, path, in)
		st.after = "Self-route written to new file: " + path
	case list.DirSet:
		path := filepath.Join(list.Dir, routes.SelfRouteFile)
		fi, lerr := os.Stat(path)
		switch {
		case lerr == nil && fi.Mode().IsRegular():
			if !dirWritable(list.Dir) {
				return refuse(ownFileStuck(c, "it cannot be removed"))
			}
			st.remove = path
			st.after = "Self-route file deleted: " + path
		case lerr == nil:
			return refuse(ownFileStuck(c, "it is not a normal file"))
		case !errors.Is(lerr, fs.ErrNotExist):
			return refuse(ownFileStuck(c, "it cannot be read"))
		}
	case domain != "":
		path := list.Paths[0]
		st.res, err = routes.WriteSelfRouteInto(env, path, in)
		st.after = "Self-route updated in existing config: " + path + " (router: " + router + ")"
	default:
		path := list.Paths[0]
		st.res, err = routes.DeleteSelfRouteFrom(env, path, defaultSelfRouter)
		st.after = "Self-route '" + defaultSelfRouter + "' removed from config: " + path
	}
	if err != nil {
		return nil, false
	}
	if domain != "" {
		st.sr = yamlrt.Map{{Key: "domain", Value: domain}, {Key: "service_url", Value: svcURL}, {Key: "router_name", Value: router}, {Key: "entry_point", Value: ep}}
	} else {
		st.sr = yamlrt.Map{{Key: "domain", Value: ""}, {Key: "service_url", Value: ""}}
	}
	live, hosts := a.KeptWay(c, "")
	if st.res != nil {
		if st.res.Status != 200 {
			st.reply = mustJSON(st.res.Status, st.res.Body)
			st.res, st.sr = nil, nil
			return st, true
		}
		if no := st.res.Preflight(); no != nil {
			return refuse(mustJSON(no.Status, no.Body))
		}
		before, after := st.res.HostTexts(list.Paths)
		if domain != "" {
			st.keep = routes.KeptAfter(c.Request().Context(), before, after, live, router)
		}
		if g := routes.GuardWay(c.Request().Context(), c.T(), before, after, live, hosts, true); g != nil && g.Refused != nil {
			return refuse(WayRefused(c, g.Refused))
		} else if g != nil {
			st.res.UseTexts(g.Texts)
			st.notes = g.Notes(c.T())
		}
	}
	if st.remove != "" {
		before, _ := (&routes.EditResult{}).HostTexts(list.Paths)
		after := slices.DeleteFunc(slices.Clone(before), func(f [2]string) bool { return f[0] == st.remove })
		if g := routes.GuardWay(c.Request().Context(), c.T(), before, after, live, hosts, false); g != nil && g.Refused != nil {
			return refuse(WayRefused(c, g.Refused))
		} else if g != nil {
			st.notes = g.Notes(c.T())
		}
	}
	kept = true
	c.OnDone(release)
	return st, true
}

func ownFileStuck(c *gate.Call, why string) gate.Reply {
	return told(409, &i18n.Spec{ID: "%(file)s was not changed: %(error)s",
		Params: []i18n.Param{{Key: "file", Value: routes.SelfRouteFile}, {Key: "error", Value: &i18n.Spec{ID: why}}}}, c.T())
}
