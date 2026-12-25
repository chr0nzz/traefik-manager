package auth

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var testKey = []byte(strings.Repeat("k", 64))

func TestSessionEncodeRefusesUnknownTypes(t *testing.T) {
	c := NewSessionCodec(testKey)
	if _, err := c.Encode(Session{"a": struct{}{}}, time.Now()); err == nil {
		t.Fatal("struct accepted")
	}
	if _, err := c.Encode(Session{"a": 1.0 / zero()}, time.Now()); err == nil {
		t.Fatal("inf accepted")
	}
}

func zero() float64 { return 0 }

func TestPyFloat(t *testing.T) {
	for f, want := range map[float64]string{
		3: "3.0", 2.5: "2.5", 1e16: "1e+16", 1e15: "1000000000000000.0", 1e-5: "1e-05",
		0.0001: "0.0001", 1766099990.123456: "1766099990.123456", -0.5: "-0.5", 0: "0.0",
	} {
		if got, _ := pyFloat(f); got != want {
			t.Errorf("%v: %s want %s", f, got, want)
		}
	}
}

func TestPasswordLimits(t *testing.T) {
	h, err := hashPassword(strings.Repeat("a", 72), 4)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$2b$04$") {
		t.Fatalf("prefix %s", h[:7])
	}
	if !CheckPassword(strings.Repeat("a", 72), h) {
		t.Fatal("72 bytes refused")
	}
	if CheckPassword(strings.Repeat("a", 73), h) {
		t.Fatal("73 bytes accepted against the 72 byte hash")
	}
	if _, err := HashPassword(strings.Repeat("a", 73)); err != ErrPasswordTooLong {
		t.Fatalf("hash of 73 bytes: %v", err)
	}
	if CheckPassword("", "") || CheckPassword("a", "not a hash") {
		t.Fatal("empty or broken hash accepted")
	}
	nul, _ := hashPassword("a", 4)
	if CheckPassword("a\x00b", nul) {
		t.Fatal("NUL suffix accepted")
	}
	for pw, want := range map[string]string{"1234567": "short", "12345678": "", "ééééééé": "short", strings.Repeat("é", 37): "long"} {
		if got := PasswordProblem(pw); got != want {
			t.Errorf("%q: %q want %q", pw, got, want)
		}
	}
}

func TestAPIKeyRefusals(t *testing.T) {
	h := HashAPIKey("secret")
	if VerifyAPIKey("", h) || VerifyAPIKey("secret", "") || VerifyAPIKey("Secret", h) {
		t.Fatal("bad api key accepted")
	}
	if VerifyAPIKey(h, h) {
		t.Fatal("stored hash accepted as key")
	}
	if VerifyAPIKey("secret", "sha256:"+strings.Repeat("0", 64)) {
		t.Fatal("wrong digest accepted")
	}
}

func TestFernetRefusals(t *testing.T) {
	f, _ := NewFernet(GenerateFernetKey())
	tok := f.Encrypt([]byte("hello"))
	if got, err := f.Decrypt(tok); err != nil || string(got) != "hello" {
		t.Fatal(err)
	}
	raw, _ := base64.URLEncoding.DecodeString(tok)
	for name, mutate := range map[string]func([]byte){
		"version": func(b []byte) { b[0] = 0x81 },
		"time":    func(b []byte) { b[3] ^= 1 },
		"iv":      func(b []byte) { b[10] ^= 1 },
		"body":    func(b []byte) { b[30] ^= 1 },
		"mac":     func(b []byte) { b[len(b)-1] ^= 1 },
	} {
		b := append([]byte(nil), raw...)
		mutate(b)
		if _, err := f.Decrypt(base64.URLEncoding.EncodeToString(b)); err == nil {
			t.Errorf("%s change accepted", name)
		}
	}
	resigned := append([]byte(nil), raw[:len(raw)-32]...)
	resigned[0] = 0x81
	mac := hmac.New(sha256.New, f.signing)
	mac.Write(resigned)
	if _, err := f.Decrypt(base64.URLEncoding.EncodeToString(mac.Sum(resigned))); err == nil {
		t.Error("signed token with another version accepted")
	}
	if _, err := f.Decrypt(base64.URLEncoding.EncodeToString(raw[:40])); err == nil {
		t.Error("short token accepted")
	}
	if _, err := f.Decrypt(""); err == nil {
		t.Error("empty token accepted")
	}
	for _, k := range []string{"", "short", base64.URLEncoding.EncodeToString(make([]byte, 31))} {
		if _, err := NewFernet(k); err == nil {
			t.Errorf("key %q accepted", k)
		}
	}
}

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestSecretKey(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadSecretKey(dir, env(map[string]string{"SECRET_KEY": "short"})); err != ErrShortSecretKey {
		t.Fatalf("short env key: %v", err)
	}
	k, err := LoadSecretKey(dir, env(map[string]string{"SECRET_KEY": "  " + strings.Repeat("s", 32) + "\n"}))
	if err != nil || string(k) != strings.Repeat("s", 32) {
		t.Fatalf("env key: %q %v", k, err)
	}
	if _, err := os.Stat(filepath.Join(dir, SecretKeyFile)); !os.IsNotExist(err) {
		t.Fatal("env key written to disk")
	}
	k1, err := LoadSecretKey(dir, env(nil))
	if err != nil || len(k1) != 64 {
		t.Fatalf("created: %q %v", k1, err)
	}
	st, _ := os.Stat(filepath.Join(dir, SecretKeyFile))
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	k2, _ := LoadSecretKey(dir, env(nil))
	if string(k1) != string(k2) {
		t.Fatal("key not reused")
	}
}

func TestSecretKeyShortFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, SecretKeyFile)
	os.WriteFile(path, []byte("tiny"), 0o600)
	k, err := LoadSecretKey(dir, env(nil))
	if err != nil || len(k) != 64 {
		t.Fatalf("%q %v", k, err)
	}
	if b, _ := os.ReadFile(path); string(b) != "tiny" {
		t.Fatal("short file replaced")
	}
}

func TestSecretKeyRace(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	keys := make([]string, 16)
	for i := range keys {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			k, err := LoadSecretKey(dir, env(nil))
			if err != nil {
				t.Error(err)
			}
			keys[i] = string(k)
		}(i)
	}
	wg.Wait()
	for _, k := range keys {
		if k != keys[0] {
			t.Fatal("racing starts got different keys")
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

func TestSecretKeySymlinkNotCreated(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Symlink(target, filepath.Join(dir, SecretKeyFile)); err != nil {
		t.Skip(err)
	}
	if _, err := LoadSecretKey(dir, env(nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("key written through a symlink")
	}
}

func TestOTPKey(t *testing.T) {
	dir := t.TempDir()
	var logs bytes.Buffer
	s := &Secrets{ConfigDir: dir, Getenv: env(nil), Logger: log.New(&logs, "", 0)}
	tok, err := s.Encrypt("JBSWY3DPEHPK3PXP")
	if err != nil || !LooksEncrypted(tok) {
		t.Fatalf("%q %v", tok, err)
	}
	if !strings.Contains(logs.String(), "Generated a new secret encryption key") {
		t.Fatal("no warning on create")
	}
	st, _ := os.Stat(filepath.Join(dir, OTPKeyFile))
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	if got := s.Decrypt(tok); got != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("decrypt %q", got)
	}
	if strings.Contains(logs.String(), "JBSWY3DPEHPK3PXP") {
		t.Fatal("secret in logs")
	}
	if s.PlaintextSeen() {
		t.Fatal("plaintext counted")
	}
	if got := s.Decrypt("plain-old"); got != "plain-old" || !s.PlaintextSeen() {
		t.Fatal("plaintext passthrough")
	}
	s.ClearPlaintextSeen()
	if s.PlaintextSeen() {
		t.Fatal("not cleared")
	}
	other := &Secrets{ConfigDir: dir, Getenv: env(map[string]string{"OTP_ENCRYPTION_KEY": GenerateFernetKey()}), Logger: log.New(&logs, "", 0)}
	logs.Reset()
	if got := other.Decrypt(tok); got != "" {
		t.Fatalf("wrong key decrypted: %q", got)
	}
	if !strings.Contains(logs.String(), "Failed to decrypt") || strings.Contains(logs.String(), tok) {
		t.Fatalf("log: %s", logs.String())
	}
	if s.Decrypt("") != "" {
		t.Fatal("empty")
	}
	if e, _ := s.Encrypt(""); e != "" {
		t.Fatal("empty encrypt")
	}
	bad := &Secrets{ConfigDir: dir, Getenv: env(map[string]string{"OTP_ENCRYPTION_KEY": "nope"})}
	if _, err := bad.Encrypt("x"); err == nil {
		t.Fatal("bad env key accepted")
	}
}

func TestTOTPRefusals(t *testing.T) {
	now := time.Unix(1766100000, 0)
	code, _ := TOTPAt("JBSWY3DPEHPK3PXP", now)
	emptyCode, _ := TOTPAt("", now)
	for name, ok := range map[string]bool{
		"now":     VerifyTOTP("JBSWY3DPEHPK3PXP", code, now),
		"-30s":    VerifyTOTP("JBSWY3DPEHPK3PXP", code, now.Add(30*time.Second)),
		"+30s":    VerifyTOTP("JBSWY3DPEHPK3PXP", code, now.Add(-30*time.Second)),
		"lower":   VerifyTOTP("jbswy3dpehpk3pxp", code, now),
		"-60s":    !VerifyTOTP("JBSWY3DPEHPK3PXP", code, now.Add(60*time.Second)),
		"+60s":    !VerifyTOTP("JBSWY3DPEHPK3PXP", code, now.Add(-60*time.Second)),
		"empty":   !VerifyTOTP("", emptyCode, now),
		"bad b32": !VerifyTOTP("JBSWY3DPEHPK3PX1", code, now),
		"newline": !VerifyTOTP("JBSWY3DP"+strings.Repeat("\n", 8)+"EHPK3PXP", code, now),
		"padding": !VerifyTOTP("JBSWY3D", code, now),
		"other":   !VerifyTOTP("GEZDGNBVGY3TQOJQ", code, now),
	} {
		if !ok {
			t.Errorf("%s", name)
		}
	}
	s := RandomBase32()
	if len(s) != 32 || strings.Trim(s, base32Chars) != "" {
		t.Fatalf("random secret %q", s)
	}
}

func TestCSRF(t *testing.T) {
	s := Session{}
	tok, created := CSRFTokenFor(s)
	if !created || len(tok) != 64 || strings.Trim(tok, "0123456789abcdef") != "" {
		t.Fatalf("%q", tok)
	}
	if again, created := CSRFTokenFor(s); again != tok || created {
		t.Fatal("token not kept")
	}
	if !CSRFMatch(s, tok) || CSRFMatch(s, tok[:63]) || CSRFMatch(s, "") || CSRFMatch(s, strings.ToUpper(tok)) {
		t.Fatal("match")
	}
	if CSRFMatch(Session{}, "") || CSRFMatch(Session{"csrf_token": ""}, "") || CSRFMatch(Session{"csrf_token": 5}, "5") {
		t.Fatal("empty expected accepted")
	}
}

func TestRateStore(t *testing.T) {
	dir := t.TempDir()
	clock := time.Unix(1766100000, 0)
	r := &RateStore{ConfigDir: dir, Now: func() time.Time { return clock }}
	if r.Incr("a", time.Minute, 1) != 1 || r.Incr("a", time.Minute, 1) != 2 || r.Incr("a", time.Minute, -5) != 0 {
		t.Fatal("incr")
	}
	r.Incr("otp-attempts/x", 10*time.Minute, 3)
	r.Incr("otp-attempts/y", 10*time.Minute, 1)
	if r.Get("otp-attempts/x") != 3 {
		t.Fatal("get")
	}
	exp := r.GetExpiry("otp-attempts/x")
	if exp != float64(clock.Unix())+600 {
		t.Fatalf("expiry %v", exp)
	}
	if r.GiveBack("otp-attempts/x", exp+1) {
		t.Fatal("give back with a stale expiry")
	}
	if !r.GiveBack("otp-attempts/x", exp) || r.Get("otp-attempts/x") != 2 {
		t.Fatal("give back")
	}
	r.Clear("otp-attempts/x")
	if r.Get("otp-attempts/x") != 0 || r.Get("otp-attempts/y") != 1 {
		t.Fatal("clear")
	}
	r.ClearPrefix("otp-attempts/")
	if r.Get("otp-attempts/y") != 0 {
		t.Fatal("clear prefix")
	}
	r.Incr("b", time.Minute, 1)
	clock = clock.Add(time.Minute)
	if r.Get("b") != 0 || r.Incr("b", time.Minute, 1) != 1 {
		t.Fatal("expired entry kept")
	}
	if r.Reset() != 1 || r.Get("b") != 0 {
		t.Fatal("reset")
	}
	other := &RateStore{ConfigDir: dir, Now: r.Now}
	r.Incr("shared", time.Minute, 1)
	if other.Incr("shared", time.Minute, 1) != 2 {
		t.Fatal("not shared between stores")
	}
}

func TestRateStoreBadFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, RateStoreFile)
	for _, body := range []string{"not json", "[1,2]", `{"a":"x","b":[1],"c":["z",1e99],"d":[1,"inf"]}`} {
		os.WriteFile(path, []byte(body), 0o644)
		r := &RateStore{ConfigDir: dir}
		if r.Get("a")+r.Get("b")+r.Get("c")+r.Get("d") != 0 {
			t.Fatalf("%s counted", body)
		}
		if r.Incr("a", time.Minute, 1) != 1 {
			t.Fatalf("%s: incr", body)
		}
	}
	os.WriteFile(path, []byte(`{"s":["4",9999999999.5]}`), 0o644)
	if (&RateStore{ConfigDir: dir}).Get("s") != 4 {
		t.Fatal("numeric string count")
	}
}

