package gate

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/flaskcookie"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/localetest"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

type probeCase struct {
	YAML       string   `json:"yaml"`
	Auth       bool     `json:"auth_enabled"`
	OIDC       bool     `json:"oidc_enabled"`
	Epoch      int64    `json:"session_epoch"`
	MustChange bool     `json:"must_change_password"`
	Setup      bool     `json:"setup_complete"`
	Hashes     []string `json:"api_key_hashes"`
	Lang       string   `json:"default_language"`
	Unusable   bool     `json:"unusable"`
	Answers    []int    `json:"answers"`
}

type probeRequests struct {
	SecretKey  string              `json:"secret_key"`
	Now        float64             `json:"now"`
	Inactivity int                 `json:"inactivity_minutes"`
	Cookies    map[string]string   `json:"cookies"`
	Callers    [][]any             `json:"callers"`
	Envs       []map[string]string `json:"envs"`
	Routes     [][2]string         `json:"routes"`
	Answers    [][4]any            `json:"answers"`
}

type probeFile struct {
	Compiled []string      `json:"compiled"`
	Requests probeRequests `json:"requests"`
	Cases    []probeCase   `json:"cases"`
}

func loadProbes(t *testing.T) probeFile {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "probes.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var v probeFile
	if err := json.NewDecoder(gz).Decode(&v); err != nil {
		t.Fatal(err)
	}
	if len(v.Cases) < 5000 {
		t.Fatalf("only %d probes", len(v.Cases))
	}
	return v
}

var probeDiffers = map[string]string{
	"--- !!binary ''\n":             "empty bytes instead of settings: locked",
	"--- !!binary ~\n":              "empty bytes instead of settings: locked",
	"auth_enabled: !!binary \"\"\n": "empty bytes: sign-in stays on",
}

var partLine = regexp.MustCompile(`(?m)^---[ \t\r\f\v]*$`)

func onePartIsBroken(text string) bool {
	parts := partLine.Split(text, -1)
	broken := 0
	for _, part := range parts {
		if _, err := settings.Document([]byte(strings.TrimSpace(part))); err != nil && !strings.Contains(err.Error(), "not a map") {
			broken++
		}
	}
	return len(parts) > 1 && broken > 0 && broken < len(parts)
}

const partDiffers = "one of several documents cannot be read: locked"

func probeDiffersFor(c probeCase) string {
	if why := probeDiffers[c.YAML]; why != "" {
		return why
	}
	if c.Unusable && strings.Contains(c.YAML, "\n  : docker: false\n") {
		return "v1's loader kept %YAML 1.1 from the file before, alone it reads this file with the same values"
	}
	if !c.Unusable && onePartIsBroken(c.YAML) && parseSettings([]byte(c.YAML), func(string) string { return "" }).Locked != nil {
		return partDiffers
	}
	return ""
}

func TestHostileSettingsAreReadLikeV1OrLocked(t *testing.T) {
	v := loadProbes(t)
	cat := i18n.Load(localetest.Dir(t))
	locked, parts := 0, 0
	for _, c := range v.Cases {
		v1 := v1Read{Auth: c.Auth, OIDC: c.OIDC, Epoch: c.Epoch, MustChange: c.MustChange, Setup: c.Setup,
			Hashes: c.Hashes, Lang: c.Lang, Fallback: c.Unusable}
		if c.Unusable {
			locked++
		}
		msgs := compareV1([]byte(c.YAML), "", v1, cat)
		if why := probeDiffersFor(c); why != "" {
			if why == partDiffers {
				parts++
			}
			if len(msgs) == 0 {
				t.Errorf("%.300q is equal now, take it off the list: %s", c.YAML, why)
			}
			continue
		}
		for _, msg := range msgs {
			t.Errorf("%.300q: %s", c.YAML, msg)
		}
	}
	if parts != 12 {
		t.Errorf("%d files with one broken document", parts)
	}
	t.Logf("%d files, %d of them nobody can use", len(v.Cases), locked)
}

