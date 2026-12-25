package auth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"unicode/utf8"
)

const (
	SecretKeyFile   = ".secret_key"
	OTPKeyFile      = ".otp_key"
	MinSecretKeyLen = 32
	fernetPrefix    = "gAAAAA"
	maxKeyFileBytes = 4096
)

var ErrShortSecretKey = errors.New("SECRET_KEY must be at least 32 characters. Generate one with: openssl rand -hex 32")

func readKeyFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxKeyFileBytes))
	if err != nil {
		return nil, err
	}
	return []byte(strings.TrimSpace(string(b))), nil
}

func createKeyFile(path string, key []byte) ([]byte, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return nil, err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return nil, err
	}
	if _, err := tmp.Write(key); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	err = os.Link(name, path)
	if err == nil {
		return key, nil
	}
	if errors.Is(err, os.ErrExist) {
		return nil, os.ErrExist
	}
	f, ferr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if ferr != nil {
		if errors.Is(ferr, os.ErrExist) {
			return nil, os.ErrExist
		}
		return nil, ferr
	}
	_, werr := f.Write(key)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(path)
		return nil, werr
	}
	return key, nil
}

func LoadSecretKey(configDir string, getenv func(string) string) ([]byte, error) {
	if env := strings.TrimSpace(getenv("SECRET_KEY")); env != "" {
		if utf8.RuneCountInString(env) < MinSecretKeyLen {
			return nil, ErrShortSecretKey
		}
		return []byte(env), nil
	}
	path := filepath.Join(configDir, SecretKeyFile)
	if key, err := readKeyFile(path); err == nil && len(key) >= MinSecretKeyLen {
		return key, nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	fresh := []byte(hex.EncodeToString(b))
	key, err := createKeyFile(path, fresh)
	if errors.Is(err, os.ErrExist) {
		existing, rerr := readKeyFile(path)
		if rerr == nil && len(existing) >= MinSecretKeyLen {
			return existing, nil
		}
		return fresh, nil
	}
	return key, err
}

type Secrets struct {
	ConfigDir string
	Getenv    func(string) string
	Logger    *log.Logger
	plaintext atomic.Int64
}

func (s *Secrets) keyPath() string {
	return filepath.Join(s.ConfigDir, OTPKeyFile)
}

func (s *Secrets) logf(format string, args ...any) {
	if s.Logger != nil {
		s.Logger.Printf(format, args...)
	}
}

func (s *Secrets) Fernet() (*Fernet, error) {
	getenv := s.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	if key := strings.TrimSpace(getenv("OTP_ENCRYPTION_KEY")); key != "" {
		return NewFernet(key)
	}
	path := s.keyPath()
	key, err := readKeyFile(path)
	if err == nil {
		return NewFernet(string(key))
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	fresh := GenerateFernetKey()
	if _, err := createKeyFile(path, []byte(fresh)); err != nil {
		if errors.Is(err, os.ErrExist) {
			key, rerr := readKeyFile(path)
			if rerr != nil {
				return nil, rerr
			}
			return NewFernet(string(key))
		}
		return nil, err
	}
	s.logf("Generated a new secret encryption key at %s. Any secret stored with an earlier key - the two-factor secret, the OIDC client secret, the git backup token - can no longer be read and has to be entered again.", path)
	return NewFernet(fresh)
}

func LooksEncrypted(v string) bool {
	return strings.HasPrefix(v, fernetPrefix)
}

func (s *Secrets) Encrypt(secret string) (string, error) {
	if secret == "" {
		return "", nil
	}
	f, err := s.Fernet()
	if err != nil {
		return "", err
	}
	return f.Encrypt([]byte(secret)), nil
}

func (s *Secrets) Decrypt(token string) string {
	if token == "" {
		return ""
	}
	if !LooksEncrypted(token) {
		s.plaintext.Add(1)
		return token
	}
	f, err := s.Fernet()
	if err == nil {
		var plain []byte
		if plain, err = f.Decrypt(token); err == nil && utf8.Valid(plain) {
			return string(plain)
		}
	}
	s.logf("Failed to decrypt a stored secret - the encryption key does not match the one it was stored with. Anything relying on that secret, including two-factor sign-in, will behave as if it was never set. Restore %s or OTP_ENCRYPTION_KEY, or set the secret again.", s.keyPath())
	return ""
}

func (s *Secrets) PlaintextSeen() bool {
	return s.plaintext.Load() > 0
}

func (s *Secrets) ClearPlaintextSeen() {
	s.plaintext.Store(0)
}

func (s *Secrets) envKey() string {
	getenv := s.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	return strings.TrimSpace(getenv("OTP_ENCRYPTION_KEY"))
}

func (s *Secrets) KeyText() string {
	if key := s.envKey(); key != "" {
		return key
	}
	key, _ := readKeyFile(s.keyPath())
	return string(key)
}

func (s *Secrets) KeySource() string {
	if s.envKey() != "" {
		return "OTP_ENCRYPTION_KEY"
	}
	return OTPKeyFile
}
