package agentsapi

import (
	"context"
	"crypto/hmac"
	"encoding/hex"
	"errors"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/confirm"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/secreturl"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type body struct {
	json flaskjson.Body
	conf confirm.Body
}

func (b body) value() any { return flaskjson.Silent(b.json) }

type changeRoute struct {
	a      *API
	action string
	serve  func(c *gate.Call, b body) gate.Reply
}

func (a *API) change(action string, serve func(c *gate.Call, b body) gate.Reply) changeRoute {
	return changeRoute{a: a, action: action, serve: serve}
}

func readBody(c *gate.Call) (body, bool) {
	b, ok := flaskjson.Read(c)
	if !ok {
		return body{}, false
	}
	conf, ok := confirm.ParseBody(c.Request().Header.Get("Content-Type"), c.Body)
	return body{json: b, conf: conf}, ok
}

func (r changeRoute) Prepare(c *gate.Call) bool {
	b, ok := readBody(c)
	c.State = b
	return ok
}

func (r changeRoute) Limits(c *gate.Call) []*gate.Limit {
	return r.a.Confirm.ConfirmLimits(c, c.State.(body).conf)
}

func (r changeRoute) Decide(c *gate.Call) bool { return r.a.lockStore(c) }

func (r changeRoute) Serve(c *gate.Call) gate.Reply {
	if _, err := r.a.Agents.Load(); err != nil {
		r.a.Agents.Note(err)
		return r.a.failed(c, err)
	}
	return r.serve(c, c.State.(body))
}

func (a *API) lockStore(c *gate.Call) bool {
	unlock, ok := a.Agents.Lock()
	if !ok {
		return c.RefuseWith(routesapi.Busy(c, fileio.ErrNoLock))
	}
	c.OnDone(unlock)
	return true
}

func (a *API) failed(c *gate.Call, err error) gate.Reply {
	var r *agentstore.RefusedError
	if errors.As(err, &r) {
		msg := i18n.Render(r.Spec(), c.T())
		return answer(409, map[string]any{"ok": false, "error": msg, "message": msg})
	}
	c.Error().Printf("Could not save the agents: %v", err)
	return flaskjson.ServerError(c)
}

func text(d yamlrt.Map, key string, def any) string {
	v, ok := d.Get(key)
	if !ok {
		v = def
	}
	return settings.PyStrip(settings.PyStr(v))
}

func truthyOr(d yamlrt.Map, key string, def bool) bool {
	v, ok := d.Get(key)
	if !ok {
		return def
	}
	return settings.Truthy(v)
}

func invalidBody(c *gate.Call, ok bool) gate.Reply {
	out := map[string]any{"error": tr(c, "Invalid request body")}
	if ok {
		out["ok"] = false
	}
	return answer(400, out)
}

func urlProblem(c *gate.Call, url string) string {
	value := settings.PyStrip(url)
	if value == "" {
		return tr(c, "Agent URL must not be empty.")
	}
	if !strings.HasPrefix(value, "http://") && !strings.HasPrefix(value, "https://") {
		return tr(c, "Agent URL must start with http:// or https:// - without a scheme the agent cannot be reached.")
	}
	_, rest, _ := strings.Cut(value, "://")
	if rest == "" || strings.HasPrefix(rest, "/") {
		return tr(c, "Agent URL must include a host, for example %(example)s", p("example", "http://10.0.0.5:8090"))
	}
	return ""
}

func uuid4(h string) string {
	b, err := hex.DecodeString(h)
	if err != nil || len(b) != 16 {
		panic("uuid needs 16 random bytes")
	}
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	s := hex.EncodeToString(b)
	return s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:]
}

func isoTime(t time.Time) string {
	t = t.UTC()
	if t.Nanosecond()/1000 == 0 {
		return t.Format("2006-01-02T15:04:05") + "+00:00"
	}
	return t.Format("2006-01-02T15:04:05.000000") + "+00:00"
}

