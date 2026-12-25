package oidc

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/confirm"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/signin"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

var notPossible = []string{"login_required", "interaction_required", "consent_required", "account_selection_required"}

var decidedOn = []string{"oidc_enabled", "oidc_provider_url", "oidc_client_id", "oidc_client_secret", "oidc_allowed_emails",
	"oidc_allowed_groups", "oidc_allow_any_authenticated", "oidc_groups_claim", "oidc_allow_http"}

func same(a, b string) bool {
	return a != "" && b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func quote(s string) string {
	if r := []rune(s); len(r) > maxLine {
		s = string(r[:maxLine])
	}
	return settings.PyRepr(s)
}

func (a *API) callback(c *gate.Call) gate.Reply {
	v := &visit{Call: c}
	started := forgetSignInAgain(c)
	s, unreadable := a.Settings.LoadState()
	if unreadable != "" || !on(s, "oidc_enabled") {
		return v.to("login")
	}
	v.returnToLanguage()
	t := v.t()
	state, expected := v.query("state"), v.take(stateKey)
	again := a.recentStart(c, started)
	problemSent := v.query("error")
	if !same(state, expected) {
		c.Pop(nonceKey)
		c.Pop(verifierKey)
		sent, has, more := "no state", "has none", ""
		if state != "" {
			sent = "a state"
		}
		if expected != "" {
			has = "has one"
		}
		if problemSent != "" {
			more = ", provider error=" + quote(problemSent)
		}
		c.Warn().Printf("OIDC callback rejected from %s - state mismatch (provider sent %s, session %s)%s", c.Remote(), sent, has, more)
		return v.refuse(t.Gettext("Invalid OIDC state. Please try again."))
	}
	if slices.Contains(notPossible, problemSent) {
		c.Info().Printf("OIDC silent login not possible (%s) - showing the login page", problemSent)
		return v.to("login")
	}
	code := v.query("code")
	if code == "" {
		more := ""
		if problemSent != "" {
			more = " - provider error=" + quote(problemSent) + " " + quote(v.query("error_description"))
		}
		c.Warn().Printf("OIDC callback returned no code from %s%s", c.Remote(), more)
		return v.refuse(t.Gettext("OIDC login failed - no code returned."))
	}
	ctx := c.Request().Context()
	provider := providerURL(s)
	doc, err := a.discover(ctx, c, provider, on(s, "oidc_allow_http"))
	if err != nil {
		c.Error().Printf("OIDC discovery failed in callback: %s", reason(err, provider))
		return v.refuse(t.Gettext("OIDC provider unavailable."))
	}
	tokens, refused := a.exchange(ctx, v, s, doc, code)
	if refused != nil {
		return *refused
	}
	nonce := v.take(nonceKey)
	if !settings.Truthy(get(tokens, "id_token")) {
		c.Error().Printf("OIDC login refused from %s - the provider returned no id_token", c.Remote())
		return v.refuse(t.Gettext("OIDC login failed - the provider returned no id_token."))
	}
	claims, err := a.verify(ctx, text(tokens, "id_token"), doc, text(s, "oidc_client_id"), text(s, "oidc_client_secret"), c.Now())
	if err != nil {
		c.Error().Printf("OIDC login refused from %s - %s", c.Remote(), reason(err, provider))
		return v.refuse(t.Gettext("OIDC login failed - the provider's id_token could not be verified."))
	}
	if !same(text(claims, "nonce"), nonce) {
		c.Warn().Printf("OIDC nonce mismatch from %s", c.Remote())
		return v.refuse(t.Gettext("OIDC login failed - nonce mismatch."))
	}
	if again != nil && !a.signedInSince(c, claims, again) {
		return v.refuse(t.Gettext("Your provider did not ask you to sign in again, so this sign-in confirms nothing. Sign out at the provider, then sign in again."))
	}
	who := accountOf(claims, a.userinfo(ctx, c, s, doc, claims, text(tokens, "access_token")), s)
	if now, unreadable := a.Settings.LoadState(); unreadable != "" || changed(s, now) {
		c.Warn().Printf("OIDC login from %s was not finished, the settings changed while it ran", c.Remote())
		return v.refuse(t.Gettext("Invalid OIDC state. Please try again."))
	}
	switch answer, why := who.check(s); answer {
	case noAllowList:
		c.Warn().Printf("OIDC login denied for %s - %s", quote(who.email), why)
		return v.refuse(t.Gettext("OIDC is enabled but no allowed emails or groups are configured. Ask an admin to set an allowlist."))
	case notAllowed:
		c.Warn().Printf("OIDC login denied for %s - %s", quote(who.email), why)
		return v.refuse(t.Gettext("Your account is not authorized to access this application."))
	}
	return a.signIn(v, s, who, again)
}

func forgetSignInAgain(c *gate.Call) (started any) {
	c.Drop(confirm.SignedInAgain)
	started, _ = c.Drop(confirm.SignInAgainStarted)
	return started
}

func (a *API) recentStart(c *gate.Call, started any) any {
	if started == nil {
		return nil
	}
	at, known := auth.Session{"at": started}.Int("at")
	if age := c.Now().Unix() - at; !known || age < 0 || age > startAge {
		c.Info().Printf("OIDC sign-in from %s took longer than %d minutes, so it counts as a normal one and confirms nothing", c.Remote(), startAge/60)
		return nil
	}
	return started
}

func (a *API) signedInSince(c *gate.Call, claims yamlrt.Map, started any) bool {
	sent := get(claims, "auth_time")
	if sent == nil {
		c.Info().Printf("OIDC sign-in from %s counts as a new one, but the provider sent no auth_time to prove it", c.Remote())
		return true
	}
	from, known := auth.Session{"at": started}.Int("at")
	at, err := settings.PyIntCall(sent)
	if !known || err != nil || settings.IntCmp(at, max(from, c.Now().Unix()-confirm.RecentSeconds)-leeway) < 0 {
		c.Warn().Printf("OIDC sign-in from %s refused, the provider did not ask for a new sign-in (auth_time %s, asked for at %d)", c.Remote(), quote(settings.PyStr(sent)), from)
		return false
	}
	return true
}

func changed(a, b yamlrt.Map) bool {
	return slices.ContainsFunc(decidedOn, func(k string) bool { return settings.PyRepr(get(a, k)) != settings.PyRepr(get(b, k)) })
}

func (a *API) signIn(v *visit, s yamlrt.Map, who account, again any) gate.Reply {
	email := cut(who.email, cookieRoom)
	extra := map[string]any{"oidc_email": email, "oidc_name": cut(who.name, cookieRoom), "auth_method": "oidc"}
	if settings.Truthy(v.Get(silentKey)) {
		extra[silentKey] = true
	}
	if again != nil {
		extra[confirm.SignedInAgain] = true
	}
	note := &i18n.Spec{ID: "OIDC login: %(email)s from %(ip)s", Params: []i18n.Param{{Key: "email", Value: email}, {Key: "ip", Value: v.Remote()}}}
	if err := a.Start(v.Call, signin.Start{Epoch: signin.Epoch(s), Extra: extra, Note: note}); err != nil {
		return flaskjson.ServerError(v.Call)
	}
	v.Info().Printf("OIDC login success for %s from %s", quote(email), v.Remote())
	if again != nil {
		return gate.Redirect(v.address("index") + "?signed_in_again=1")
	}
	return v.to("index")
}

func (a *API) post(ctx context.Context, endpoint string, form fields, header map[string]string) (*reach.Response, error) {
	h := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
	for k, v := range header {
		h[k] = v
	}
	return a.ask(ctx, &reach.Request{Method: http.MethodPost, URL: endpoint, Header: h, Body: []byte(form.encode()), Timeout: tokenTimeout})
}

func escaped(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }

func (a *API) exchange(ctx context.Context, v *visit, s, doc yamlrt.Map, code string) (yamlrt.Map, *gate.Reply) {
	t := v.t()
	fail := func(why string) *gate.Reply {
		v.Error().Printf("OIDC token exchange failed: %s", why)
		r := v.refuse(t.Gettext("OIDC login failed - token exchange error."))
		return &r
	}
	back, ok := callbackURL(v.Call)
	verifier := v.take(verifierKey)
	endpoint := text(doc, "token_endpoint")
	if !ok || endpoint == "" {
		return nil, fail("the provider has no token_endpoint or the address of this site is not usable")
	}
	id, secret := text(s, "oidc_client_id"), text(s, "oidc_client_secret")
	form := fields{{"grant_type", "authorization_code"}, {"code", code}, {"redirect_uri", back}, {"code_verifier", verifier}}
	resp, err := a.sendCode(ctx, v.Call, doc, endpoint, form, id, secret)
	if err != nil {
		return nil, fail(reason(err, endpoint))
	}
	if resp.Status >= 300 {
		detail := hide(refusalText(resp), secret, code, verifier)
		logged := detail
		if logged == "" {
			logged = "(empty response body)"
		}
		v.Error().Printf("OIDC token exchange rejected by the provider (HTTP %d): %s", resp.Status, logged)
		message := t.Gettext("OIDC login failed - the provider rejected the token request.")
		if detail != "" {
			message = i18n.Render(&i18n.Spec{ID: "OIDC login failed - the provider rejected the token request: %(detail)s",
				Params: []i18n.Param{{Key: "detail", Value: detail}}}, t)
		}
		r := v.refuse(message)
		return nil, &r
	}
	tokens, err := object(resp.Body, "the token answer")
	if err != nil {
		return nil, fail(reason(err, endpoint))
	}
	return tokens, nil
}

func (a *API) sendCode(ctx context.Context, c *gate.Call, doc yamlrt.Map, endpoint string, form fields, id, secret string) (*reach.Response, error) {
	inBody := func() (*reach.Response, error) {
		return a.post(ctx, endpoint, append(slices.Clone(form), [2]string{"client_id", id}, [2]string{"client_secret", secret}), nil)
	}
	inHeader := func() (*reach.Response, error) {
		login := base64.StdEncoding.EncodeToString([]byte(escaped(id) + ":" + escaped(secret)))
		return a.post(ctx, endpoint, form, map[string]string{"Authorization": "Basic " + login})
	}
	if secret == "" {
		return a.post(ctx, endpoint, append(slices.Clone(form), [2]string{"client_id", id}), nil)
	}
	first, second, method := inBody, inHeader, "client_secret_post"
	methods, _ := get(doc, "token_endpoint_auth_methods_supported").([]any)
	if slices.Contains(methods, any("client_secret_basic")) && !slices.Contains(methods, any("client_secret_post")) {
		first, second, method = inHeader, inBody, "client_secret_basic"
	}
	resp, err := first()
	if err != nil || resp.Status < 400 || resp.Status >= 500 || resp.Status == http.StatusTooManyRequests || errorCode(resp) == "invalid_grant" {
		return resp, err
	}
	c.Info().Printf("OIDC token exchange rejected with %s (HTTP %d), retrying with the other method", method, resp.Status)
	again, err := second()
	if err != nil {
		return nil, err
	}
	if again.Status < 300 {
		c.Info().Print("OIDC token exchange succeeded on the second method")
		return again, nil
	}
	c.Error().Printf("OIDC rejected both client authentication methods. TM sent client_id=%s, a secret of %d characters, to %s. "+
		"Compare that client_id and secret length against the provider.", settings.PyRepr(id), len([]rune(secret)), pyurl.MaskLogin(endpoint))
	return resp, nil
}

func errorCode(r *reach.Response) string {
	m, _ := object(r.Body, "")
	return text(m, "error")
}

func refusalText(r *reach.Response) string {
	m, err := object(r.Body, "")
	if err != nil {
		return strings.ToValidUTF8(string(r.Body), "\uFFFD")
	}
	for _, name := range []string{"error_description", "error"} {
		if v := get(m, name); settings.Truthy(v) {
			return settings.PyStr(v)
		}
	}
	return ""
}

func hide(detail string, secrets ...string) string {
	for _, secret := range secrets {
		if len(secret) < 4 {
			continue
		}
		for _, form := range []string{secret, url.QueryEscape(secret), escaped(secret)} {
			detail = strings.ReplaceAll(detail, form, "***")
		}
	}
	return oneLine(detail)
}

func (a *API) userinfo(ctx context.Context, c *gate.Call, s, doc, claims yamlrt.Map, token string) yamlrt.Map {
	endpoint := text(doc, "userinfo_endpoint")
	needEmail := words(get(claims, "email")) == ""
	needGroups := settings.PyStrip(text(s, "oidc_allowed_groups")) != "" && !settings.Truthy(get(claims, groupsClaim(s)))
	if token == "" || endpoint == "" || !needEmail && !needGroups {
		return nil
	}
	resp, err := a.ask(ctx, &reach.Request{Method: http.MethodGet, URL: endpoint, Header: map[string]string{"Authorization": "Bearer " + token}})
	var info yamlrt.Map
	if err == nil && resp.Status != http.StatusOK {
		err = problem("HTTP " + strconv.Itoa(resp.Status))
	}
	if err == nil {
		info, err = object(resp.Body, "the userinfo answer")
	}
	if err != nil {
		c.Warn().Printf("OIDC userinfo fetch failed (%s) - falling back to the id_token claims", reason(err, endpoint))
		return nil
	}
	if len(info) > 0 && settings.PyStr(get(info, "sub")) != settings.PyStr(get(claims, "sub")) {
		c.Warn().Print("OIDC userinfo subject does not match the id_token subject - ignoring userinfo")
		return nil
	}
	return info
}