func TestRateStoreFallback(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory modes")
	}
	dir := t.TempDir()
	os.Chmod(dir, 0o500)
	defer os.Chmod(dir, 0o700)
	var logs bytes.Buffer
	r := &RateStore{ConfigDir: dir, Logger: log.New(&logs, "", 0)}
	if r.Incr("k", time.Minute, 1) != 1 || r.Incr("k", time.Minute, 1) != 2 || r.Get("k") != 2 {
		t.Fatal("memory fallback")
	}
	if r.GiveBack("k", r.GetExpiry("k")) || r.Get("k") != 0 || r.Incr("k", time.Minute, 1) != 3 {
		t.Fatal("fallback sequence differs from v1")
	}
	if !strings.Contains(logs.String(), "counted per worker") {
		t.Fatal("no warning")
	}
	os.Chmod(dir, 0o700)
	if r.Incr("k", time.Minute, 1) != 1 || !strings.Contains(logs.String(), "shared between workers again") {
		t.Fatalf("recovery: %s", logs.String())
	}
}

func TestRateStoreTrim(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	b.WriteString("{")
	for i := 0; i < rateStoreMaxKeys+5; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `"k%d":[%d,9999999999.0]`, i, i)
	}
	b.WriteString("}")
	os.WriteFile(filepath.Join(dir, RateStoreFile), []byte(b.String()), 0o644)
	r := &RateStore{ConfigDir: dir}
	r.Incr("k1", time.Minute, 0)
	if r.Get("k0") != 0 || r.Get(fmt.Sprintf("k%d", rateStoreMaxKeys+4)) == 0 {
		t.Fatal("trim kept the wrong keys")
	}
}

