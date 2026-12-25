package authapi

import (
	"context"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/oidc"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type oidcTestRoute struct{ api *API }

func providerURL(d flaskjson.Dict) string {
	return strings.TrimRight(settings.PyStrip(settings.PyStr(d.Get("provider_url", ""))), "/")
}

func (r oidcTestRoute) Prepare(c *gate.Call) bool {
	b, ok := flaskjson.Read(c)
	if !ok {
		return false
	}
	c.State = b
	return true
}

func (r oidcTestRoute) Limits(c *gate.Call) []*gate.Limit { return nil }

func (r oidcTestRoute) Serve(c *gate.Call) gate.Reply {
	return r.api.testOIDC(c, c.State.(flaskjson.Body))
}

func (a *API) testOIDC(c *gate.Call, b flaskjson.Body) gate.Reply {
	d := flaskjson.AsDict(flaskjson.Silent(b))
	if !d.OK {
		return flaskjson.NotObject(c)
	}
	t := c.T()
	fail := func(msg string) gate.Reply { return ok200(map[string]any{"ok": false, "error": msg}) }
	u := providerURL(d)
	if u == "" || !reach.IsHTTP(u) {
		return fail(t.Gettext("No provider URL"))
	}
	ctx := context.Background()
	if !reach.SSRFOK(ctx, a.Reach.Resolver, u) {
		return fail(t.Gettext("Target address not allowed"))
	}
	c.Info().Printf("OIDC provider test to %s by %s", settings.PyRepr(pyurl.MaskLogin(u)), c.Remote())
	target := u + oidc.DiscoveryPath
	resp, err := a.Reach.SafeGet(ctx, target)
	if err != nil {
		return fail(reach.FailureText(err, target, t))
	}
	if msg := reach.HTTPError(resp); msg != "" {
		return fail(msg)
	}
	v, msg := oidc.DecodeJSON(resp.Body, "the discovery document")
	if msg != "" {
		return fail(msg)
	}
	cfg, isMap := v.(yamlrt.Map)
	if !isMap {
		return fail(t.Gettext("The discovery document is not a JSON object"))
	}
	allowHTTP := settings.Truthy(d.Get("allow_http", get(a.Settings.Load(), "oidc_allow_http", false)))
	answer := func(v map[string]any) gate.Reply {
		if plain := oidc.PlainAddresses(u, cfg); plain != nil && !allowHTTP {
			return fail(i18n.Render(plain, t))
		}
		return ok200(v)
	}
	issuer, hasIssuer := cfg.Get("issuer")
	tenant := ""
	if !oidc.IssuerMatches(issuer, u) && resp.URL == target {
		tenant = oidc.EntraTenant(issuer, u)
	}
	if tenant != "" {
		note := i18n.Render(&i18n.Spec{ID: "Provider reachable. Using https://login.microsoftonline.com/%(tenant)s/v2.0 as the Provider URL is recommended.",
			Params: []i18n.Param{{Key: "tenant", Value: tenant}}}, t)
		return answer(map[string]any{"ok": true, "issuer": jsonValue(issuer), "checked": "discovery only", "note": note})
	}
	if !oidc.IssuerMatches(issuer, u) {
		shown := issuer
		if !settings.Truthy(shown) {
			shown = "-"
		}
		return fail(i18n.Render(&i18n.Spec{ID: "The provider URL must match the issuer in the discovery document: %(issuer)s",
			Params: []i18n.Param{{Key: "issuer", Value: settings.PyStr(shown)}}}, t))
	}
	var shownIssuer any = u
	if hasIssuer {
		shownIssuer = jsonValue(issuer)
	}
	return answer(map[string]any{"ok": true, "issuer": shownIssuer, "checked": "discovery only",
		"note": t.Gettext("Provider reachable. Credentials are not verified until you sign in.")})
}
