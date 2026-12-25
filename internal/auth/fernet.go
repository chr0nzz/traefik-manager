package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"
	"time"
)

var ErrInvalidToken = errors.New("invalid token")

type Fernet struct {
	signing    []byte
	encryption []byte
}

func GenerateFernetKey() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.URLEncoding.EncodeToString(b)
}

func NewFernet(key string) (*Fernet, error) {
	raw, err := lenientURLDecode(key)
	if err != nil || len(raw) != 32 {
		return nil, errors.New("Fernet key must be 32 url-safe base64-encoded bytes")
	}
	return &Fernet{signing: raw[:16], encryption: raw[16:]}, nil
}

func (f *Fernet) Encrypt(plain []byte) string {
	return f.encryptAt(plain, time.Now())
}

func (f *Fernet) encryptAt(plain []byte, now time.Time) string {
	iv := make([]byte, aes.BlockSize)
	if _, err := rand.Read(iv); err != nil {
		panic(err)
	}
	block, _ := aes.NewCipher(f.encryption)
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	padded := make([]byte, len(plain)+pad)
	copy(padded, plain)
	for i := len(plain); i < len(padded); i++ {
		padded[i] = byte(pad)
	}
	ct := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ct, padded)
	msg := make([]byte, 0, 1+8+len(iv)+len(ct)+sha256.Size)
	msg = append(msg, 0x80)
	msg = binary.BigEndian.AppendUint64(msg, uint64(now.Unix()))
	msg = append(msg, iv...)
	msg = append(msg, ct...)
	mac := hmac.New(sha256.New, f.signing)
	mac.Write(msg)
	msg = mac.Sum(msg)
	return base64.URLEncoding.EncodeToString(msg)
}

func (f *Fernet) Decrypt(token string) ([]byte, error) {
	data, err := lenientURLDecode(token)
	if err != nil || len(data) < 1+8+aes.BlockSize+sha256.Size || data[0] != 0x80 {
		return nil, ErrInvalidToken
	}
	body, sig := data[:len(data)-sha256.Size], data[len(data)-sha256.Size:]
	mac := hmac.New(sha256.New, f.signing)
	mac.Write(body)
	if !hmac.Equal(mac.Sum(nil), sig) {
		return nil, ErrInvalidToken
	}
	iv := body[9 : 9+aes.BlockSize]
	ct := body[9+aes.BlockSize:]
	if len(ct) == 0 || len(ct)%aes.BlockSize != 0 {
		return nil, ErrInvalidToken
	}
	block, _ := aes.NewCipher(f.encryption)
	plain := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, ct)
	pad := int(plain[len(plain)-1])
	if pad < 1 || pad > aes.BlockSize {
		return nil, ErrInvalidToken
	}
	for _, b := range plain[len(plain)-pad:] {
		if int(b) != pad {
			return nil, ErrInvalidToken
		}
	}
	return plain[:len(plain)-pad], nil
}

func lenientURLDecode(s string) ([]byte, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' {
			b.WriteByte(c)
		} else if c == '=' {
			break
		}
	}
	return base64.RawURLEncoding.DecodeString(b.String())
}