func TestProbeRequestsMatchV1(t *testing.T) {
	v := loadProbes(t)
	rq := v.Requests
	if len(rq.Envs) < 4 || len(rq.Routes) < 3 || len(rq.Callers) < 5 {
		t.Fatalf("request matrix too small: %d envs, %d routes, %d callers", len(rq.Envs), len(rq.Routes), len(rq.Callers))
	}
	loc := localetest.Dir(t)
	now := time.Unix(0, int64(rq.Now*1e9))
	type envGate struct {
		g    *Gate
		path string
		dir  string
	}
	gates := make([]envGate, len(rq.Envs))
	for i, e := range rq.Envs {
		dir := t.TempDir()
		path := filepath.Join(dir, "manager.yml")
		env := map[string]string{"SETTINGS_PATH": path, "INACTIVITY_TIMEOUT_MINUTES": fmt.Sprint(rq.Inactivity)}
		for k, val := range e {
			env[k] = val
		}
		g, err := New(Config{AppDir: dir, SecretKey: []byte(rq.SecretKey), LocaleDir: loc,
			Getenv: func(k string) string { return env[k] }, Now: func() time.Time { return now },
			Handlers: everywhere(sentinel{}), Rates: &auth.RateStore{ConfigDir: dir}})
		if err != nil {
			t.Fatal(err)
		}
		gates[i] = envGate{g, path, dir}
	}
	type tally struct{ files, requests, refused, served, locked, stricter, looser, differ, crashed int }
	getenv := func(string) string { return "" }
	tallies := map[bool]*tally{}
	shown := 0
	report := func(format string, args ...any) {
		if shown < 40 {
			t.Errorf(format, args...)
		}
		shown++
	}
	for _, c := range v.Cases {
		if probeDiffersFor(c) != "" {
			continue
		}
		blob := []byte(c.YAML)
		isLocked := parseSettings(blob, getenv).Locked != nil
		tl := tallies[isLocked]
		if tl == nil {
			tl = &tally{}
			tallies[isLocked] = tl
		}
		tl.files++
		for _, eg := range gates {
			os.WriteFile(eg.path, blob, 0o600)
		}
		idx := 0
		for ei, eg := range gates {
			for _, route := range rq.Routes {
				for _, caller := range rq.Callers {
					want := rq.Answers[c.Answers[idx]]
					idx++
					tl.requests++
					name, sess := caller[0].(string), caller[1].(string)
					body := ""
					if route[0] == "POST" {
						body = "{}"
					}
					r := httptest.NewRequest(route[0], "http://localhost"+route[1], strings.NewReader(body))
					r.RemoteAddr = "192.0.2.10:4242"
					if body != "" {
						r.Header.Set("Content-Type", "application/json")
					}
					for k, hv := range caller[2].(map[string]any) {
						r.Header.Set(k, hv.(string))
					}
					if sess != "" {
						r.AddCookie(&http.Cookie{Name: "session", Value: flaskcookie.Translate(rq.Cookies[sess], []byte(rq.SecretKey), now)})
					}
					w := httptest.NewRecorder()
					eg.g.ServeHTTP(w, r)
					id := fmt.Sprintf("%q env %v %s %s %s", c.YAML, rq.Envs[ei], route[0], route[1], name)
					v1Status := int(want[0].(float64))
					switch w.Code {
					case http.StatusTeapot:
						tl.served++
						if v1Status == http.StatusInternalServerError && rq.Envs[ei]["AUTH_ENABLED"] == "false" {
							tl.crashed++
							continue
						}
						if isLocked && route[1] != "/" || v1Status != forwarded {
							tl.looser++
							report("%s: a Go handler answered, v1 answers %d (locked %v)", id, v1Status, isLocked)
						}
					case http.StatusServiceUnavailable:
						tl.locked++
						if !isLocked || v1Status != forwarded {
							tl.differ++
							report("%s: 503, v1 answers %d (locked %v)", id, v1Status, isLocked)
						}
					default:
						tl.refused++
						if v1Status == forwarded {
							tl.stricter++
							report("%s: Go refused with %d, v1 allows", id, w.Code)
							continue
						}
						if v1Status == http.StatusInternalServerError {
							tl.crashed++
							continue
						}
						kind := ""
						if sc := w.Header().Get("Set-Cookie"); sc != "" {
							kind = "set"
							if strings.HasPrefix(sc, "session=;") {
								kind = "clear"
							}
						}
						if w.Code != v1Status || w.Header().Get("Location") != want[1].(string) || w.Body.String() != want[2].(string) || kind != want[3].(string) {
							tl.differ++
							report("%s: Go %d %q %q cookie %q, v1 %v", id, w.Code, w.Header().Get("Location"), w.Body.String(), kind, want)
						}
					}
				}
			}
		}
		for _, eg := range gates {
			if _, err := os.Stat(filepath.Join(eg.dir, auth.RateStoreFile)); err == nil {
				t.Fatalf("%q: the gate charged a rate limit", c.YAML)
			}
		}
	}
	var total tally
	for isLocked, tl := range tallies {
		t.Logf("locked %v: %d files, %d requests, %d refused, %d served, %d answered 503; %d stricter, %d looser, %d other differences, %d refused where v1 answers 500",
			isLocked, tl.files, tl.requests, tl.refused, tl.served, tl.locked, tl.stricter, tl.looser, tl.differ, tl.crashed)
		total.stricter += tl.stricter
		total.looser += tl.looser
		total.differ += tl.differ
	}
	if total.stricter+total.looser+total.differ != 0 {
		t.Fatalf("%+v", total)
	}
	if tallies[true] == nil || tallies[true].files < 400 || tallies[true].locked < 1000 || tallies[false].files < 3000 {
		t.Fatal("too few files")
	}
}

