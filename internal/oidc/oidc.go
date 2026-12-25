package oidc

import (
	"net/http"
	"slices"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pages"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/signin"
)

const (
	stateKey    = "oidc_state"
	nonceKey    = "oidc_nonce"
	verifierKey = "oidc_verifier"
	silentKey   = "oidc_silent"
	languageKey = "oidc_lang"
)

type Random interface {
	TokenURLSafe(n int) string
}

type API struct {
	*signin.Sessions
	Random Random
	Reach  *reach.Client

	keys keyCache
}

func (a *API) Handlers() map[string]gate.Handler {
	return map[string]gate.Handler{
		"oidc_login": view{serve: a.login, limits: func(c *gate.Call) []*gate.Limit {
			return []*gate.Limit{{Limit: ratelimit.Limit{Value: "10 per minute", Key: c.Remote}}}
		}},
		"oidc_callback": view{serve: a.limitedCallback},
	}
}

const callbackLimit = "30 per minute"

func (a *API) limitedCallback(c *gate.Call) gate.Reply {
	if over := c.OwnLimit(callbackLimit); over != nil {
		return *over
	}
	return a.callback(c)
}

type view struct {
	serve  func(c *gate.Call) gate.Reply
	limits func(c *gate.Call) []*gate.Limit
}

func (view) Prepare(*gate.Call) bool { return true }

func (v view) Limits(c *gate.Call) []*gate.Limit {
	if v.limits == nil {
		return nil
	}
	return v.limits(c)
}

func (v view) Serve(c *gate.Call) gate.Reply { return v.serve(c) }

func badRequest() gate.Reply {
	return gate.HTMLError(http.StatusBadRequest, "Bad Request", "The browser (or proxy) sent a request that this server could not understand.")
}

type visit struct {
	*gate.Call
	language string
}

func (v *visit) t() *i18n.Translations {
	if v.language == "" {
		return v.T()
	}
	return v.Catalogs().For(v.language)
}

func (v *visit) to(endpoint string) gate.Reply { return gate.Redirect(v.address(endpoint)) }

func (v *visit) address(endpoint string) string {
	root := v.ScriptRoot()
	if v.language != "" {
		root = v.BasePath() + "/" + v.language
	}
	target, _ := pages.URLFor(root, endpoint)
	return target
}

func (v *visit) refuse(message string) gate.Reply {
	v.Flash("error", message)
	return v.to("login")
}

func (v *visit) returnToLanguage() {
	stored, _ := v.Pop(languageKey)
	if tag, _ := stored.(string); v.URLLanguage() == "" && slices.Contains(v.Catalogs().Tags(), tag) {
		v.language = tag
	}
}

func (v *visit) take(key string) string {
	stored, _ := v.Pop(key)
	s, _ := stored.(string)
	return s
}

func (v *visit) query(name string) string {
	s, _ := v.Query(name)
	return s
}
