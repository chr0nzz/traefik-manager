package authapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"golang.org/x/crypto/bcrypt"
)

func TestParallelWrongConfirmationsAreLimited(t *testing.T) {
	dir := t.TempDir()
	hash, _ := bcrypt.GenerateFromPassword([]byte("Right-Pass-1"), 4)
	os.WriteFile(filepath.Join(dir, "manager.yml"), []byte("setup_complete: true\nauth_enabled: true\npassword_hash: '"+string(hash)+"'\nsession_epoch: 0\n"), 0o600)
	secret := "burst-secret-key-0123456789abcdef"
	env := map[string]string{"SETTINGS_PATH": filepath.Join(dir, "manager.yml"), "SECRET_KEY": secret, "OTP_ENCRYPTION_KEY": "H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E="}
	getenv := func(k string) string { return env[k] }
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	loc := localeDir(t)
	cats := i18n.Load(loc)
	store := &settings.Store{Path: env["SETTINGS_PATH"], Env: lookup, Secrets: &auth.Secrets{ConfigDir: dir, Getenv: getenv}, Catalogs: cats}
	api := &API{Settings: store, Notify: &notify.Store{Path: filepath.Join(dir, "notifications.yml"), Settings: store, Catalogs: cats},
		Random: CryptoRandom{}, Lookup: lookup}
	g, err := gate.New(gate.Config{AppDir: dir, SecretKey: []byte(secret), Getenv: getenv, LocaleDir: loc,
		Handlers: api.Handlers(), Rates: &auth.RateStore{ConfigDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	cookie, _ := auth.NewSessionCodec([]byte(secret)).Encode(auth.Session{"authenticated": true, "epoch": int64(0),
		"last_active": float64(time.Now().Unix()), "csrf_token": "tok"}, time.Now())
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	start := make(chan struct{})
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			r := httptest.NewRequest("POST", "/api/auth/otp/disable", strings.NewReader(`{"confirm_password":"Wrong-Pass-9"}`))
			r.RemoteAddr = "203.0.113.9:1000"
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-CSRF-Token", "tok")
			r.AddCookie(&http.Cookie{Name: "session", Value: cookie})
			w := httptest.NewRecorder()
			g.ServeHTTP(w, r)
			mu.Lock()
			codes[w.Code]++
			if w.Code == 403 && !strings.Contains(w.Body.String(), `"confirm_invalid"`) {
				t.Errorf("403 without confirm_invalid: %s", w.Body.String())
			}
			mu.Unlock()
		}()
	}
	close(start)
	wg.Wait()
	if codes[403] != 5 || codes[429] != 35 {
		t.Fatalf("answers %v: want 5 checked passwords and 35 refusals", codes)
	}
}
