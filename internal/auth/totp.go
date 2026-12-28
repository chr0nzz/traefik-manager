package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

const (
	totpDigits   = 6
	totpInterval = 30
	totpWindow   = 1
	totpSearch   = 20
	base32Chars  = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
)

var ErrBadTOTPSecret = errors.New("invalid TOTP secret")

func RandomBase32() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	out := make([]byte, 32)
	for i := range b {
		out[i] = base32Chars[int(b[i])%len(base32Chars)]
	}
	return string(out)
}

func totpKey(secret string) ([]byte, error) {
	if strings.ContainsAny(secret, "\r\n") {
		return nil, ErrBadTOTPSecret
	}
	s := strings.ToUpper(secret)
	if m := len(s) % 8; m != 0 {
		s += strings.Repeat("=", 8-m)
	}
	key, err := base32.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, ErrBadTOTPSecret
	}
	return key, nil
}

func hotp(key []byte, counter int64) (string, error) {
	if counter < 0 {
		return "", errors.New("counter must be non-negative")
	}
	mac := hmac.New(sha1.New, key)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(counter))
	mac.Write(buf[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	code := (uint32(sum[off])&0x7f)<<24 | uint32(sum[off+1])<<16 | uint32(sum[off+2])<<8 | uint32(sum[off+3])
	return fmt.Sprintf("%06d", code%1000000), nil
}

func TOTPAt(secret string, t time.Time) (string, error) {
	key, err := totpKey(secret)
	if err != nil {
		return "", err
	}
	return hotp(key, t.Unix()/totpInterval)
}

func VerifyTOTP(secret, code string, now time.Time) bool {
	return matchTOTP(secret, code, now, totpWindow)
}

func TOTPOfAnotherTime(secret, code string, now time.Time) bool {
	return !VerifyTOTP(secret, code, now) && matchTOTP(secret, code, now, totpSearch)
}

func matchTOTP(secret, code string, now time.Time, window int64) bool {
	if secret == "" {
		return false
	}
	key, err := totpKey(secret)
	if err != nil {
		return false
	}
	given := []byte(norm.NFKC.String(code))
	counter := now.Unix() / totpInterval
	for i := -window; i <= window; i++ {
		want, err := hotp(key, counter+i)
		if err != nil {
			return false
		}
		if subtle.ConstantTimeCompare(given, []byte(want)) == 1 {
			return true
		}
	}
	return false
}

func ValidTOTPSecret(secret string) bool {
	_, err := totpKey(secret)
	return err == nil
}
