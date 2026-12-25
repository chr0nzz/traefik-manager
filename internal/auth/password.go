package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

const (
	BcryptCost        = 12
	MaxPasswordBytes  = 72
	MinPasswordLength = 8
	apiKeyPrefix      = "sha256:"
)

var ErrPasswordTooLong = errors.New("password cannot be longer than 72 bytes")

func CheckPassword(plaintext, hashed string) bool {
	if len(plaintext) > MaxPasswordBytes || hashed == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hashed), []byte(plaintext)) == nil
}

func HashPassword(plaintext string) (string, error) {
	return hashPassword(plaintext, BcryptCost)
}

func hashPassword(plaintext string, cost int) (string, error) {
	if len(plaintext) > MaxPasswordBytes {
		return "", ErrPasswordTooLong
	}
	h, err := bcrypt.GenerateFromPassword([]byte(plaintext), cost)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(string(h), "$2a$") {
		h[2] = 'b'
	}
	return string(h), nil
}

func PasswordProblem(pw string) string {
	if utf8.RuneCountInString(pw) < MinPasswordLength {
		return "short"
	}
	if len(pw) > MaxPasswordBytes {
		return "long"
	}
	return ""
}

func HashAPIKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return apiKeyPrefix + hex.EncodeToString(sum[:])
}

func VerifyAPIKey(key, stored string) bool {
	if key == "" || stored == "" {
		return false
	}
	if strings.HasPrefix(stored, apiKeyPrefix) {
		return subtle.ConstantTimeCompare([]byte(HashAPIKey(key)), []byte(stored)) == 1
	}
	return CheckPassword(key, stored)
}
