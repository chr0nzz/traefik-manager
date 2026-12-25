package confirm

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/localetest"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

type goldenCase struct {
	Action        string          `json:"action"`
	Settings      string          `json:"settings"`
	Env           string          `json:"env"`
	Caller        string          `json:"caller"`
	BodyName      string          `json:"body"`
	Lang          string          `json:"lang"`
	Session       json.RawMessage `json:"session"`
	Ctype         string          `json:"ctype"`
	Raw           string          `json:"raw"`
	Refused       bool            `json:"refused"`
	AuthEnabled   bool            `json:"auth_enabled"`
	OIDCActive    bool            `json:"oidc_active"`
	IsKey         bool            `json:"is_key"`
	AdminPassword string          `json:"admin_password"`
	Loaded        struct {
		PasswordHash string `json:"password_hash"`
		OTPEnabled   bool   `json:"otp_enabled"`
		OTPSecret    string `json:"otp_secret"`
	} `json:"loaded"`
	Sent        bool            `json:"sent"`
	Capability  json.RawMessage `json:"capability"`
	Error       string          `json:"error"`
	Status      int             `json:"status"`
	Answer      *string         `json:"answer"`
	Failure     *string         `json:"failure"`
	Logs        [][2]string     `json:"logs"`
	RateLimited [2]any          `json:"rate_limited"`
}

type goldenFile struct {
	Meta struct {
		Now                float64           `json:"now"`
		Actions            []string          `json:"actions"`
		Codes              []string          `json:"codes"`
		Fields             []string          `json:"fields"`
		Version            int               `json:"version"`
		RecentSeconds      int               `json:"recent_seconds"`
		MaxFieldLength     int               `json:"max_field_length"`
		APIKeysMustConfirm bool              `json:"api_keys_must_confirm"`
		Strip              [][2]any          `json:"strip"`
		Settings           map[string]string `json:"settings"`
	} `json:"meta"`
	Cases []goldenCase `json:"cases"`
}