var createFields = []struct {
	key string
	def any
}{
	{"traefik_api_url", "http://traefik:8080"}, {"cert_resolver", ""}, {"config_path", "/app/config"}, {"backup_keep_count", ""},
	{"static_config_path", ""}, {"acme_json_path", ""}, {"acme_writable", false}, {"access_log_path", ""}, {"plugins_dir", ""},
	{"restart_method", ""}, {"traefik_container", "traefik"}, {"docker_host", ""}, {"signal_file_path", ""}, {"crowdsec_lapi_url", ""},
	{"crowdsec_api_key", ""}, {"crowdsec_machine_id", ""}, {"crowdsec_machine_password", ""}, {"crowdsec_client_cert", ""},
	{"crowdsec_client_key", ""}, {"crowdsec_ca_cert", ""}, {"git_backup_enabled", false}, {"git_backup_repo", ""}, {"git_backup_branch", "main"},
	{"git_backup_username", ""}, {"git_backup_token", ""}, {"git_backup_auto_push", true},
	{"git_backup_commit_message", "traefik-manager: {action} at {timestamp}"},
}

func (a *API) create(c *gate.Call, b body) gate.Reply {
	v := b.value()
	d, isMap := v.(yamlrt.Map)
	if settings.Truthy(v) && !isMap {
		return invalidBody(c, false)
	}
	name := agentstore.CleanName(text(d, "name", ""))
	url := agentstore.CleanURL(text(d, "url", ""))
	if name == "" || url == "" {
		return answer(400, map[string]any{"error": tr(c, "name and url are required")})
	}
	if msg := urlProblem(c, url); msg != "" {
		return answer(400, map[string]any{"error": msg})
	}
	if refusal := a.Confirm.Confirm(c, "agent_create", b.conf); refusal != nil {
		return *refusal
	}
	key := a.Random.TokenURLSafe(32)
	method := "manual"
	if text(d, "install_method", "") == "cli" {
		method = "cli"
	}
	fields := yamlrt.Map{{Key: "id", Value: uuid4(a.Random.TokenHex(16))}, {Key: "name", Value: name}, {Key: "url", Value: url},
		{Key: "api_key", Value: key}, {Key: "created_at", Value: isoTime(c.Now())}, {Key: "install_method", Value: method}}
	for _, f := range createFields {
		if flag, isFlag := f.def.(bool); isFlag {
			fields = append(fields, yamlrt.Item{Key: f.key, Value: truthyOr(d, f.key, flag)})
			continue
		}
		value := text(d, f.key, f.def)
		if value == "" && (f.key == "git_backup_branch" || f.key == "git_backup_commit_message") {
			value = f.def.(string)
		}
		fields = append(fields, yamlrt.Item{Key: f.key, Value: value})
	}
	agent := agentstore.New(fields)
	agents, err := a.Agents.Load()
	if err == nil {
		err = a.Agents.Save(append(agents, agent))
	}
	if err != nil {
		return a.failed(c, err)
	}
	return withKey(agent, key)
}

func withKey(agent agentstore.Agent, key string) gate.Reply {
	out := redacted(agent)
	out["api_key_raw"] = key
	return answer(200, map[string]any{"ok": true, "agent": out})
}

func (a *API) rotateKey(c *gate.Call, b body) gate.Reply {
	id, ok := pathID(c, "/rotate-key")
	agents, err := a.Agents.Load()
	if err != nil {
		return a.failed(c, err)
	}
	target := agentstore.ByID(agents, id)
	if !ok || target == nil {
		return notFound(c)
	}
	if refusal := a.Confirm.Confirm(c, "agent_rotate_key", b.conf); refusal != nil {
		return *refusal
	}
	key := a.Random.TokenURLSafe(32)
	target.Set("api_key", key)
	if err := a.Agents.Save(agents); err != nil {
		return a.failed(c, err)
	}
	return withKey(*target, key)
}

