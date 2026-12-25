package authapi

import (
	"regexp"
	"testing"
)

func TestCryptoRandomShapes(t *testing.T) {
	r := CryptoRandom{}
	if got := r.TokenURLSafe(32); !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(got) {
		t.Errorf("token_urlsafe(32) = %q", got)
	}
	if got := r.TokenHex(16); !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(got) {
		t.Errorf("token_hex(16) = %q", got)
	}
	if got := r.Base32(); !regexp.MustCompile(`^[A-Z2-7]{32}$`).MatchString(got) {
		t.Errorf("random_base32() = %q", got)
	}
	if r.TokenURLSafe(32) == r.TokenURLSafe(32) {
		t.Error("repeated token")
	}
}
