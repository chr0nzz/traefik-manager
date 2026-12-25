package oidc

import (
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type account struct {
	email    string
	name     string
	groups   []string
	verified any
}

func words(v any) string {
	if v == nil {
		return ""
	}
	return settings.PyStrip(settings.PyStr(v))
}

func plainASCII(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r > 0x7e || r < 0x20 })
}

func lower(email string) string {
	small := pyurl.PyLower(email)
	if plainASCII(small) && !plainASCII(email) {
		return email
	}
	return small
}

func groupsClaim(s yamlrt.Map) string {
	if claim := settings.PyStrip(text(s, "oidc_groups_claim")); claim != "" {
		return claim
	}
	return "groups"
}

func accountOf(token, more, s yamlrt.Map) account {
	pick := func(name string) any {
		if v, ok := more.Get(name); ok && v != nil {
			return v
		}
		return get(token, name)
	}
	a := account{email: lower(words(pick("email")))}
	for _, answer := range []yamlrt.Map{more, token} {
		if a.verified == nil && a.email != "" && lower(words(get(answer, "email"))) == a.email {
			a.verified = get(answer, "email_verified")
		}
	}
	if a.name = words(pick("name")); a.name == "" {
		a.name = words(pick("preferred_username"))
	}
	if a.name == "" {
		a.name = a.email
	}
	switch v := pick(text(s, "oidc_groups_claim")).(type) {
	case nil:
	case []any:
		for _, g := range v {
			if name, ok := g.(string); ok {
				a.groups = append(a.groups, name)
			}
		}
	default:
		a.groups = []string{settings.PyStr(v)}
	}
	return a
}

func (a account) emailVerified() bool {
	switch v := a.verified.(type) {
	case bool:
		return v
	case string:
		return slices.Contains([]string{"true", "1", "yes"}, strings.ToLower(settings.PyStrip(v)))
	}
	return false
}

func list(s yamlrt.Map, key string) []string {
	var out []string
	for part := range strings.SplitSeq(text(s, key), ",") {
		if part = settings.PyStrip(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

type refusal int

const (
	welcome refusal = iota
	noAllowList
	notAllowed
)

func (a account) check(s yamlrt.Map) (refusal, string) {
	emails, groups := list(s, "oidc_allowed_emails"), list(s, "oidc_allowed_groups")
	if len(emails) == 0 && len(groups) == 0 && !on(s, "oidc_allow_any_authenticated") {
		return noAllowList, "no allowed emails/groups configured (set an allowlist or enable 'Allow any authenticated account')"
	}
	if len(emails) > 0 {
		if a.email == "" || !slices.ContainsFunc(emails, func(e string) bool { return lower(e) == a.email }) {
			return notAllowed, "not in allowed emails"
		}
		if !a.emailVerified() {
			if a.verified == nil {
				return notAllowed, "the provider sent no email_verified claim, so the address is not asserted as verified " +
					"(map the claim in your provider, or allow the account by group instead)"
			}
			return notAllowed, "email not verified by the identity provider (email_verified=" + settings.PyRepr(a.verified) + ")"
		}
	}
	if len(groups) > 0 && !slices.ContainsFunc(a.groups, func(g string) bool { return slices.Contains(groups, g) }) {
		return notAllowed, "no matching group"
	}
	return welcome, ""
}

func cut(s string, room int) string {
	for i, r := range s {
		switch {
		case r > 0xffff:
			room -= 12
		case r > 0x7e || r < 0x20:
			room -= 6
		default:
			room--
		}
		if room < 0 {
			return s[:i]
		}
	}
	return s
}