func (a *API) countdown(c *gate.Call, id string, b body) *gate.Reply {
	s := a.Settings.Load()
	if s == nil {
		return nil
	}
	v, _ := s.Get("managed_middlewares")
	ledger, _ := v.(yamlrt.Map)
	until := routes.Waiting(ledger)[id]
	ag := a.find(id)
	if until == 0 || ag == nil {
		return nil
	}
	resp, err := a.Reach.Send(c.Request().Context(), &reach.Request{Method: "GET", URL: ag.URL + "/health", Timeout: healthTimeout, Open: true, NoBody: true, Strong: ag.Strong})
	away := err != nil || resp.Status != 200
	d, _ := b.value().(yamlrt.Map)
	if force, _ := d.Get("force"); away && force == true {
		return nil
	}
	left := max(1, until-c.Now().Unix())
	text := tr(c, "A change to post-quantum only still waits for an answer on this agent, %(seconds)s seconds at most. Answer it in TLS Options, or remove the agent afterwards", p("seconds", left))
	if away {
		text = tr(c, "A change to post-quantum only still waits for an answer on this agent, and the agent does not answer. If you remove it now, Traefik Manager cannot take the change back, and older devices may stay refused there")
	}
	r := answer(409, map[string]any{"ok": false, "code": "pq_waiting", "error": text, "message": text, "seconds": left, "may_force": away})
	return &r
}

func (a *API) remove(c *gate.Call, b body) gate.Reply {
	if id, ok := pathID(c, ""); ok {
		if no := a.countdown(c, id, b); no != nil {
			return *no
		}
	}
	if refusal := a.Confirm.Confirm(c, "agent_delete", b.conf); refusal != nil {
		return *refusal
	}
	id, _ := pathID(c, "")
	agents, err := a.Agents.Load()
	if err != nil {
		return a.failed(c, err)
	}
	kept := agents[:0:0]
	for _, ag := range agents {
		if v, isText := ag.Get("id").(string); !isText || v != id {
			kept = append(kept, ag)
		}
	}
	done := answer(200, map[string]any{"ok": true})
	if len(kept) == len(agents) {
		return done
	}
	if err := a.Agents.Save(kept); err != nil {
		return a.failed(c, err)
	}
	if a.RemoveClone != nil {
		if err := a.RemoveClone(context.WithoutCancel(c.Request().Context()), id); err != nil {
			c.Error().Printf("Could not remove the git clone for agent %s: %v", id, err)
		}
	}
	if err := a.forget(id); err != nil {
		c.Error().Printf("Could not remove the settings of agent %s: %v", id, err)
		return flaskjson.ServerError(c)
	}
	return done
}

func (a *API) forget(id string) error {
	unlock, ok := fileio.StrictEditLock(a.Settings.Path, "config:agent:"+id)
	if !ok {
		return errors.New("its edit lock cannot be used")
	}
	defer unlock()
	prefix := "agent_" + id + "::"
	_, err := a.Settings.Modify(func(s yamlrt.Map) settings.Changes {
		out, changed := settings.Changes{}, false
		for _, key := range []string{"disabled_routes", "managed_middlewares"} {
			v, _ := s.Get(key)
			m, _ := v.(yamlrt.Map)
			kept := yamlrt.Map{}
			for _, it := range m {
				if strings.HasPrefix(it.Key, prefix) {
					changed = true
				} else {
					kept = append(kept, it)
				}
			}
			out = append(out, yamlrt.Item{Key: key, Value: kept})
		}
		if !changed {
			return nil
		}
		return out
	})
	return err
}

type updateRoute struct{ a *API }

func (r updateRoute) Prepare(c *gate.Call) bool {
	b, ok := flaskjson.Read(c)
	c.State = body{json: b}
	return ok
}

const wrongKey = "agent-key"

