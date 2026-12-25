package dashboardapi

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

const testKey = "tm_dash_key_0123456789abcdef"

func configGate(t *testing.T, known map[string]bool) (func(method, query, body string) *httptest.ResponseRecorder, string) {
	t.Helper()
	dir := t.TempDir()
	sum := sha256.Sum256([]byte(testKey))
	path := filepath.Join(dir, "manager.yml")
	os.WriteFile(path, []byte("setup_complete: true\nauth_enabled: true\npassword_hash: x\napi_keys:\n- {id: k1, name: t, hash: 'sha256:"+
		hex.EncodeToString(sum[:])+"', preview: x, created_at: ''}\n"), 0o600)
	getenv := func(k string) string { return map[string]string{"SETTINGS_PATH": path}[k] }
	store := &settings.Store{Path: path, Env: func(k string) (string, bool) { v := getenv(k); return v, v != "" }, Secrets: &auth.Secrets{ConfigDir: dir, Getenv: getenv}}
	api := &API{Settings: store, AppDir: dir, AgentProblem: func(c *gate.Call, id string) *gate.Reply {
		if known[id] {
			return nil
		}
		r := gate.JSONReply(404, map[string]any{"ok": false})
		return &r
	}}
	g, err := gate.New(gate.Config{AppDir: dir, SecretKey: []byte("dash-secret-key-0123456789abcdef0"), Getenv: getenv, LocaleDir: viewtest.LocaleDir(t),
		Handlers: api.Handlers(), Rates: &auth.RateStore{ConfigDir: dir}, Error: log.New(&strings.Builder{}, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	return func(method, query, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://localhost/api/dashboard/config"+query, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Api-Key", testKey)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return w
	}, filepath.Join(dir, "dashboard.yml")
}

func TestOnlyKnownAgentsGetAScope(t *testing.T) {
	do, file := configGate(t, map[string]bool{"a1": true})
	for _, c := range [][2]string{{"?server=nope", `{}`}, {"", `{"server": "nope"}`}, {"", `{"server": "unsure"}`}, {"?server=a1", `{"server": "nope"}`}} {
		if w := do("POST", c[0], c[1]); w.Code != 404 {
			t.Errorf("%v: %d %s", c, w.Code, w.Body)
		}
	}
	if _, err := os.Stat(file); err == nil {
		t.Errorf("a scope was written by Go")
	}
	if w := do("POST", "?server=a1", `{"custom_groups": ["x"]}`); w.Code != 200 {
		t.Errorf("known agent: %d %s", w.Code, w.Body)
	}
}

func TestARefusedSaveAnswers409(t *testing.T) {
	do, file := configGate(t, nil)
	os.Mkdir(file, 0o755)
	w := do("POST", "", `{"custom_groups": ["x"]}`)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "dashboard.yml could not be parsed, so nothing was saved") || !strings.Contains(w.Body.String(), "Is a directory") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), filepath.Dir(file)) {
		t.Errorf("the folder is in the answer: %s", w.Body)
	}
}

const pythonSaves = `
import sys, threading
sys.path.insert(0, sys.argv[1])
import host_v1
host_v1.use()
import app as tm
def save(i):
    tm._write_groups_config({'custom_groups': ['py%d' % i], 'route_overrides': {}}, 'py%d' % i)
ts = [threading.Thread(target=save, args=(i,)) for i in range(20)]
[t.start() for t in ts]; [t.join() for t in ts]
print('done')
`

func TestSavesFromGoAndPythonShareTheLock(t *testing.T) {
	python := os.Getenv("TM_PYTHON")
	if python == "" {
		python = "python3"
	}
	tools, _ := filepath.Abs(filepath.Join("..", "..", "contract", "tools"))
	if out, err := exec.Command(python, "-c", "import flask, ruamel.yaml, babel").CombinedOutput(); err != nil {
		if os.Getenv("TM_PYTHON") != "" {
			t.Fatalf("TM_PYTHON: %v\n%s", err, out)
		}
		t.Skip("no Python with the v1 requirements")
	}
	known := map[string]bool{}
	for i := range 20 {
		known[fmt.Sprintf("go%d", i)] = true
	}
	do, file := configGate(t, known)
	dir := filepath.Dir(file)
	os.WriteFile(filepath.Join(dir, "dynamic.yml"), []byte("http: {}\n"), 0o644)
	cmd := exec.Command(python, "-c", pythonSaves, tools)
	cmd.Env = append(os.Environ(), "SETTINGS_PATH="+filepath.Join(dir, "manager.yml"), "CONFIG_PATHS="+filepath.Join(dir, "dynamic.yml"), "BACKUP_DIR="+filepath.Join(dir, "backups"),
		"SECRET_KEY=dash-secret-key-0123456789abcdef0", "GIT_CONFIG_GLOBAL="+filepath.Join(dir, "gitconfig"), "PYTHONDONTWRITEBYTECODE=1", "TRAEFIK_API_URL=http://traefik.invalid")
	out := make(chan error, 1)
	go func() {
		b, err := cmd.CombinedOutput()
		if err == nil && !strings.Contains(string(b), "done") {
			err = fmt.Errorf("%s", b)
		} else if err != nil {
			err = fmt.Errorf("%w\n%s", err, b)
		}
		out <- err
	}()
	var perr error
	for running := true; running; {
		select {
		case perr = <-out:
			running = false
		default:
		}
		for i := range 20 {
			if w := do("POST", fmt.Sprintf("?server=go%d", i), fmt.Sprintf(`{"custom_groups": ["go%d"]}`, i)); w.Code != 200 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
		}
	}
	if perr != nil {
		t.Fatal(perr)
	}
	for i := range 20 {
		for _, who := range []string{"go", "py"} {
			if w := do("GET", fmt.Sprintf("?server=%s%d", who, i), ""); !strings.Contains(w.Body.String(), fmt.Sprintf(`"%s%d"`, who, i)) {
				t.Errorf("%s%d lost: %s", who, i, w.Body)
			}
		}
	}
}

func TestBodiesNestedTooDeepAreRefused(t *testing.T) {
	do, file := configGate(t, nil)
	w := do("POST", "", `{"custom_groups": [`+strings.Repeat("[", 2000)+strings.Repeat("]", 2000)+`]}`)
	if _, err := os.Stat(file); w.Code != 400 || err == nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
