package oidc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pyjson"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	DiscoveryPath = "/.well-known/openid-configuration"

	maxAnswer    = 1 << 20
	maxLine      = 300
	cookieRoom   = 900
	tokenTimeout = 8 * time.Second
	startAge     = 600
)

var (
	entraHosts  = map[string]bool{"login.microsoftonline.com": true}
	entraGUID   = `([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`
	entraIssuer = regexp.MustCompile(`^(?:https://login\.microsoftonline\.com/` + entraGUID + `/v2\.0|https://sts\.windows\.net/` + entraGUID + `/)$`)
)

var askTimeout = 5 * time.Second

type problem string

func (p problem) Error() string { return string(p) }

func IssuerMatches(issuer any, provider string) bool {
	return settings.Truthy(issuer) && strings.TrimRight(settings.PyStr(issuer), "/") == strings.TrimRight(provider, "/")
}

func EntraTenant(issuer any, provider string) string {
	s, ok := issuer.(string)
	if !ok {
		return ""
	}
	p, ok := reach.Address(provider)
	if !ok || p.Scheme != "https" || p.User != nil || p.Port() != "" || !entraHosts[strings.ToLower(p.Hostname())] {
		return ""
	}
	m := entraIssuer.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	if m[1] != "" {
		return m[1]
	}
	return m[2]
}

func DecodeJSON(raw []byte, what string) (any, string) {
	if !utf8.Valid(raw) || bytes.HasPrefix(raw, []byte("\xef\xbb\xbf")) {
		return nil, what + " is not valid UTF-8 JSON"
	}
	if msg := pyjson.Error(raw); msg != "" {
		return nil, msg
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	v, err := pyjson.DecodeValue(dec)
	if err == nil {
		if _, err = dec.Token(); err == io.EOF {
			return v, ""
		}
	}
	return nil, what + " is not valid JSON"
}

func object(raw []byte, what string) (yamlrt.Map, error) {
	v, msg := DecodeJSON(raw, what)
	if msg != "" {
		return nil, problem(what + " cannot be read: " + msg)
	}
	m, ok := v.(yamlrt.Map)
	if !ok {
		return nil, problem(what + " is not a JSON object")
	}
	return m, nil
}

func get(m yamlrt.Map, key string) any {
	v, _ := m.Get(key)
	return v
}

func text(m yamlrt.Map, key string) string {
	v, _ := get(m, key).(string)
	return v
}

func on(m yamlrt.Map, key string) bool { return settings.Truthy(get(m, key)) }

func oneLine(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s)), " ")
	if r := []rune(s); len(r) > maxLine {
		s = string(r[:maxLine])
	}
	return s
}

func reason(err error, address string) string {
	var own problem
	if errors.As(err, &own) {
		return oneLine(string(own))
	}
	return oneLine(reach.FailureText(err, address, i18n.Null))
}

func (a *API) ask(ctx context.Context, r *reach.Request) (*reach.Response, error) {
	if reach.CheckTarget(ctx, a.Reach.Resolver, r.URL) == reach.Refused {
		return nil, &reach.BlockedError{Spec: &i18n.Spec{ID: "%(url)s is not an allowed address", Params: []i18n.Param{{Key: "url", Value: pyurl.MaskLogin(r.URL)}}}}
	}
	r.MaxBody = maxAnswer
	if r.Timeout == 0 {
		r.Timeout = askTimeout
	}
	return a.Reach.Send(ctx, r)
}

func PlainAddresses(provider string, doc yamlrt.Map) *i18n.Spec {
	scheme := func(address string) string {
		s, _, _ := strings.Cut(strings.TrimSpace(address), ":")
		return strings.ToLower(s)
	}
	var names []string
	for _, name := range []string{"authorization_endpoint", "token_endpoint", "jwks_uri", "userinfo_endpoint"} {
		if scheme(text(doc, name)) == "http" {
			names = append(names, name)
		}
	}
	if scheme(provider) != "https" || len(names) == 0 {
		return nil
	}
	return &i18n.Spec{ID: "The provider uses https, but names http addresses: %(names)s. What is sent there, such as the client secret, is not encrypted. Correct the addresses in the provider's settings, or allow unencrypted addresses in the OIDC settings.",
		Params: []i18n.Param{{Key: "names", Value: strings.Join(names, ", ")}}}
}

func (a *API) discover(ctx context.Context, c *gate.Call, provider string, allowHTTP bool) (yamlrt.Map, error) {
	doc, err := a.document(ctx, c, provider)
	if err != nil {
		return nil, err
	}
	if plain := PlainAddresses(provider, doc); plain != nil {
		if !allowHTTP {
			return nil, problem(i18n.Render(plain, i18n.Null))
		}
		c.Warn().Printf("OIDC uses http addresses of an https provider, because oidc_allow_http is on: %s", plain.Params[0].Value)
	}
	return doc, nil
}

func (a *API) document(ctx context.Context, c *gate.Call, provider string) (yamlrt.Map, error) {
	resp, err := a.ask(ctx, &reach.Request{Method: http.MethodGet, URL: provider + DiscoveryPath})
	if err != nil {
		return nil, err
	}
	if resp.Status >= 300 {
		return nil, problem("discovery answered HTTP " + strconv.Itoa(resp.Status))
	}
	doc, err := object(resp.Body, "the discovery document")
	if err != nil {
		return nil, err
	}
	issuer := get(doc, "issuer")
	if IssuerMatches(issuer, provider) {
		if _, ok := issuer.(string); ok {
			return doc, nil
		}
	}
	if EntraTenant(issuer, provider) != "" {
		c.Info().Printf("OIDC accepted the Microsoft Entra issuer %s for %s, the tenant ID URL is recommended", settings.PyRepr(issuer), settings.PyRepr(provider))
		return doc, nil
	}
	return nil, problem("discovery issuer " + settings.PyRepr(issuer) + " does not match the provider URL " + settings.PyRepr(pyurl.MaskLogin(provider)))
}
