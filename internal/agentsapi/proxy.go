package agentsapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/agenterrors"
	"github.com/chr0nzz/traefik-manager/internal/agentproxy"
	"github.com/chr0nzz/traefik-manager/internal/confirm"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	proxyBase      = "/api/agents/proxy/"
	maxProxyBody   = 16 << 20
	maxProxyAnswer = 32 << 20
	maxWriteAnswer = 4 << 20
	maxShownBudget = 96 << 20
)

var (
	passedHeaders = []string{"X-CS-Stale", "X-CS-Alert-Limit", "X-CS-Alert-Capped"}
	pushedPaths   = []string{"/api/configs", "/api/routes", "/api/middlewares", "/api/static", "/api/restore/", "/api/backup/"}
)

type proxyRoute struct{ a *API }

type proxied struct {
	conf   confirm.Body
	value  any
	raw    []byte
	json   bool
	agent  *agentcfg.Agent
	path   string
	target agentproxy.Target
	after  func()
	warned []*i18n.Spec

	unchecked string
	version   func() string
}

func (r proxyRoute) SignedInBodyLimit() int { return maxProxyBody }

func withoutConfirm(v any) any {
	m, ok := v.(yamlrt.Map)
	if !ok {
		return v
	}
	out := yamlrt.Map{}
	for _, it := range m {
		if it.Key != "confirm_password" && it.Key != "confirm_otp" {
			out = append(out, it)
		}
	}
	return out
}

func isForm(ctype string) bool {
	kind, _, _ := strings.Cut(ctype, ";")
	kind = strings.ToLower(strings.TrimSpace(kind))
	return kind == "multipart/form-data" || kind == "application/x-www-form-urlencoded"
}

func (r proxyRoute) Prepare(c *gate.Call) bool {
	ctype := c.Request().Header.Get("Content-Type")
	st := &proxied{}
	c.State = st
	conf, ok := confirm.ParseBody(ctype, c.Body)
	if !ok {
		flaskjson.Read(c)
		return false
	}
	st.conf = conf
	switch {
	case flaskjson.IsJSON(ctype):
		b, ok := flaskjson.Read(c)
		if !ok {
			return false
		}
		if b.Parsed && b.Value != nil {
			st.value, st.json = withoutConfirm(b.Value), true
			st.raw = []byte(notify.PyJSONDump(st.value))
		}
	case strings.Contains(ctype, "json"), isForm(ctype), len(c.Body) == 0:
	default:
		st.raw = c.Body
	}
	return true
}

func (r proxyRoute) Limits(c *gate.Call) []*gate.Limit {
	return r.a.Confirm.ConfirmLimits(c, c.State.(*proxied).conf)
}

func (r proxyRoute) Decide(c *gate.Call) bool {
	st := c.State.(*proxied)
	rest, ok := strings.CutPrefix(c.Path(), proxyBase)
	id, path, found := strings.Cut(rest, "/")
	if !ok || !found || id == "" {
		return c.RefuseWith(gate.NotFound())
	}
	if path == "" || strings.ContainsAny(path, "\r\n") {
		return c.RefuseWith(gate.NotFound())
	}
	st.agent = r.a.find(id)
	if st.agent == nil {
		return true
	}
	st.path = "/api/" + strings.TrimLeft(path, "/")
	if st.target, ok = agentproxy.Prepare(st.agent.URL, st.path, c.Request().URL.RawQuery); !ok || !reach.Usable(st.agent.URL) {
		return c.RefuseWith(agentcfg.Unreachable(c, &i18n.Spec{ID: "Invalid URL"}))
	}
	method := methodOf(c)
	if st.target.LeavesAPI(st.path) || method == http.MethodGet {
		return true
	}
	if method == http.MethodPost && st.path == "/api/static" {
		r.a.checkStatic(st)
	}
	c.OnDone(func() {
		if st.after != nil {
			st.after()
		}
	})
	st.version = r.a.versionOnce(c, st)
	if st.target.ChangesConfig() && !st.target.Restart() {
		if method == http.MethodPost && len(st.sentCurves()) > 0 {
			st.version()
		}
		unlock, err := fileio.EditLockWithin(c.Request().Context(), r.a.Settings.Path, "config:agent:"+st.agent.ID, routesapi.EditWait)
		if err != nil {
			return c.RefuseWith(routesapi.Busy(c, err))
		}
		c.OnDone(unlock)
	}
	return true
}

func methodOf(c *gate.Call) string {
	if c.Request().Method == http.MethodHead {
		return http.MethodGet
	}
	return c.Request().Method
}

