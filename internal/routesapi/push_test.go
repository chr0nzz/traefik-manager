package routesapi

import (
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

func TestPushStartsWhenTheEditLockIsFree(t *testing.T) {
	h := newHelpGate(t, "git_backup_enabled: true\ngit_backup_auto_push: true\ngit_backup_repo: https://git.example.test/r.git\n", nil)
	var asked []string
	h.api.Pushed = func(agentID, action string) {
		got := make(chan bool, 1)
		go func() {
			unlock, ok := fileio.StrictEditLock(h.settings, "config:local")
			if ok {
				unlock()
			}
			got <- ok
		}()
		select {
		case ok := <-got:
			if !ok {
				t.Errorf("%s: no lock", action)
			}
		case <-time.After(2 * time.Second):
			t.Errorf("%s: pushed while the edit lock was held", action)
		}
		asked = append(asked, agentID+"/"+action)
	}
	fetch := map[string]string{"X-Requested-With": "fetch"}
	form := map[string]string{"X-Requested-With": "fetch", "Content-Type": "application/x-www-form-urlencoded"}
	for _, r := range []struct {
		method, path, body string
		header             map[string]string
		status             int
	}{
		{"POST", "/api/routes/base/raw", `{"content": "http:\n  routers:\n    base:\n      rule: Host(` + "`raw`" + `)\n      service: s\n"}`, fetch, 200},
		{"POST", "/api/routes/base/raw", `{"content": "- a\n"}`, fetch, 400},
		{"POST", "/save", "serviceName=fresh&subdomain=f.test&targetIp=10.0.0.5&targetPort=80&protocol=http&scheme=http", form, 200},
		{"POST", "/save", "serviceName=&subdomain=f.test", form, 400},
		{"POST", "/api/routes/base/toggle", `{"enable": false}`, fetch, 200},
		{"POST", "/delete/fresh", "x=1", form, 200},
		{"POST", "/delete/nope", "x=1", form, 404},
		{"POST", "/api/tls-options", `{"name": "modern", "minVersion": "VersionTLS13"}`, fetch, 200},
	} {
		if got := h.do(r.method, r.path, r.body, r.header); got.Code != r.status {
			t.Errorf("%s: %d %s", r.path, got.Code, got.Body)
		}
	}
	if got := strings.Join(asked, ", "); got != "/route raw save, /route save, /route toggle, /route delete, /tls options save" {
		t.Errorf("pushes %s", got)
	}
}
