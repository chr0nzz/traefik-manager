package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
)

const CSRFSessionKey = "csrf_token"

func NewCSRFToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func CSRFTokenFor(s Session) (string, bool) {
	if s.Has(CSRFSessionKey) {
		if t, ok := s[CSRFSessionKey].(string); ok {
			return t, false
		}
	}
	t := NewCSRFToken()
	s[CSRFSessionKey] = t
	return t, true
}

func CSRFMatch(s Session, given string) bool {
	expected := s.Str(CSRFSessionKey)
	if expected == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(given), []byte(expected)) == 1
}
