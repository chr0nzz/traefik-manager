package oidc

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/hmac"
	"crypto/rsa"
	_ "crypto/sha256"
	_ "crypto/sha512"
	"encoding/base64"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	leeway     = 60
	maxIDToken = 256 << 10
)

type algorithm struct {
	family string
	hash   crypto.Hash
	curve  string
}

var algorithms = map[string]algorithm{
	"RS256": {"RS", crypto.SHA256, ""}, "RS384": {"RS", crypto.SHA384, ""}, "RS512": {"RS", crypto.SHA512, ""},
	"PS256": {"PS", crypto.SHA256, ""}, "PS384": {"PS", crypto.SHA384, ""}, "PS512": {"PS", crypto.SHA512, ""},
	"ES256": {"ES", crypto.SHA256, "P-256"}, "ES384": {"ES", crypto.SHA384, "P-384"}, "ES512": {"ES", crypto.SHA512, "P-521"},
	"HS256": {"HS", crypto.SHA256, ""}, "HS384": {"HS", crypto.SHA384, ""}, "HS512": {"HS", crypto.SHA512, ""},
}

func allowed(doc yamlrt.Map, name string) bool {
	alg, known := algorithms[name]
	list, _ := get(doc, "id_token_signing_alg_values_supported").([]any)
	if !known || len(list) == 0 {
		return known
	}
	if !slices.ContainsFunc(list, func(v any) bool { s, _ := v.(string); _, ok := algorithms[s]; return ok }) {
		return alg.family != "HS"
	}
	return slices.Contains(list, any(name))
}

func segment(s string) ([]byte, bool) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	return b, err == nil && base64.RawURLEncoding.EncodeToString(b) == s
}

func unreadable(why string) error {
	return problem("the id_token is not a readable JWT (" + why + ")")
}

func (a *API) verify(ctx context.Context, token string, doc yamlrt.Map, clientID, secret string, now time.Time) (yamlrt.Map, error) {
	if len(token) > maxIDToken {
		return nil, unreadable("too large")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, unreadable("not three parts")
	}
	rawHeader, okHeader := segment(parts[0])
	payload, okPayload := segment(parts[1])
	signature, okSignature := segment(parts[2])
	if !okHeader || !okPayload || !okSignature {
		return nil, unreadable("not base64url")
	}
	header, err := object(rawHeader, "the header")
	if err != nil {
		return nil, unreadable(err.Error())
	}
	id, hasID := header.Get("kid")
	kid, isText := id.(string)
	if hasID && !isText {
		return nil, unreadable("the key id is not a text")
	}
	for _, name := range []string{"crit", "b64"} {
		if _, ok := header.Get(name); ok {
			return nil, unreadable(name + " is not supported")
		}
	}
	name := text(header, "alg")
	if !allowed(doc, name) {
		if name = words(get(header, "alg")); name == "" {
			name = "no algorithm"
		}
		return nil, problem("the id_token is signed with " + name + ", which this provider does not advertise")
	}
	alg := algorithms[name]
	signed := []byte(parts[0] + "." + parts[1])
	if alg.family == "HS" {
		if err := checkShared(alg, name, secret, signed, signature); err != nil {
			return nil, err
		}
	} else if err := a.checkPublic(ctx, alg, name, kid, doc, signed, signature, now); err != nil {
		return nil, err
	}
	claims, err := object(payload, "the payload")
	if err != nil {
		return nil, problem("the id_token failed verification (" + err.Error() + ")")
	}
	return claims, checkClaims(claims, text(doc, "issuer"), clientID, now)
}

const badSignature = problem("the id_token signature does not match the provider key")

var sshKey = regexp.MustCompile(`^(?:ssh-(?:ed25519|rsa|dss)|ecdsa-sha2-nistp)`)

func looksLikeAPublicKey(secret string) bool {
	if strings.Contains(secret, "-----BEGIN ") || sshKey.MatchString(secret) {
		return true
	}
	v, msg := DecodeJSON([]byte(secret), "")
	m, isMap := v.(yamlrt.Map)
	_, hasType := m.Get("kty")
	_, hasKeys := m.Get("keys")
	return msg == "" && isMap && (hasType || hasKeys)
}