func (r updateRoute) Limits(c *gate.Call) []*gate.Limit {
	d, _ := c.State.(body).value().(yamlrt.Map)
	id, _ := pathID(c, "")
	return []*gate.Limit{{
		Limit: ratelimit.Limit{Value: "10 per hour", Scope: "agent-key-failures", Shared: true,
			Key:    func() string { return c.Remote() + "/" + id },
			Exempt: func() bool { return !truthyOr(d, "current_api_key", false) }},
		Deduct:  func(reply gate.Reply) bool { return reply.Failure == wrongKey },
		Message: func(c *gate.Call) string { return tr(c, "Too many wrong agent API keys. Try again later.") },
	}}
}

func (r updateRoute) Decide(c *gate.Call) bool { return r.a.lockStore(c) }

func refuse(c *gate.Call, msg string) gate.Reply {
	return answer(400, map[string]any{"ok": false, "error": msg})
}

var updatable = []string{
	"name", "url", "traefik_api_url", "traefik_insecure_skip_verify", "cert_resolver", "config_path", "static_config_path", "acme_json_path",
	"acme_writable", "access_log_path", "plugins_dir", "backup_dir", "backup_keep_count", "restart_method", "traefik_container", "docker_host",
	"signal_file_path", "crowdsec_lapi_url", "crowdsec_machine_id", "crowdsec_client_cert", "crowdsec_client_key", "crowdsec_ca_cert",
	"git_backup_enabled", "git_backup_repo", "git_backup_branch", "git_backup_username", "git_backup_auto_push", "git_backup_commit_message",
	"tma_port", "tma_rate_limit", "domains", "git_host_backup", "git_host_branch", "traefik_api_user", "install_method",
}

func set(d yamlrt.Map, key string, v any) yamlrt.Map {
	for i := range d {
		if d[i].Key == key {
			d[i].Value = v
			return d
		}
	}
	return append(d, yamlrt.Item{Key: key, Value: v})
}

func sent(d yamlrt.Map, key string) bool {
	v, ok := d.Get(key)
	if !ok {
		return false
	}
	s := settings.PyStr(v)
	return s != "" && s != "***"
}

func (r updateRoute) Serve(c *gate.Call) gate.Reply {
	a := r.a
	agents, err := a.Agents.Load()
	if err != nil {
		a.Agents.Note(err)
		return a.failed(c, err)
	}
	v := c.State.(body).value()
	d, isMap := v.(yamlrt.Map)
	if v != nil && !isMap {
		return invalidBody(c, true)
	}
	d = append(yamlrt.Map(nil), d...)
	id, _ := pathID(c, "")
	if _, ok := d.Get("url"); ok {
		if msg := urlProblem(c, text(d, "url", "")); msg != "" {
			return refuse(c, msg)
		}
		d = set(d, "url", agentstore.CleanURL(text(d, "url", "")))
	}
	if _, ok := d.Get("name"); ok {
		name := agentstore.CleanName(text(d, "name", ""))
		if name == "" {
			return refuse(c, tr(c, "Name must not be empty."))
		}
		d = set(d, "name", name)
	}
	target := agentstore.ByID(agents, id)
	if target != nil {
		if refusal := a.urlChange(c, *target, d); refusal != nil {
			return *refusal
		}
		for _, key := range credentialURLs {
			given, isText := yamlText(d, key)
			if !isText {
				continue
			}
			stored := target.Text(key)
			kept, partial := secreturl.Kept(given, stored, secreturl.MaskCredentials(stored))
			if partial {
				return refuse(c, tr(c, "Type the full URL, or leave the masked one unchanged"))
			}
			d = set(d, key, kept)
		}
		var moved bool
		if d, moved = secretsMoved(target, d); moved {
			return refuse(c, tr(c, "Re-enter the Traefik API password when changing the API URL"))
		}
	}
	link, refusal := linkChange(c, target, d)
	if refusal != nil {
		return *refusal
	}
	d, refusal = a.branches(c, id, target, agents, d)
	if refusal != nil {
		return *refusal
	}
	if target == nil {
		return notFound(c)
	}
	done := map[string]any{"ok": true}
	if link != nil && *link == "" {
		decided, note, weaker := a.lookFirst(c, *target, text(d, "url", ""))
		if weaker != "" {
			return answer(409, map[string]any{"ok": false, "code": "weaker_link", "error": weaker, "message": weaker})
		}
		if *link = decided; note != "" {
			done["pq_link"], done["link_note"] = decided, note
		}
	}
	apply(target, d)
	if link != nil {
		target.Set(agentstore.Link, *link)
	}
	if err := a.Agents.Save(agents); err != nil {
		return a.failed(c, err)
	}
	return answer(200, done)
}

