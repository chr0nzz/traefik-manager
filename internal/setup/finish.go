package setup

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode"

	"github.com/chr0nzz/traefik-manager/internal/channels"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/signin"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type answers struct {
	form     gate.Form
	domains  []any
	resolver string
	apiURL   string
	password string
	route    routes.SelfRoute
	channel  yamlrt.Map
}

func (n answers) field(name string) string { return settings.PyStrip(n.form.Get(name)) }

func or(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func (a *API) read(c *gate.Call, f gate.Form) answers {
	n := answers{form: f, password: f.Get("password")}
	n.domains = settings.ParseDomains(n.field("domains"))
	n.apiURL = n.field("traefik_api_url")
	if r := n.field("cert_resolver"); pyurl.PyLower(r) != "none" {
		n.resolver = r
	}
	n.route = routes.SelfRoute{Domain: n.field("self_route_domain"), ServiceURL: or(n.field("self_route_service"), defaultService),
		CertResolver: n.resolver, EntryPoint: n.field("self_route_entry_point")}
	if n.route.EntryPoint == "" {
		n.route.EntryPoint = a.Routes.BestEntrypoint(c)
	}
	n.channel = channels.Blank("")
	kind := pyurl.PyLower(n.field("notify_kind"))
	n.set("kind", kind)
	if kind != "" {
		n.set("name", strings.ToUpper(kind[:1])+kind[1:])
	}
	for _, k := range channelFields {
		n.set(k, n.field("notify_"+k))
	}
	return n
}

var channelFields = []string{"url", "token", "token2", "username", "password"}

func (n answers) set(key string, v any) {
	for i := range n.channel {
		if n.channel[i].Key == key {
			n.channel[i].Value = v
		}
	}
}

func (n answers) wantsChannel() bool {
	for _, k := range channelFields {
		if on(n.channel, k) {
			return true
		}
	}
	return false
}

func knownKind(kind string) bool {
	for _, k := range settings.ChannelKinds {
		if k == kind {
			return true
		}
	}
	return false
}

func (a *API) problem(c *gate.Call, s yamlrt.Map, n answers) string {
	t := c.T()
	switch {
	case len(n.domains) == 0:
		return t.Gettext("Enter at least one domain.")
	case n.apiURL == "":
		return t.Gettext("Enter the Traefik API URL.")
	case a.Settings.SafeAPIURL(n.apiURL) == "":
		return t.Gettext("Traefik API URL must start with http:// or https://")
	}
	if !temporary(s) {
		if message := signin.PasswordError(t, n.password); message != "" {
			return message
		}
		if n.password != n.form.Get("confirm") {
			return t.Gettext("Passwords do not match.")
		}
	}
	if n.wantsChannel() {
		if !knownKind(text(n.channel, "kind")) {
			return t.Gettext("Choose a notification destination.")
		}
		if len(notify.MissingFields(n.channel)) > 0 {
			return t.Gettext("Complete every notification field, or clear them to skip notifications.")
		}
	}
	if r := n.route; r.Domain != "" && !(plainValue(r.Domain) && plainValue(r.ServiceURL) && plainValue(r.EntryPoint)) {
		return i18n.Render(&i18n.Spec{ID: "A name cannot contain any of these characters: %(chars)s",
			Params: []i18n.Param{{Key: "chars", Value: "` { }"}}}, t)
	}
	return ""
}

func plainValue(v string) bool {
	return !strings.ContainsAny(v, "`{}") && strings.IndexFunc(v, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	}) < 0
}

func visibleTabs(raw string) yamlrt.Map {
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.UseNumber()
	v, err := flaskjson.DecodeValue(dec)
	if err == nil {
		if _, err := dec.Token(); err != io.EOF {
			v = nil
		}
	}
	sent, _ := v.(yamlrt.Map)
	out := yamlrt.Map{}
	for _, tab := range settings.OptionalTabs {
		out = append(out, yamlrt.Item{Key: tab, Value: on(sent, tab)})
	}
	return out
}

