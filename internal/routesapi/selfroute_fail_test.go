package routesapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/routes"
)

type afterDecide struct {
	selfRouteHandler
	run func()
}

func (h afterDecide) Decide(c *gate.Call) bool {
	ok := h.selfRouteHandler.Decide(c)
	if ok {
		h.run()
	}
	return ok
}

func treeGate(t *testing.T, after func(tree string)) (*helpGate, string) {
	var h *helpGate
	tree := filepath.Join(t.TempDir(), "tree")
	if err := os.Mkdir(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(tree, 0o755) })
	h = newWrappedGate(t, "", nil, func(h *helpGate, m map[string]gate.Handler) {
		h.env["CONFIG_DIR"] = tree
		if after != nil {
			m["api_save_self_route"] = afterDecide{m["api_save_self_route"].(selfRouteHandler), func() { after(tree) }}
		}
	})
	return h, tree
}

func lockFree(t *testing.T, h *helpGate) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		if unlock, ok := fileio.StrictEditLock(h.settings, "config:local"); ok {
			unlock()
			close(done)
		}
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the edit lock is still held")
	}
	release, ok := acquireSlot(context.Background(), localEditSlots)
	if !ok {
		t.Fatal("no edit slot is free")
	}
	release()
}

func TestSelfRouteFailuresAnswer500(t *testing.T) {
	selfFile := func(tree string) string { return filepath.Join(tree, routes.SelfRouteFile) }
	block := func(tree string) {
		os.Remove(selfFile(tree))
		os.MkdirAll(filepath.Join(selfFile(tree), "x"), 0o755)
	}
	for name, c := range map[string]struct {
		body  string
		after func(string)
	}{
		"write":  {selfBody, block},
		"remove": {`{"domain": "", "entry_point": "web"}`, func(tree string) { os.Remove(selfFile(tree)) }},
	} {
		t.Run(name, func(t *testing.T) {
			h, tree := treeGate(t, c.after)
			os.WriteFile(selfFile(tree), []byte("old: 1\n"), 0o644)
			before, _ := readSettings(h.settings)
			if w := h.do("POST", "/api/settings/self-route", c.body, nil); w.Code != 500 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if now, _ := readSettings(h.settings); string(now) != string(before) {
				t.Fatal("the setting was saved after the file failed")
			}
			lockFree(t, h)
		})
	}
}

func TestSelfRouteSettingsFailureAnswers500(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	h, _ := treeGate(t, nil)
	if w := h.do("POST", "/api/settings/self-route", `{"domain": "", "entry_point": "web"}`, nil); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	os.Mkdir(h.env["BACKUP_DIR"], 0o755)
	os.Chmod(h.dir, 0o555)
	defer os.Chmod(h.dir, 0o755)
	if w := h.do("POST", "/api/settings/self-route", selfBody, nil); w.Code != 500 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestSelfRouteFolderNobodyCanWriteIsRefused(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	for _, mode := range []os.FileMode{0o555, 0o444, 0o666} {
		for _, body := range []string{`{"domain": "", "entry_point": "web"}`, selfBody} {
			h, tree := treeGate(t, nil)
			file := filepath.Join(tree, routes.SelfRouteFile)
			os.WriteFile(file, []byte("old: 1\n"), 0o644)
			os.Chmod(tree, mode)
			w := h.do("POST", "/api/settings/self-route", body, nil)
			os.Chmod(tree, 0o755)
			b, _ := os.ReadFile(file)
			if mode == 0o555 && body == selfBody {
				if w.Code != 200 || !strings.Contains(string(b), "tm.example.com") {
					t.Fatalf("a writable file in a read-only folder: %d %s", w.Code, w.Body)
				}
			} else if w.Code != 409 || string(b) != "old: 1\n" {
				t.Fatalf("mode %o %s: %d, file %q", mode, body, w.Code, b)
			}
			lockFree(t, h)
		}
	}
}

func TestSelfRouteFileThatIsNotAFileIsRefused(t *testing.T) {
	for _, body := range []string{`{"domain": "", "entry_point": "web"}`, selfBody} {
		h, tree := treeGate(t, nil)
		file := filepath.Join(tree, routes.SelfRouteFile)
		if err := syscall.Mkfifo(file, 0o644); err != nil {
			t.Fatal(err)
		}
		os.Chmod(file, 0o644)
		if w := h.do("POST", "/api/settings/self-route", body, nil); w.Code != 409 {
			t.Fatalf("%s: %d", body, w.Code)
		}
		if st, err := os.Lstat(file); err != nil || st.Mode()&os.ModeNamedPipe == 0 {
			t.Fatalf("%s: replaced: %v", body, err)
		}
	}
}

func TestSelfRouteReadsTheResolverAgainUnderTheLock(t *testing.T) {
	h := newHelpGate(t, "cert_resolver: first\n", nil)
	unlock, ok := fileio.StrictEditLock(h.settings, "config:local")
	if !ok {
		t.Fatal("lock")
	}
	done := make(chan int, 1)
	go func() { done <- h.do("POST", "/api/settings/self-route", selfBody, nil).Code }()
	time.Sleep(300 * time.Millisecond)
	text, _ := readSettings(h.settings)
	os.WriteFile(h.settings, []byte(strings.Replace(string(text), "cert_resolver: first", "cert_resolver: second", 1)), 0o600)
	unlock()
	code := <-done
	if b, _ := os.ReadFile(h.cfg); code != 200 || !strings.Contains(string(b), "certResolver: second") {
		t.Fatalf("answered %d with the old resolver\n%s", code, b)
	}
	lockFree(t, h)
}

func TestSelfRouteWithoutASlotIsBusy(t *testing.T) {
	old := editSlotWait
	editSlotWait = 100 * time.Millisecond
	defer func() { editSlotWait = old }()
	h := newHelpGate(t, "", nil)
	var held []func()
	for range cap(localEditSlots) {
		r, _ := acquireSlot(context.Background(), localEditSlots)
		held = append(held, r)
	}
	w := h.do("POST", "/api/settings/self-route", selfBody, nil)
	for _, r := range held {
		r()
	}
	if w.Code != 503 {
		t.Fatalf("answered %d without an edit slot", w.Code)
	}
	lockFree(t, h)
}

func TestSelfRouteWithARelativeSettingsPath(t *testing.T) {
	h := newHelpGate(t, "", nil)
	t.Chdir(h.dir)
	h.api.Settings.Path = "manager.yml"
	if w := h.do("POST", "/api/settings/self-route", selfBody, nil); w.Code != 200 {
		t.Fatalf("answered %d %s", w.Code, w.Body)
	}
}