func linkChange(c *gate.Call, target *agentstore.Agent, d yamlrt.Map) (*string, *gate.Reply) {
	if target == nil {
		return nil, nil
	}
	address, moved := target.Text("url"), false
	if url, ok := yamlText(d, "url"); ok && url != agentstore.CleanURL(address) {
		address, moved = url, true
	}
	v, sent := d.Get(agentstore.Link)
	link := agentstore.LinkOf(v)
	switch {
	case sent && link == "":
		r := refuse(c, tr(c, "Invalid value for %(field)s", p("field", agentstore.Link)))
		return nil, &r
	case link == agentstore.LinkStrong && !strings.HasPrefix(address, "https://"):
		r := refuse(c, tr(c, "Post-quantum only needs an HTTPS address. Traefik Manager cannot judge the network below an HTTP address"))
		return nil, &r
	case sent || moved:
		return &link, nil
	}
	return nil, nil
}

func (a *API) lookFirst(c *gate.Call, old agentstore.Agent, url string) (link, note, weaker string) {
	strong := old.Text(agentstore.Link) == agentstore.LinkStrong
	if !strings.HasPrefix(url, "https://") {
		if strong {
			return "", "", tr(c, "The new address uses HTTP, so Traefik Manager cannot tell whether the key of this agent is protected on the way")
		}
		return "", "", ""
	}
	link, offers := a.judgeLink(c.Request().Context(), url)
	switch {
	case link == agentstore.LinkStrong, strong && offers:
		return agentstore.LinkStrong, tr(c, "The new address offers post-quantum encryption, so the key of this agent is only sent over it"), ""
	case link == agentstore.LinkAny && strong:
		return "", "", tr(c, "The new address does not offer post-quantum encryption, or the agent is older than version 2. The key of this agent is then sent over encryption that can be recorded now and broken later")
	case link == agentstore.LinkAny:
		return link, tr(c, "The new address does not offer post-quantum encryption, or the agent is older than version 2. So this agent also accepts older encryption"), ""
	case strong:
		return agentstore.LinkStrong, tr(c, "The new address did not answer. The key of this agent is still only sent over post-quantum encryption"), ""
	}
	return "", tr(c, "The new address did not answer. Traefik Manager looks at it again by itself"), ""
}

func yamlText(d yamlrt.Map, key string) (string, bool) {
	v, _ := d.Get(key)
	s, ok := v.(string)
	return s, ok
}

func (a *API) urlChange(c *gate.Call, target agentstore.Agent, d yamlrt.Map) *gate.Reply {
	url, ok := yamlText(d, "url")
	if !ok || url == agentstore.CleanURL(target.Text("url")) {
		return nil
	}
	given := ""
	if truthyOr(d, "current_api_key", false) {
		given = text(d, "current_api_key", "")
	}
	if given == "" {
		r := answer(403, map[string]any{"ok": false, "code": "agent_key_required", "error": tr(c, "Enter the current agent API key to change the URL.")})
		return &r
	}
	stored := settings.PyStrip(target.Text("api_key"))
	if stored == "" || !hmac.Equal([]byte(given), []byte(stored)) {
		c.Warn().Printf("Agent URL change refused for %s, the agent key does not match", c.Remote())
		r := answer(403, map[string]any{"ok": false, "code": "agent_key_invalid", "error": tr(c, "The agent API key is incorrect.")})
		r.Failure = wrongKey
		return &r
	}
	return nil
}