func (a *API) changes(c *gate.Call, now yamlrt.Map, n answers, hash string) settings.Changes {
	route := yamlrt.Map{{Key: "domain", Value: ""}, {Key: "service_url", Value: ""}}
	if n.route.Domain != "" {
		route = yamlrt.Map{{Key: "domain", Value: n.route.Domain}, {Key: "service_url", Value: n.route.ServiceURL},
			{Key: "entry_point", Value: n.route.EntryPoint}}
	}
	out := settings.Changes{
		{Key: "domains", Value: n.domains},
		{Key: "cert_resolver", Value: n.resolver},
		{Key: "traefik_api_url", Value: n.apiURL},
		{Key: "traefik_api_user", Value: n.field("traefik_api_user")},
		{Key: "traefik_api_password", Value: n.form.Get("traefik_api_password")},
		{Key: "auth_enabled", Value: true},
		{Key: "password_hash", Value: hash},
		{Key: "visible_tabs", Value: visibleTabs(n.form.Get("visible_tabs"))},
		{Key: "must_change_password", Value: on(now, "must_change_password")},
		{Key: "setup_complete", Value: true},
		{Key: "self_route", Value: route},
	}
	add := func(k string, v any) { out = append(out, yamlrt.Item{Key: k, Value: v}) }
	if n.field("crowdsec_lapi_url") != "" {
		for _, k := range []string{"crowdsec_lapi_url", "crowdsec_api_key", "crowdsec_machine_id", "crowdsec_machine_password"} {
			add(k, n.field(k))
		}
	}
	if repo := n.field("git_backup_repo"); repo != "" {
		add("git_backup_enabled", true)
		add("git_backup_repo", repo)
		add("git_backup_branch", or(n.field("git_backup_branch"), "main"))
		add("git_backup_username", n.field("git_backup_username"))
		add("git_backup_token", n.field("git_backup_token"))
		add("git_backup_auto_push", n.form.Get("git_backup_auto_push") == "on")
	}
	if n.wantsChannel() {
		n.set("id", "ch_"+a.Random.TokenHex(4))
		list, _ := get(now, "notification_channels").([]any)
		add("notification_channels", append(append([]any{}, list...), n.channel))
	}
	if n.form.Get("geoip_enabled") == "on" {
		add("geoip_enabled", true)
	}
	switch theme := pyurl.PyLower(n.field("default_theme")); theme {
	case "dark", "light", "system":
		add("default_theme", theme)
	}
	if tag, sent := n.form.Lookup("default_language"); sent {
		add("default_language", c.Catalogs().Normalize(tag))
	}
	return out
}

func (a *API) finish(c *gate.Call, v *visit) gate.Reply {
	s := v.seen
	if refusal := c.CSRFRefusal(); refusal != nil {
		return *refusal
	}
	n := a.read(c, v.form)
	if message := a.problem(c, s, n); message != "" {
		return a.wizardPage(c, s, message)
	}
	hash := text(s, "password_hash")
	if !temporary(s) {
		made, err := hashPassword(n.password)
		if err != nil {
			return flaskjson.ServerError(c)
		}
		hash = made
	}
	message, saved, err := a.save(c, s, n, hash)
	switch {
	case err != nil:
		c.Error().Printf("Setup from %s could not be saved: %v", c.Remote(), err)
		return flaskjson.ServerError(c)
	case message != "":
		return a.wizardPage(c, s, message)
	case !saved:
		return tooLate(c)
	}
	c.Info().Printf("Setup wizard completed from %s", c.Remote())
	if temporary(s) {
		return signin.RedirectTo(c, "force_change_password")
	}
	if err := a.Start(c, signin.Start{Epoch: signin.Epoch(s), Remember: true, Quiet: true}); err != nil {
		return flaskjson.ServerError(c)
	}
	return signin.RedirectTo(c, "index")
}

func (a *API) save(c *gate.Call, seen yamlrt.Map, n answers, hash string) (message string, saved bool, err error) {
	if n.route.Domain != "" {
		release, ok := a.Routes.HoldEdits(c)
		if !ok {
			return "", false, errBusy
		}
		defer release()
	}
	saved, err = a.Settings.Modify(func(now yamlrt.Map) settings.Changes {
		if !a.unchanged(seen, now) {
			return nil
		}
		if n.route.Domain != "" {
			if message = a.Routes.WriteOwnRoute(c, n.route); message != "" {
				return nil
			}
		}
		return a.changes(c, now, n, hash)
	})
	return message, saved, err
}
