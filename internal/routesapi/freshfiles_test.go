package routesapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeleteSeesAFileJustAddedToASubfolder(t *testing.T) {
	h := newEntityGate(t, "", "", "")
	dir := filepath.Join(h.dir, "conf")
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "main.yml"), []byte("http:\n  middlewares:\n    auth: {basicAuth: {users: ['a:b']}}\n"), 0o644)
	delete(h.env, "CONFIG_PATHS")
	h.env["CONFIG_DIR"] = dir
	if w := h.do("GET", "/api/configs", "", nil); w.Code != 200 || strings.Contains(w.Body.String(), "late.yml") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	late := filepath.Join(dir, "sub", "late.yml")
	os.WriteFile(late, []byte("http:\n  routers:\n    late: {rule: a, service: s, middlewares: [auth]}\n"), 0o644)
	w := h.form("/delete-middleware/auth")
	if w.Code != 409 || !strings.Contains(w.Body.String(), `"inUseBy":["late"]`) {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if w := h.form("/delete-middleware/auth", "force", "true"); w.Code != 200 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if raw, _ := os.ReadFile(late); strings.Contains(string(raw), "auth") {
		t.Errorf("the route still names it\n%s", raw)
	}
}
