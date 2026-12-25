package toolsapi

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

const testKey = "tm_tools_key_0123456789abcdef"

type fixedSalt string

func (s fixedSalt) Salt() string { return string(s) }

type bench struct {
	g    *gate.Gate
	logs bytes.Buffer
}

func newBench(t *testing.T, a *API, env map[string]string) *bench {
	t.Helper()
	b := &bench{}
	dir := t.TempDir()
	sum := sha256.Sum256([]byte(testKey))
	os.WriteFile(filepath.Join(dir, "manager.yml"), []byte("setup_complete: true\nauth_enabled: true\npassword_hash: x\napi_keys:\n- {id: k1, name: t, hash: 'sha256:"+
		hex.EncodeToString(sum[:])+"', preview: x, created_at: ''}\n"), 0o600)
	vals := map[string]string{"SETTINGS_PATH": filepath.Join(dir, "manager.yml")}
	for k, v := range env {
		vals[k] = v
	}
	l := log.New(&b.logs, "", 0)
	g, err := gate.New(gate.Config{AppDir: dir, SecretKey: []byte("tools-secret-key-0123456789abcdef"), Getenv: func(k string) string { return vals[k] },
		LocaleDir: viewtest.LocaleDir(t), Info: l, Warn: l, Error: l, Handlers: a.Handlers(), Rates: &auth.RateStore{ConfigDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	b.g = g
	return b
}

func (b *bench) do(method, path string, body any) (int, map[string]any, *httptest.ResponseRecorder) {
	raw := ""
	if body != nil {
		j, _ := json.Marshal(body)
		raw = string(j)
	}
	r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Api-Key", testKey)
	w := httptest.NewRecorder()
	b.g.ServeHTTP(w, r)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out, w
}

func TestHashesLikeV1AndOpenSSL(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "views.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Apr1 [][3]string `json:"apr1"`
	}
	if err := json.NewDecoder(zr).Decode(&v); err != nil {
		t.Fatal(err)
	}
	if len(v.Apr1) < 200 {
		t.Fatalf("%d hashes", len(v.Apr1))
	}
	for _, c := range v.Apr1 {
		pw, _ := hex.DecodeString(c[0])
		if got := apr1(string(pw), c[1]); got != c[2] {
			t.Errorf("%s %s: %s, want %s", c[0], c[1], got, c[2])
		}
	}
}

func TestPasswordsAreHashedAsUTF8(t *testing.T) {
	b := newBench(t, &API{Random: fixedSalt("abcdefgh")}, nil)
	for _, pw := range []string{"é", "你好", "😀"} {
		code, out, _ := b.do("POST", "/api/tools/htpasswd", map[string]string{"username": "u", "password": pw})
		if want := "u:" + apr1(pw, "abcdefgh"); code != 200 || out["hash"] != want {
			t.Errorf("%q: %d %v, want %s", pw, code, out, want)
		}
	}
}

func TestNamesThatWouldChangeTheUserListAreRefused(t *testing.T) {
	b := newBench(t, &API{}, nil)
	for _, bad := range []string{"a:b", ":", "a\nb", "a\rb", "a\r\nroot:x", "a\vb", "a\fb", "a\x1cb", "a\x1db", "a\x1eb", "a\u0085b", "a\u2028b", "a\u2029b"} {
		for _, c := range []struct {
			path string
			body map[string]string
		}{
			{"/api/tools/htpasswd", map[string]string{"username": bad, "password": "s3cret-pw"}},
			{"/api/tools/digestauth", map[string]string{"username": bad, "realm": "r", "password": "s3cret-pw"}},
			{"/api/tools/digestauth", map[string]string{"username": "u", "realm": bad, "password": "s3cret-pw"}},
		} {
			code, out, w := b.do("POST", c.path, c.body)
			if code != 400 || out["ok"] != false || out["error"] != badName || out["hash"] != nil {
				t.Errorf("%s %q: %d %v", c.path, c.body, code, out)
			}
			if strings.Contains(w.Body.String(), "s3cret-pw") {
				t.Errorf("password in the answer: %s", w.Body)
			}
		}
	}
}

func TestLongPasswordsAreRefusedBeforeHashing(t *testing.T) {
	b := newBench(t, &API{}, nil)
	code, out, _ := b.do("POST", "/api/tools/htpasswd", map[string]string{"username": "u", "password": strings.Repeat("a", maxPassword+1)})
	if code != 400 || out["error"] != longSecret {
		t.Fatalf("%d %v", code, out)
	}
	if code, out, _ = b.do("POST", "/api/tools/htpasswd", map[string]string{"username": "u", "password": strings.Repeat("a", maxPassword)}); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
}

func TestPasswordsStayOutOfTheLogs(t *testing.T) {
	b := newBench(t, &API{}, nil)
	for _, body := range []map[string]any{
		{"username": "u", "realm": "r", "password": "s3cret-pw"}, {"username": "", "realm": "r", "password": "s3cret-pw"},
		{"username": "a:b", "realm": "r", "password": "s3cret-pw"}, {"username": 5, "realm": "r", "password": "s3cret-pw"},
	} {
		for _, path := range []string{"/api/tools/htpasswd", "/api/tools/digestauth"} {
			if _, _, w := b.do("POST", path, body); strings.Contains(w.Body.String(), "s3cret-pw") {
				t.Errorf("password in the answer of %s: %s", path, w.Body)
			}
		}
	}
	if s := b.logs.String(); strings.Contains(s, "s3cret-pw") || !strings.Contains(s, "/api/tools/htpasswd") {
		t.Errorf("log lines %q", s)
	}
}

func TestSaltsComeFromTheWholeAlphabet(t *testing.T) {
	seen, salts := map[byte]int{}, map[string]bool{}
	for range 4000 {
		s := CryptoRandom{}.Salt()
		if len(s) != 8 || salts[s] {
			t.Fatalf("salt %q", s)
		}
		salts[s] = true
		for i := range s {
			if strings.IndexByte(saltChars, s[i]) < 0 {
				t.Fatalf("salt %q", s)
			}
			seen[s[i]]++
		}
	}
	if len(seen) != 64 {
		t.Fatalf("%d different characters", len(seen))
	}
	for ch, n := range seen {
		if n < 300 || n > 700 {
			t.Errorf("%q came %d times of 500 expected", ch, n)
		}
	}
}

func TestPagesUnderABasePath(t *testing.T) {
	app := t.TempDir()
	os.Mkdir(filepath.Join(app, "static"), 0o755)
	os.WriteFile(filepath.Join(app, "static", "api.html"), []byte("<p>docs</p>"), 0o644)
	os.WriteFile(filepath.Join(app, "static", "openapi.yaml"), []byte("version: 0\n"), 0o644)
	b := newBench(t, &API{AppDir: app}, map[string]string{"BASE_PATH": "/tm"})
	for _, path := range []string{"/tm/api", "/api", "/tm/openapi.yaml", "/de/api"} {
		code, _, w := b.do("GET", path, nil)
		if code != 200 || w.Body.Len() == 0 {
			t.Errorf("%s: %d %q", path, code, w.Body)
		}
	}
	os.Remove(filepath.Join(app, "static", "api.html"))
	os.Symlink("/etc/hostname", filepath.Join(app, "static", "api.html"))
	if code, _, w := b.do("GET", "/api", nil); code != 404 {
		t.Errorf("a linked page is shown: %d %s", code, w.Body)
	}
}
