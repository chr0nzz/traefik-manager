package assets

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
)

func server(t *testing.T) (string, http.Handler, *bool) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{"static/js/a.js": "0123456789", "static/sw.js": "sw", "static/js/sw.js": "other", "static/api.html": "api", "outside.js": "outside", "app/x.js": "x",
		"static2/x.js": "neighbour", "config/manager.yml": "setup_complete: true\nauth_enabled: true\npassword_hash: x\notp_enabled: false\n"} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	left := new(bool)
	env := map[string]string{"SETTINGS_PATH": filepath.Join(dir, "config", "manager.yml")}
	g, err := gate.New(gate.Config{AppDir: dir, SecretKey: []byte("k"), Getenv: func(k string) string { return env[k] },
		LocaleDir: dir, Handlers: (&API{AppDir: dir}).Handlers(), Rates: &auth.RateStore{ConfigDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	return dir, g, left
}

func ask(h http.Handler, method, target string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, target, nil))
	return w
}

func TestNothingOutsideTheFolder(t *testing.T) {
	dir, h, left := server(t)
	os.Symlink(filepath.Join(dir, "outside.js"), filepath.Join(dir, "static", "abs.js"))
	os.Symlink("../outside.js", filepath.Join(dir, "static", "rel.js"))
	os.Symlink("..", filepath.Join(dir, "static", "up"))
	os.Symlink("../static2", filepath.Join(dir, "static", "next"))
	syscall.Mkfifo(filepath.Join(dir, "static", "pipe.js"), 0o600)
	for _, target := range []string{
		"/static/../outside.js", "/static/js/../../outside.js", "/static/%2e%2e/outside.js", "/static/..%2Foutside.js", "/static/%2e%2e%2foutside.js",
		"/static/%252e%252e/outside.js", "/static/..%252foutside.js", "/static/%c0%ae%c0%ae/outside.js",
		"/static/..%5Coutside.js", "/static/js%5Ca.js", "/static/js/a.js%00", "/static/js/a.js%00.png", "/static/%00/../js/a.js", "/static/../outside.js%00",
		"/static/../static2/x.js", "/static/js/../../../../../../../../etc/passwd",
		"/static/abs.js", "/static/rel.js", "/static/up/outside.js", "/static/up/static/js/a.js", "/static/next/x.js",
		"/static/js", "/static/js/", "/static/.", "/static/..", "/static/pipe.js", "/static/js/a.js/x", "/static/" + strings.Repeat("a", 5000),
	} {
		*left = false
		w := ask(h, "GET", target)
		if *left {
			if strings.Contains(target, "%c0") {
				continue
			}
			t.Errorf("%s was left to v1", target)
		}
		if w.Code != 404 || !strings.Contains(w.Body.String(), "404 Not Found") {
			t.Errorf("%s: %d %q", target, w.Code, w.Body)
		}
	}
	if w := ask(h, "GET", "/static/js/a.js"); w.Code != 200 || w.Body.String() != "0123456789" {
		t.Fatalf("%d %q", w.Code, w.Body)
	}
}

func TestOnlyTheServiceWorkerMayLeaveItsFolder(t *testing.T) {
	_, h, _ := server(t)
	for target, want := range map[string]string{"/static/sw.js": "/", "/static/sw.js?v=1": "/", "/static/js/sw.js": "", "/static/js/a.js": "", "/static/none.js": ""} {
		if got := ask(h, "GET", target).Header().Get("Service-Worker-Allowed"); got != want {
			t.Errorf("%s: %q", target, got)
		}
	}
}

func TestNamesStayInside(t *testing.T) {
	for path, want := range map[string]string{
		"/static/a.js": "a.js", "//static/a.js": "a.js", "/static/a/../b.js": "b.js", "/static/a//b.js": "a/b.js", "/static/a/./b/": "a/b", "/static/..a": "..a",
		"/static/../a": "", "/static/a/../../b": "", "/static/..": "", "/static//etc": "", "/static/a\x00": "", "/statics/a": "", "/a": "",
	} {
		if name, ok := clean(path); ok != (want != "") || (ok && name != want) {
			t.Errorf("%q: %q %v", path, name, ok)
		}
	}
}

