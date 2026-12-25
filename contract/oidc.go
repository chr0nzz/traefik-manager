package main

import (
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	oidcHost     = "10.200.0.50"
	oidcIssuer   = "https://" + oidcHost
	oidcSecret   = "contract-oidc-client-secret-0123456789"
	oidcSubject  = "contract-user"
	oidcEmail    = "admin@example.com"
	oidcAccess   = "contract-access-token"
	oidcGroup    = "admins"
	oidcLifetime = 5 * time.Minute
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

var (
	oidcKey  = sync.OnceValue(newRSAKey)
	otherKey = sync.OnceValue(newRSAKey)
	idTokens = map[string]func(claims map[string]any) string{
		"rs256":          func(c map[string]any) string { return signRS256(c, "rsa-1", oidcKey()) },
		"other-key":      func(c map[string]any) string { return signRS256(c, "rsa-1", otherKey()) },
		"unknown-key":    func(c map[string]any) string { return signRS256(c, "rsa-9", oidcKey()) },
		"key-as-secret":  func(c map[string]any) string { return signHS256(c, string(oidcKey().N.Bytes())) },
		"unsigned":       func(c map[string]any) string { return unsigned(c, map[string]string{"alg": "none"}) + "." },
		"other-secret":   func(c map[string]any) string { return signHS256(c, "another secret") },
		"other-issuer":   changed("iss", "https://10.200.0.51"),
		"other-audience": changed("aud", "someone-else"),
		"old":            changed("exp", time.Now().Add(-time.Hour).Unix()),
		"early":          changed("iat", time.Now().Add(time.Hour).Unix()),
		"other-email":    changed("email", "other@example.com"),
		"unverified":     changed("email_verified", false),
		"from-userinfo":  changed("email", nil, "email_verified"),
		"other-subject":  changed("sub", "someone-else", "email"),
	}
)

func newRSAKey() *rsa.PrivateKey {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return k
}

func changed(name string, value any, without ...string) func(map[string]any) string {
	return func(c map[string]any) string {
		c[name] = value
		if value == nil {
			delete(c, name)
		}
		for _, k := range without {
			delete(c, k)
		}
		return signHS256(c, oidcSecret)
	}
}

func unsigned(claims map[string]any, header map[string]string) string {
	head, _ := json.Marshal(header)
	body, _ := json.Marshal(claims)
	return b64(head) + "." + b64(body)
}

func signRS256(claims map[string]any, kid string, key *rsa.PrivateKey) string {
	text := unsigned(claims, map[string]string{"alg": "RS256", "typ": "JWT", "kid": kid})
	sum := sha256.Sum256([]byte(text))
	signature, err := rsa.SignPKCS1v15(nil, key, crypto.SHA256, sum[:])
	if err != nil {
		panic(err)
	}
	return text + "." + b64(signature)
}

func signHS256(claims map[string]any, secret string) string {
	text := unsigned(claims, map[string]string{"alg": "HS256", "typ": "JWT"})
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(text))
	return text + "." + b64(mac.Sum(nil))
}

func (s *Stub) serveOIDC(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		writeJSON(w, http.StatusOK, map[string]any{
			"issuer":                                oidcIssuer,
			"authorization_endpoint":                oidcIssuer + "/authorize",
			"token_endpoint":                        oidcIssuer + "/token",
			"userinfo_endpoint":                     oidcIssuer + "/userinfo",
			"jwks_uri":                              oidcIssuer + "/jwks",
			"id_token_signing_alg_values_supported": []string{"HS256", "RS256"},
			"token_endpoint_auth_methods_supported": []string{"client_secret_post", "client_secret_basic"},
			"response_types_supported":              []string{"code"},
			"code_challenge_methods_supported":      []string{"S256"},
		})
	case "/jwks":
		writeJSON(w, http.StatusOK, map[string]any{"keys": []any{map[string]string{"kty": "RSA", "kid": "rsa-1", "use": "sig", "alg": "RS256",
			"n": b64(oidcKey().N.Bytes()), "e": "AQAB"}}})
	case "/userinfo":
		if r.Header.Get("Authorization") != "Bearer "+oidcAccess {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"sub": oidcSubject, "email": oidcEmail, "email_verified": true, "groups": []string{oidcGroup}})
	case "/token":
		if r.Method != http.MethodPost || r.ParseForm() != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
			return
		}
		clientID := r.PostForm.Get("client_id")
		secret := r.PostForm.Get("client_secret")
		if u, p, ok := r.BasicAuth(); ok {
			clientID, secret = u, p
		}
		code := r.PostForm.Get("code")
		if secret != oidcSecret || code == "" || r.PostForm.Get("code_verifier") == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client"})
			return
		}
		kind, nonce, special := strings.Cut(code, ".")
		if !special {
			kind, nonce = "", code
		}
		switch kind {
		case "used":
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant", "error_description": "The code is <b>used</b>"})
			return
		case "redirect":
			http.Redirect(w, r, "https://10.200.0.51/token", http.StatusTemporaryRedirect)
			return
		case "no-token":
			writeJSON(w, http.StatusOK, map[string]string{"access_token": oidcAccess})
			return
		}
		now := time.Now()
		claims := map[string]any{
			"iss": oidcIssuer, "aud": clientID, "sub": oidcSubject, "email": oidcEmail, "email_verified": true,
			"groups": []string{oidcGroup}, "nonce": nonce, "iat": now.Unix(), "exp": now.Add(oidcLifetime).Unix(),
		}
		issue := idTokens[kind]
		if issue == nil {
			issue = func(c map[string]any) string { return signHS256(c, oidcSecret) }
		}
		writeJSON(w, http.StatusOK, map[string]any{"access_token": oidcAccess, "token_type": "Bearer", "expires_in": 300, "id_token": issue(claims)})
	default:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
	}
}
