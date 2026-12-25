package authapi

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

type CryptoRandom struct{}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

func (CryptoRandom) TokenURLSafe(n int) string {
	return base64.RawURLEncoding.EncodeToString(randomBytes(n))
}

func (CryptoRandom) TokenHex(n int) string { return hex.EncodeToString(randomBytes(n)) }

func (CryptoRandom) Base32() string { return auth.RandomBase32() }
