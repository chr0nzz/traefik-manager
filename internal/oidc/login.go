package oidc

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/confirm"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/signin"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type fields [][2]string

func (f fields) encode() string {
	parts := make([]string, len(f))
	for i, p := range f {
		parts[i] = url.QueryEscape(p[0]) + "=" + url.QueryEscape(p[1])
	}
	return strings.Join(parts, "&")
}

func providerURL(s yamlrt.Map) string { return strings.TrimRight(text(s, "oidc_provider_url"), "/") }

func callbackURL(c *gate.Call) (string, bool) {
	if fixed := settings.PyStrip(c.Getenv("OIDC_REDIRECT_URI")); fixed != "" {
		return fixed, true
	}
	return c.ExternalURL("/auth/oidc/callback")
}

func scopes(s yamlrt.Map) string {
	list := []string{"openid", "email", "profile"}
	claim := settings.PyStrip(text(s, "oidc_groups_claim"))
	if settings.PyStrip(text(s, "oidc_allowed_groups")) != "" && claim != "" && !slices.Contains(list, claim) {
		list = append(list, claim)
	}
	return strings.Join(list, " ")
}

func (a *API) login(c *gate.Call) gate.Reply {
	v := &visit{Call: c}
	forgetSignInAgain(c)
	s, unreadable := a.Settings.LoadState()
	silent := v.query("silent") == "1"
	if silent {
		c.Set(signin.AutoTried, true)
	}
	c.Set(silentKey, silent)
	provider := providerURL(s)
	if unreadable != "" || !on(s, "oidc_enabled") || provider == "" {
		return v.to("login")
	}
	back, ok := callbackURL(c)
	if !ok {
		return badRequest()
	}
	doc, err := a.discover(c.Request().Context(), c, provider, on(s, "oidc_allow_http"))
	endpoint := ""
	if err == nil {
		endpoint, err = authorizationEndpoint(text(doc, "authorization_endpoint"))
	}
	if err != nil {
		c.Error().Printf("OIDC discovery failed: %s", reason(err, provider))
		return v.refuse(v.t().Gettext("OIDC provider unavailable. Try again later."))
	}
	state, nonce := a.Random.TokenURLSafe(32), a.Random.TokenURLSafe(32)
	verifier := a.Random.TokenURLSafe(64)
	c.Set(stateKey, state)
	c.Set(nonceKey, nonce)
	c.Set(verifierKey, verifier)
	if c.URLLanguage() != "" {
		c.Set(languageKey, c.URLLanguage())
	} else {
		c.Pop(languageKey)
	}
	challenge := sha256.Sum256([]byte(verifier))
	ask := fields{
		{"response_type", "code"},
		{"client_id", text(s, "oidc_client_id")},
		{"redirect_uri", back},
		{"scope", scopes(s)},
		{"state", state},
		{"nonce", nonce},
		{"code_challenge", base64.RawURLEncoding.EncodeToString(challenge[:])},
		{"code_challenge_method", "S256"},
	}
	if silent {
		ask = append(ask, [2]string{"prompt", "none"})
	} else if v.query("reauth") == "1" {
		ask = append(ask, [2]string{"prompt", "login"}, [2]string{"max_age", "0"})
		c.Set(confirm.SignInAgainStarted, c.Now().Unix())
	}
	return gate.Redirect(endpoint + ask.encode())
}

const addressSafe = "%!$&'()*+,/:;=?@[]-._~"

func authorizationEndpoint(raw string) (string, error) {
	u, ok := reach.Address(raw)
	if !ok || u.User != nil || strings.Contains(raw, "#") {
		return "", problem("the authorization_endpoint is not a usable address")
	}
	_, rest, _ := strings.Cut(raw, "://")
	address := u.Scheme + "://" + u.Host
	if at := strings.IndexAny(rest, "/?"); at >= 0 {
		address += quoted(rest[at:])
	}
	switch {
	case !strings.Contains(address, "?"):
		address += "?"
	case !strings.HasSuffix(address, "?") && !strings.HasSuffix(address, "&"):
		address += "&"
	}
	return address, nil
}

func quoted(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte(addressSafe, c) >= 0 {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}