func checkShared(alg algorithm, name, secret string, signed, signature []byte) error {
	if secret == "" {
		return problem("the id_token is signed with " + name + ", which needs the client secret")
	}
	if looksLikeAPublicKey(secret) {
		return problem("the id_token failed verification (the client secret is a public key)")
	}
	mac := hmac.New(alg.hash.New, []byte(secret))
	mac.Write(signed)
	if !hmac.Equal(mac.Sum(nil), signature) {
		return badSignature
	}
	return nil
}

func (a *API) checkPublic(ctx context.Context, alg algorithm, name, kid string, doc yamlrt.Map, signed, signature []byte, now time.Time) error {
	uri := text(doc, "jwks_uri")
	if uri == "" {
		return problem("the provider discovery document has no jwks_uri, so the id_token signature cannot be checked")
	}
	k, err := a.signingKey(ctx, uri, kid, now)
	if err != nil {
		return err
	}
	if k.weak != "" {
		return problem("the id_token failed verification (the provider key is not safe: " + k.weak + ")")
	}
	h := alg.hash.New()
	h.Write(signed)
	digest := h.Sum(nil)
	ok := false
	switch public := k.public.(type) {
	case *rsa.PublicKey:
		switch alg.family {
		case "RS":
			ok = rsa.VerifyPKCS1v15(public, alg.hash, digest, signature) == nil
		case "PS":
			ok = rsa.VerifyPSS(public, alg.hash, digest, signature, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash}) == nil
		default:
			return wrongKind(name)
		}
	case *ecdsa.PublicKey:
		if alg.family != "ES" || public.Curve != curves[alg.curve] {
			return wrongKind(name)
		}
		size := (public.Curve.Params().BitSize + 7) / 8
		ok = len(signature) == 2*size && ecdsa.Verify(public, digest, new(big.Int).SetBytes(signature[:size]), new(big.Int).SetBytes(signature[size:]))
	default:
		return wrongKind(name)
	}
	if !ok {
		return badSignature
	}
	return nil
}

func wrongKind(name string) error {
	return problem("the id_token failed verification (the provider key is not for " + name + ")")
}

func failed(why string) error {
	return problem("the id_token failed verification (" + why + ")")
}

func checkClaims(claims yamlrt.Map, issuer, clientID string, now time.Time) error {
	for _, name := range []string{"exp", "iat", "iss", "aud"} {
		if v := get(claims, name); v == nil || name == "aud" && !settings.Truthy(v) {
			return failed(`Token is missing the "` + name + `" claim`)
		}
	}
	at := now.Unix()
	for _, name := range []string{"iat", "nbf"} {
		if v, ok := claims.Get(name); ok {
			n, err := settings.PyIntCall(v)
			if err != nil {
				return failed(name + " is not a number")
			}
			if settings.IntCmp(n, at+leeway) > 0 {
				return failed("The token is not yet valid (" + name + ")")
			}
		}
	}
	n, err := settings.PyIntCall(get(claims, "exp"))
	if err != nil {
		return failed("exp is not a number")
	}
	if settings.IntCmp(n, at-leeway) <= 0 {
		return problem("the id_token has expired")
	}
	if from, _ := get(claims, "iss").(string); issuer == "" || from != issuer {
		return problem("the id_token was issued by another provider, not " + issuer)
	}
	audience, several := get(claims, "aud").([]any)
	if !several {
		audience = []any{get(claims, "aud")}
	}
	if clientID == "" || slices.ContainsFunc(audience, func(v any) bool { _, ok := v.(string); return !ok }) || !slices.Contains(audience, any(clientID)) {
		return problem("the id_token was issued for another client, not " + clientID)
	}
	for _, name := range []string{"sub", "jti"} {
		if v, ok := claims.Get(name); ok {
			if _, isText := v.(string); !isText {
				return failed(name + " is not a text")
			}
		}
	}
	if azp := get(claims, "azp"); len(audience) > 1 && settings.Truthy(azp) && azp != any(clientID) {
		return problem("the id_token names another authorized party")
	}
	return nil
}