func secretsMoved(target *agentstore.Agent, d yamlrt.Map) (yamlrt.Map, bool) {
	if v, ok := d.Get("traefik_api_url"); ok && !sent(d, "traefik_api_password") && target.Truthy("traefik_api_password") &&
		settings.PyStrip(settings.PyStr(v)) != "" && !secreturl.SameAPIOrigin(settings.PyStr(v), target.Text("traefik_api_url")) {
		return d, true
	}
	if v, ok := d.Get("crowdsec_lapi_url"); ok {
		for _, secret := range []string{"crowdsec_api_key", "crowdsec_machine_password"} {
			if secreturl.SecretMoved(sent(d, secret), target.HasSecret(secret), settings.PyStr(v), target.Text("crowdsec_lapi_url")) {
				d = set(d, secret, "")
				target.Set(secret, "")
			}
		}
	}
	if v, ok := d.Get("git_backup_repo"); ok {
		repo := settings.PyStr(v)
		if !sent(d, "git_backup_token") && target.HasSecret("git_backup_token") && settings.PyStrip(repo) != "" &&
			!secreturl.SameGitRemote(repo, target.Text("git_backup_repo")) {
			target.Set("git_backup_token", "")
		}
	}
	return d, false
}

func (a *API) branches(c *gate.Call, id string, target *agentstore.Agent, agents []agentstore.Agent, d yamlrt.Map) (yamlrt.Map, *gate.Reply) {
	old := agentstore.Agent{}
	if target != nil {
		old = *target
	}
	_, named := d.Get("name")
	branchValue, branchSent := d.Get("git_host_branch")
	renames := named && old.Truthy("git_host_backup") && settings.PyStrip(old.Text("git_host_branch")) == ""
	if !branchSent && !truthyOr(d, "git_host_backup", false) && !renames {
		return d, nil
	}
	name := old.Text("name")
	if named {
		name = text(d, "name", "")
	}
	branch := settings.PyStrip(old.Text("git_host_branch"))
	if branchSent {
		branch = settings.PyStrip(settings.PyStr(branchValue))
	}
	if branch == "" {
		branch = gitbackup.AgentBranch("", name, old.Text("id"))
	}
	branch = gitbackup.SafeBranch(branch)
	if truthyOr(d, "git_host_backup", old.Truthy("git_host_backup")) {
		host := "main"
		if s := a.Settings.Load(); s != nil {
			if v, ok := s.Get("git_backup_branch"); ok {
				host = settings.PyStr(v)
			}
		}
		if branch == gitbackup.SafeBranch(host) {
			r := refuse(c, tr(c, `Branch "%(branch)s" is used by the Host - each server needs its own branch`, p("branch", branch)))
			return d, &r
		}
		for _, other := range agents {
			if other.Text("id") != id && other.Truthy("git_host_backup") &&
				gitbackup.AgentBranch(other.Text("git_host_branch"), other.Text("name"), other.Text("id")) == branch {
				r := refuse(c, tr(c, `Branch "%(branch)s" is already used by agent "%(name)s"`, p("branch", branch), p("name", other.Text("name"))))
				return d, &r
			}
		}
	}
	if branchSent {
		d = set(d, "git_host_branch", branch)
	}
	return d, nil
}

func apply(target *agentstore.Agent, d yamlrt.Map) {
	for _, f := range updatable {
		if v, ok := d.Get(f); ok {
			target.Set(f, v)
		}
	}
	if v, ok := d.Get("domains"); ok {
		target.Set("domains", settings.ParseDomains(v))
	}
	if v, ok := d.Get("visible_tabs"); ok {
		target.Set("visible_tabs", settings.SanitizeVisibleTabs(v))
	}
	for _, f := range []string{"traefik_api_password", "crowdsec_api_key", "crowdsec_machine_password", "git_backup_token"} {
		if v, ok := d.Get(f); ok && v != "" && v != "***" {
			target.Set(f, settings.PyStr(v))
		}
	}
}