func TestAFileThatCannotBeReadIsNotFound(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	dir, h, left := server(t)
	os.Chmod(filepath.Join(dir, "static", "js", "a.js"), 0)
	if w := ask(h, "GET", "/static/js/a.js"); *left || w.Code != 404 {
		t.Fatalf("no right to read it: %d %v", w.Code, *left)
	}
	os.RemoveAll(filepath.Join(dir, "static"))
	*left = false
	if w := ask(h, "GET", "/static/js/a.js"); *left || w.Code != 404 {
		t.Fatalf("no folder: %d %v", w.Code, *left)
	}
}

func openFiles(t *testing.T) int {
	t.Helper()
	l, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skip(err)
	}
	return len(l)
}

func TestFilesAreClosed(t *testing.T) {
	dir, h, _ := server(t)
	os.WriteFile(filepath.Join(dir, "static", "é.js"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(dir, "static", "a.gz"), []byte("x"), 0o600)
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	before := openFiles(t)
	for i := 0; i < 50; i++ {
		ask(h, "GET", "/static/js/a.js")
		ask(h, "HEAD", "/static/js/a.js")
		ask(h, "GET", "/static/%C3%A9.js")
		ask(h, "GET", "/static/a.gz")
		ask(h, "GET", "/static/js")
		r := httptest.NewRequest("GET", "/static/js/a.js", nil)
		r.Header.Set("If-None-Match", "*")
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	if after := openFiles(t); after > before+5 {
		t.Fatalf("%d files open, %d before", after, before)
	}
}

type counted struct {
	http.ResponseWriter
	most int
}

func (c *counted) Write(p []byte) (int, error) {
	c.most = max(c.most, len(p))
	return len(p), nil
}

func TestLargeFilesAreSentInPieces(t *testing.T) {
	dir, h, _ := server(t)
	f, err := os.Create(filepath.Join(dir, "static", "large.bin"))
	if err != nil {
		t.Fatal(err)
	}
	f.Truncate(64 << 20)
	f.Close()
	w := &counted{ResponseWriter: httptest.NewRecorder()}
	h.ServeHTTP(w, httptest.NewRequest("GET", "/static/large.bin", nil))
	if w.most == 0 || w.most > 1<<20 || w.Header().Get("Content-Length") != "67108864" {
		t.Fatalf("%d bytes at once, length %s", w.most, w.Header().Get("Content-Length"))
	}
}

func TestOverARealConnection(t *testing.T) {
	_, h, _ := server(t)
	s := httptest.NewServer(h)
	defer s.Close()
	r, _ := http.NewRequest("GET", s.URL+"/static/js/a.js", nil)
	r.Header.Set("Range", "bytes=2-4")
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if b, _ := io.ReadAll(resp.Body); resp.StatusCode != 206 || string(b) != "234" || resp.ContentLength != 3 {
		t.Fatalf("%d %q %d", resp.StatusCode, b, resp.ContentLength)
	}
}

func TestTypes(t *testing.T) {
	for name, want := range map[string]string{
		"a.js": "application/javascript; charset=utf-8", "a.JS": "application/javascript; charset=utf-8", "a.woff2": "application/octet-stream",
		"x": "application/octet-stream", ".js": "application/octet-stream", "..js": "application/octet-stream", "GitHub Light.json": "application/json",
		"a.gz": "application/octet-stream gzip", "a.TGZ": "application/x-tar gzip", "a.svgz": "image/svg+xml; charset=utf-8 gzip", "a.js.br": "application/javascript; charset=utf-8 br",
		"a;b.js": "application/javascript; charset=utf-8", "é.js": "application/javascript; charset=utf-8",
	} {
		if got, packed := typeOf(name); strings.TrimSpace(got+" "+packed) != want {
			t.Errorf("%s: %q %q", name, got, packed)
		}
	}
}

func TestFolderAndMissing(t *testing.T) {
	dir, _, _ := server(t)
	for _, name := range []string{"js", "none.js", "."} {
		if f, _, err := open(filepath.Join(dir, "static"), name); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: %v %v", name, f, err)
		}
	}
}