func TestRateStoreTrimKeepsAccountWideKeys(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	b.WriteString(`{"LIMITER/account/login-failures/3/1/minute":[2,9999999999.0],"LIMITER/traefik-restart/all/host/5/1/hour":[1,9999999999.0]`)
	for i := 0; i < rateStoreMaxKeys+5; i++ {
		fmt.Fprintf(&b, `,"LIMITER/ip%d/login/5/1/minute":[50,9999999999.0]`, i)
	}
	b.WriteString("}")
	os.WriteFile(filepath.Join(dir, RateStoreFile), []byte(b.String()), 0o644)
	r := &RateStore{ConfigDir: dir}
	r.Incr("LIMITER/ip0/login/5/1/minute", time.Minute, 1)
	if r.Get("LIMITER/account/login-failures/3/1/minute") != 2 || r.Get("LIMITER/traefik-restart/all/host/5/1/hour") != 1 {
		t.Fatal("client keys pushed the account-wide counts out of the store")
	}
	data, _ := r.read()
	if len(data) != rateStoreMaxKeys {
		t.Fatalf("%d keys kept, want %d", len(data), rateStoreMaxKeys)
	}
}

func TestRateStoreTrimIgnoresLookAlikesAndCapsKeptKeys(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	b.WriteString(`{"LIMITER/198.51.100.1/login/5/1/minute":[60,9999999999.0]`)
	for i := 0; i < rateStoreMaxKeys+5; i++ {
		fmt.Fprintf(&b, `,"LIMITER/account/%d/login/5/1/minute":[90,9999999999.0]`, i)
	}
	for i := 1; i <= rateStoreMaxKept+50; i++ {
		fmt.Fprintf(&b, `,"LIMITER/account/login-failures/%d/1/minute":[%d,9999999999.0]`, i, i)
	}
	b.WriteString("}")
	os.WriteFile(filepath.Join(dir, RateStoreFile), []byte(b.String()), 0o644)
	r := &RateStore{ConfigDir: dir}
	r.Incr("LIMITER/198.51.100.1/login/5/1/minute", time.Minute, 0)
	data, _ := r.read()
	kept := 0
	for k := range data {
		if rateKeyKept(k) {
			kept++
		}
	}
	if kept != rateStoreMaxKept || len(data) != rateStoreMaxKeys {
		t.Fatalf("%d kept keys of %d total", kept, len(data))
	}
	if _, ok := data[fmt.Sprintf("LIMITER/account/login-failures/%d/1/minute", rateStoreMaxKept+50)]; !ok {
		t.Fatal("the highest kept count was dropped")
	}
	if rateKeyKept("LIMITER/account/abc/login/5/1/minute") || rateKeyKept("LIMITER/account/login-failures/x/login/5/1/minute") {
		t.Fatal("a look-alike key is kept")
	}
}