func (r proxyRoute) Serve(c *gate.Call) gate.Reply {
	a, st, method := r.a, c.State.(*proxied), methodOf(c)
	if st.agent == nil {
		return notFound(c)
	}
	if st.target.LeavesAPI(st.path) {
		c.Warn().Printf("Agent proxy path refused from %s", c.Remote())
		return refuse(c, tr(c, "Invalid agent path"))
	}
	if st.target.AgentKeys() {
		if c.IsAPIKey() {
			c.Warn().Printf("API key request for agent keys refused from %s", c.Remote())
			return answer(403, map[string]any{"ok": false, "error": tr(c, "API keys cannot manage agent keys. Use the web interface.")})
		}
		if method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch {
			if refusal := a.Confirm.Confirm(c, "agent_key_create", st.conf); refusal != nil {
				return *refusal
			}
		}
	}
	scope := traefikctl.AgentScope(st.agent.ID)
	certs := method == http.MethodPost && st.target.CertChange()
	var slot *traefikctl.Slot
	if certs || method == http.MethodPost && st.target.Restart() {
		var wait int64
		if slot, wait = a.Limits.Take(c.Remote(), scope, traefikctl.Now(c)); wait > 0 {
			return traefikctl.Refusal(c, wait)
		}
	}
	ctx := c.Request().Context()
	if method != http.MethodGet {
		ctx = context.WithoutCancel(ctx)
	}
	if r := a.atFile(ctx, c, st, method); r != nil {
		a.Limits.GiveBack(slot)
		return *r
	}
	named := st.routeType(c, method)
	if _, raw := st.target.RawRoute(); raw && method == http.MethodPost {
		if r := a.guardSave(ctx, c, st, named); r != nil {
			return *r
		}
	}
	if method == http.MethodPost && st.target.ConfigFiles() {
		if r := a.guardFile(ctx, c, st); r != nil {
			a.Limits.GiveBack(slot)
			return *r
		}
	}
	if method == http.MethodPost {
		if r := a.guardCurves(ctx, c, st); r != nil {
			a.Limits.GiveBack(slot)
			return *r
		}
	}
	way := a.keptWay(ctx, c, st, method)
	var notes []string
	whole := way != nil && method == http.MethodPost && st.target.ConfigFiles()
	if whole {
		var no *gate.Reply
		if notes, no = a.guardWrite(ctx, c, st, way); no != nil {
			a.Limits.GiveBack(slot)
			return *no
		}
	}
	req := st.agent.Request(method, "", st.raw)
	req.URL, req.MaxBody = st.target.URL, maxProxyAnswer
	if method != http.MethodGet {
		req.MaxBody = maxWriteAnswer
	}
	if !st.json {
		delete(req.Header, "Content-Type")
	}
	send := a.Reach.Send
	if method == http.MethodGet && st.target.AccessLog() {
		send = func(ctx context.Context, req *reach.Request) (*reach.Response, error) {
			resp, release, err := a.logs.send(ctx, a.Reach, st.agent.ID, req)
			c.OnDone(release)
			return resp, err
		}
	}
	resp, err := send(ctx, req)
	if errors.Is(err, reach.ErrBusy) {
		return routesapi.Busy(c, err)
	}
	if err != nil {
		a.Limits.GiveBack(slot)
		return sendFailed(c, st.agent, err, tr(c, "Cannot reach agent - check URL and network"))
	}
	if isRedirect(resp) {
		a.Limits.GiveBack(slot)
		return answer(502, map[string]any{"error": i18n.Render(agentcfg.RedirectSpec(resp.Status), c.T())})
	}
	if resp.Status < 200 || resp.Status > 599 {
		a.Limits.GiveBack(slot)
		return answer(502, map[string]any{"ok": false, "error": tr(c, "the agent answered HTTP %(status)s", p("status", int64(resp.Status)))})
	}
	if r := a.guardRead(ctx, c, st, method, resp); r != nil {
		return *r
	}
	if r := a.countForOldAgent(ctx, c, st, method, resp); r != nil {
		return *r
	}
	if named != "" && method == http.MethodGet && otherRoute(resp, named) {
		return typeUnsupported(c, st)
	}
	if whole && resp.Status < 400 {
		a.addNotes(resp, notes)
	} else if way != nil && !whole {
		if r := a.guardWritten(ctx, c, st, way, resp); r != nil {
			return *r
		}
	}
	if way != nil && resp.Status < 400 && a.NoteKept != nil {
		a.NoteKept(c, st.agent.ID, way.keep)
	}
	a.countRestart(c, method, scope, slot, certs, resp)
	if a.AutoPush != nil && resp.Status < 400 && method != http.MethodGet && method != http.MethodPatch && pushes(st.path) {
		st.after = func() { a.AutoPush(st.agent.ID, "config change") }
	}
	return a.passOn(c, st, resp)
}