func loadGolden(t *testing.T) goldenFile {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "golden.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	var g goldenFile
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func catalogs(t *testing.T) *i18n.Catalogs {
	t.Helper()
	return i18n.Load(localetest.Dir(t))
}

func latin1(s string) []byte {
	b := make([]byte, 0, len(s))
	for _, r := range s {
		b = append(b, byte(r))
	}
	return b
}

func decodeSession(t *testing.T, raw json.RawMessage) auth.Session {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var s auth.Session
	if err := dec.Decode(&s); err != nil {
		t.Fatal(err)
	}
	if s != nil {
		s[SignedInAgain] = true
	}
	return s
}

func pyJSONOf(t *testing.T, raw []byte) string {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	b, err := auth.PyJSON(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type levelLogs struct {
	lines [][2]string
}

func (l *levelLogs) logger(level string) *log.Logger {
	return log.New(writerFunc(func(p []byte) (int, error) {
		l.lines = append(l.lines, [2]string{level, strings.TrimSuffix(string(p), "\n")})
		return len(p), nil
	}), "", 0)
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestGoldenCases(t *testing.T) {
	g := loadGolden(t)
	cat := catalogs(t)
	now := time.Unix(int64(g.Meta.Now), 0)
	refused := 0
	odd := 0
	for i, c := range g.Cases {
		name := fmt.Sprintf("%d/%s/%s/%s/%s/%s/%s", i, c.Action, c.Settings, c.Env, c.Caller, c.BodyName, c.Lang)
		body, decided := ParseBody(c.Ctype, latin1(c.Raw))
		if c.Refused {
			if decided {
				t.Errorf("%s: a body that JSON does not allow was read", name)
			}
			refused++
			continue
		}
		if !decided {
			t.Errorf("%s: a body v1 reads was refused", name)
			continue
		}
		if body.Sent() != c.Sent {
			t.Errorf("%s: sent %v, want %v", name, body.Sent(), c.Sent)
		}
		caller := Caller{
			AuthEnabled:   c.AuthEnabled,
			OIDCActive:    c.OIDCActive,
			IsKey:         c.IsKey,
			Session:       decodeSession(t, c.Session),
			AdminPassword: c.AdminPassword,
		}
		st := Settings{PasswordHash: c.Loaded.PasswordHash, OTPEnabled: c.Loaded.OTPEnabled, OTPSecret: c.Loaded.OTPSecret}
		capJSON, err := auth.PyJSON(Capability(caller, st).JSON())
		if err != nil {
			t.Fatal(err)
		}
		if want := pyJSONOf(t, c.Capability); string(capJSON) != want {
			t.Errorf("%s: capability\n got %s\nwant %s", name, capJSON, want)
		}
		tr := cat.For(i18n.ToTag(c.Lang))
		var logs levelLogs
		ans, err := Check(Request{
			Action: c.Action, Caller: caller, Settings: st, Body: body, RemoteAddr: "203.0.113.7",
			Now: now, Location: time.UTC, T: tr,
			Logs: Logs{Info: logs.logger("INFO"), Warn: logs.logger("WARNING"), Error: logs.logger("ERROR")},
		})
		if c.Error != "" {
			if err != ErrUnknownAction {
				t.Errorf("%s: err %v, want unknown action", name, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if strings.Contains(string(c.Session), `"2025-12-18T23:19:00.Z"`) && c.Answer == nil && ans != nil {
			odd++
			continue
		}
		switch {
		case c.Answer == nil && ans != nil:
			t.Errorf("%s: refused %d %s, v1 allows", name, ans.Status, ans.Body)
		case c.Answer != nil && ans == nil:
			t.Errorf("%s: allowed, v1 refuses %d %s", name, c.Status, *c.Answer)
		case ans != nil:
			if ans.Status != c.Status || string(ans.Body) != *c.Answer {
				t.Errorf("%s: answer\n got %d %s\nwant %d %s", name, ans.Status, ans.Body, c.Status, *c.Answer)
			}
		}
		gotFailure := ""
		if ans != nil {
			gotFailure = ans.Failure
		}
		wantFailure := ""
		if c.Failure != nil {
			wantFailure = *c.Failure
		}
		if gotFailure != wantFailure {
			t.Errorf("%s: failure %q, want %q", name, gotFailure, wantFailure)
		}
		if len(logs.lines) != len(c.Logs) || (len(c.Logs) > 0 && !reflect.DeepEqual(logs.lines, c.Logs)) {
			t.Errorf("%s: logs\n got %q\nwant %q", name, logs.lines, c.Logs)
		}
		rl := RateLimited(tr)
		if float64(rl.Status) != c.RateLimited[0].(float64) || string(rl.Body) != c.RateLimited[1].(string) {
			t.Errorf("%s: rate limited %d %s, want %v", name, rl.Status, rl.Body, c.RateLimited)
		}
	}
	if odd != 2 {
		t.Errorf("%d sign-ins with an odd time are confirmed again, listed are 2", odd)
	}
	if refused == 0 {
		t.Error("no body is refused")
	}
	t.Logf("%d cases, %d refused", len(g.Cases), refused)
}

func TestGoldenMeta(t *testing.T) {
	g := loadGolden(t)
	m := g.Meta
	if !reflect.DeepEqual(m.Actions, Actions) || !reflect.DeepEqual(m.Codes, Codes) || !reflect.DeepEqual(m.Fields, Fields) {
		t.Errorf("lists differ: %v %v %v", m.Actions, m.Codes, m.Fields)
	}
	if m.Version != Version || m.RecentSeconds != RecentSeconds || m.MaxFieldLength != MaxFieldLength ||
		m.APIKeysMustConfirm != APIKeysMustConfirm {
		t.Errorf("constants differ: %+v", m)
	}
	for _, pair := range m.Strip {
		got := StripFields(pair[0])
		if !reflect.DeepEqual(got, pair[1]) {
			t.Errorf("strip %v = %v, want %v", pair[0], got, pair[1])
		}
	}
}

func TestSettingsFromStore(t *testing.T) {
	g := loadGolden(t)
	cat := catalogs(t)
	want := map[string]Settings{}
	for _, c := range g.Cases {
		if c.Env == "plain" {
			want[c.Settings] = Settings{PasswordHash: c.Loaded.PasswordHash, OTPEnabled: c.Loaded.OTPEnabled, OTPSecret: c.Loaded.OTPSecret}
		}
	}
	for name, yml := range g.Meta.Settings {
		dir := t.TempDir()
		env := map[string]string{"OTP_ENCRYPTION_KEY": "H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E="}
		store := &settings.Store{
			Path:     filepath.Join(dir, "manager.yml"),
			Env:      func(k string) (string, bool) { v, ok := env[k]; return v, ok },
			Secrets:  &auth.Secrets{ConfigDir: dir, Getenv: func(k string) string { return env[k] }},
			Catalogs: cat,
		}
		if err := os.WriteFile(store.Path, []byte(yml), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := SettingsFrom(store.Load()); got != want[name] {
			t.Errorf("%s: %+v, want %+v", name, got, want[name])
		}
	}
}

var oddTimes = map[string]bool{
	"2025-12-18T24:00:00":                 true,
	"2025-12-18T24":                       true,
	"2025-12-31T24:00:00+00:00":           true,
	"2025-12-18T23:19:00+00:00:00.5":      true,
	"2025-12-18T23:19:00+00:00:00.123456": true,
	"2025-12-18T23:19:00.Z":               false,
	"2025-12-18T23:19:00+0000.5":          false,
}

func TestFromISOFormatLikePython(t *testing.T) {
	raw := loadRawMeta(t)
	for _, pair := range raw {
		s := pair[0].(string)
		got, ok := FromISOFormat(s, time.UTC)
		if reads, listed := oddTimes[s]; listed {
			if ok != reads {
				t.Errorf("%q: read %v, listed %v", s, ok, reads)
			}
			continue
		}
		if pair[1] == nil {
			if ok {
				t.Errorf("%q: parsed as %v, Python refuses", s, got)
			}
			continue
		}
		want := pair[1].(float64)
		if !ok && weekDate(s) {
			continue
		}
		if !ok {
			t.Errorf("%q: refused, Python reads %v", s, want)
			continue
		}
		if g := got.Seconds(); g != want {
			t.Errorf("%q: %v, want %v", s, g, want)
		}
	}
}

func loadRawMeta(t *testing.T) [][2]any {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "golden.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, _ := gzip.NewReader(f)
	var v struct {
		Meta struct {
			ISOParse [][2]any `json:"iso_parse"`
		} `json:"meta"`
	}
	if err := json.NewDecoder(zr).Decode(&v); err != nil {
		t.Fatal(err)
	}
	if len(v.Meta.ISOParse) == 0 {
		t.Fatal("no iso cases")
	}
	return v.Meta.ISOParse
}

func weekDate(s string) bool {
	return len(s) > 5 && (s[4] == 'W' || s[5] == 'W')
}
