package auth

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type pyVectors struct {
	SecretKey string `json:"secret_key"`
	Now       int64  `json:"now"`
	Passwords []struct {
		Password string `json:"password"`
		Hash     string `json:"hash"`
	} `json:"passwords"`
	APIKeys []struct {
		Key  string `json:"key"`
		Hash string `json:"hash"`
	} `json:"api_keys"`
	Fernet struct {
		Key    string `json:"key"`
		Tokens []struct {
			Plain string `json:"plain"`
			Token string `json:"token"`
		} `json:"tokens"`
	} `json:"fernet"`
	TOTP struct {
		Codes []struct {
			Secret string `json:"secret"`
			At     int64  `json:"at"`
			Code   string `json:"code"`
		} `json:"codes"`
		Checks []struct {
			Secret string `json:"secret"`
			At     int64  `json:"at"`
			Given  string `json:"given"`
			OK     bool   `json:"ok"`
		} `json:"checks"`
	} `json:"totp"`
	Rates struct {
		File      string             `json:"file"`
		WrittenAt float64            `json:"written_at"`
		Counts    map[string]int64   `json:"counts"`
		Expires   map[string]float64 `json:"expires"`
	} `json:"rates"`
}

func loadPy(t *testing.T) pyVectors {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "python.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v pyVectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestPythonPasswords(t *testing.T) {
	v := loadPy(t)
	for _, p := range v.Passwords {
		if !CheckPassword(p.Password, p.Hash) {
			t.Errorf("python hash refused for %q (%s)", p.Password, p.Hash[:7])
		}
		if CheckPassword(p.Password+"x", p.Hash) {
			t.Errorf("wrong password accepted for %q", p.Password)
		}
	}
}

func TestPythonAPIKeys(t *testing.T) {
	v := loadPy(t)
	for _, k := range v.APIKeys {
		if !VerifyAPIKey(k.Key, k.Hash) {
			t.Errorf("python api key refused: %s", k.Hash[:10])
		}
		if VerifyAPIKey(k.Key+"x", k.Hash) {
			t.Errorf("wrong api key accepted")
		}
		if strings.HasPrefix(k.Hash, "sha256:") && HashAPIKey(k.Key) != k.Hash {
			t.Errorf("hash differs: %s", HashAPIKey(k.Key))
		}
	}
}

func TestPythonFernet(t *testing.T) {
	v := loadPy(t)
	f, err := NewFernet(v.Fernet.Key)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := NewFernet(GenerateFernetKey())
	for _, tok := range v.Fernet.Tokens {
		got, err := f.Decrypt(tok.Token)
		if err != nil || string(got) != tok.Plain {
			t.Errorf("decrypt %q: %q %v", tok.Plain, got, err)
		}
		if _, err := other.Decrypt(tok.Token); err == nil {
			t.Errorf("token accepted with another key")
		}
	}
}

func TestPythonTOTP(t *testing.T) {
	v := loadPy(t)
	for _, c := range v.TOTP.Codes {
		got, err := TOTPAt(c.Secret, time.Unix(c.At, 0))
		if err != nil || got != c.Code {
			t.Errorf("%s at %d: %s %v want %s", c.Secret, c.At, got, err, c.Code)
		}
	}
	for _, c := range v.TOTP.Checks {
		if got := VerifyTOTP(c.Secret, c.Given, time.Unix(c.At, 0)); got != c.OK {
			t.Errorf("verify %q: %v want %v", c.Given, got, c.OK)
		}
	}
}

func TestPythonRateStore(t *testing.T) {
	v := loadPy(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, RateStoreFile), []byte(v.Rates.File), 0o644); err != nil {
		t.Fatal(err)
	}
	at := v.Rates.WrittenAt
	r := &RateStore{ConfigDir: dir, Now: func() time.Time { return time.Unix(0, int64(at*1e9)) }}
	for k, n := range v.Rates.Counts {
		if got := r.Get(k); got != n {
			t.Errorf("%s: %d want %d", k, got, n)
		}
		if got := r.GetExpiry(k); got != v.Rates.Expires[k] {
			t.Errorf("%s expiry: %v want %v", k, got, v.Rates.Expires[k])
		}
	}
	key := "LIMITER/login/1/1/minute"
	if !r.GiveBack(key, v.Rates.Expires[key]) || r.Get(key) != v.Rates.Counts[key]-1 {
		t.Fatal("give back on a python entry")
	}
	raw, _ := os.ReadFile(filepath.Join(dir, RateStoreFile))
	var data map[string][]float64
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	if data[key][1] != v.Rates.Expires[key] {
		t.Fatalf("expiry changed on write: %v", data[key])
	}
	at = v.Rates.Expires[key] + 1
	if r.Get(key) != 0 {
		t.Fatal("expired python entry still counted")
	}
}