func pushes(path string) bool {
	if strings.HasPrefix(path, "/api/backup/git") {
		return false
	}
	for _, p := range pushedPaths {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

func topFlag(body []byte, name string) bool {
	if !bytes.Contains(body, []byte(name)) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if open, err := dec.Token(); err != nil || open != json.Delim('{') {
		return false
	}
	found := false
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return false
		}
		value, err := dec.Token()
		if err != nil {
			return false
		}
		if key == name {
			found = value == true
		}
		for open := 0; ; {
			switch value {
			case json.Delim('{'), json.Delim('['):
				open++
			case json.Delim('}'), json.Delim(']'):
				open--
			}
			if open == 0 {
				break
			}
			if value, err = dec.Token(); err != nil {
				return false
			}
		}
	}
	if _, err := dec.Token(); err != nil {
		return false
	}
	_, err := dec.Token()
	return found && err == io.EOF
}

func decoded(body []byte) (yamlrt.Map, bool) {
	if !agentcfg.Charge(routes.NewBudgetOf(maxShownBudget), body) {
		return nil, false
	}
	v, ok := agentcfg.DecodeJSON(body)
	m, isMap := v.(yamlrt.Map)
	return m, ok && isMap
}

func (a *API) countRestart(c *gate.Call, method, scope string, slot *traefikctl.Slot, certs bool, resp *reach.Response) {
	restarted := func() bool { return topFlag(resp.Body, "restarted") }
	switch {
	case slot != nil && (certs && !restarted() || !certs && resp.Status >= 400):
		a.Limits.GiveBack(slot)
	case slot == nil && method != http.MethodGet && restarted():
		a.Limits.Note(c.Remote(), scope)
	}
}

func isJSONAnswer(resp *reach.Response) bool {
	kind, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
	return len(resp.Body) == 0 || strings.ToLower(strings.TrimSpace(kind)) == "application/json" || json.Valid(resp.Body)
}

func (a *API) passOn(c *gate.Call, st *proxied, resp *reach.Response) gate.Reply {
	if !isJSONAnswer(resp) {
		c.Warn().Printf("Agent %s answered without JSON (HTTP %d)", st.agent.Name, resp.Status)
		status := http.StatusBadGateway
		if resp.Status >= 400 {
			status = resp.Status
		}
		return answer(status, map[string]any{"ok": false, "error": tr(c, "the agent answered HTTP %(status)s", p("status", int64(resp.Status)))})
	}
	body := localized(c, resp.Body)
	if c.Request().Method == http.MethodPost && resp.Status < 400 {
		body = withWarnings(c, body, st)
	}
	reply := gate.Reply{Status: resp.Status, Ctype: "application/json", Body: body, Header: http.Header{}}
	for _, name := range passedHeaders {
		if v, ok := resp.Header[http.CanonicalHeaderKey(name)]; ok && len(v) > 0 {
			reply.Header.Set(name, v[0])
		}
	}
	return reply
}

func localized(c *gate.Call, body []byte) []byte {
	if c.T() == i18n.Null || !bytes.Contains(body, []byte(`"code"`)) && !bytes.Contains(body, []byte(`"reason_code"`)) {
		return body
	}
	m, ok := decoded(body)
	if !ok {
		return body
	}
	out := agenterrors.Localize(m, c.T())
	for _, k := range []string{"error", "reason", "unreadable"} {
		was, _ := m.Get(k)
		if now, _ := out.Get(k); now != nil && !reflect.DeepEqual(was, now) {
			return []byte(notify.PyJSONDump(out))
		}
	}
	return body
}

func (a *API) checkStatic(st *proxied) {
	sent, _ := st.value.(yamlrt.Map)
	if content, isText := yamlText(sent, "content"); isText {
		st.warned, _ = a.StaticWarnings(content)
	}
}

func withWarnings(c *gate.Call, body []byte, st *proxied) []byte {
	if len(st.warned) == 0 && st.unchecked == "" {
		return body
	}
	reply, ok := decoded(body)
	if done, _ := reply.Get("ok"); !ok || done != true {
		return body
	}
	list := make([]any, len(st.warned))
	for i, w := range st.warned {
		list[i] = i18n.Render(w, c.T())
	}
	if st.unchecked != "" {
		list = append(list, st.unchecked)
	}
	return []byte(notify.PyJSONDump(set(reply, "warnings", list)))
}