func TestHostileFilesConvertWithTheSameSettings(t *testing.T) {
	v := loadProbes(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.yml")
	env := func(string) string { return "" }
	secrets := &auth.Secrets{ConfigDir: dir, Getenv: env}
	loaded := func() (string, bool) {
		s := &settings.Store{Path: path, Env: func(string) (string, bool) { return "", false }, Secrets: secrets}
		m, bad := s.LoadState()
		out := ""
		for _, it := range m {
			out += fmt.Sprintf("%s=%#v\n", it.Key, it.Value)
		}
		return madeID.ReplaceAllString(out, "ch_"), bad != ""
	}
	converted, locked, same, kept := 0, 0, 0, 0
	for _, c := range v.Cases {
		os.Remove(path + ".before-json")
		os.WriteFile(path, []byte(c.YAML), 0o600)
		before, bad := loaded()
		gateBefore := fmt.Sprintf("%+v", parseSettings([]byte(c.YAML), env))
		s := &settings.Store{Path: path, Env: func(string) (string, bool) { return "", false }, Secrets: secrets}
		done, err := s.Convert()
		now, _ := os.ReadFile(path)
		if !done {
			if string(now) != c.YAML {
				t.Errorf("%q: not converted, but changed to %q", c.YAML, now)
			}
			switch {
			case bad:
				locked++
			case err != nil:
				kept++
				t.Logf("%.80q stays: %v", c.YAML, err)
			default:
				same++
			}
			continue
		}
		converted++
		after, badNow := loaded()
		if gateAfter := fmt.Sprintf("%+v", parseSettings(now, env)); bad || badNow || after != before || gateAfter != gateBefore {
			t.Errorf("%q: other settings as JSON\n%s\n%s", c.YAML, gateBefore, gateAfter)
		}
	}
	t.Logf("%d converted, %d nobody can read, %d empty or JSON already, %d stay in YAML", converted, locked, same, kept)
	if converted < 2000 || locked < 500 || kept > 50 {
		t.Error("unexpected numbers")
	}
}

var madeID = regexp.MustCompile(`ch_[0-9a-f]{8}`)
