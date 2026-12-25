package backupsapi

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/acmestore"
	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
)

type fakeRestart struct {
	calls int
	fail  *i18n.Spec
}

func (f *fakeRestart) Restart(context.Context, *log.Logger, *log.Logger) *i18n.Spec {
	f.calls++
	return f.fail
}

const (
	oldStore = `{"le": {"Certificates": [{"domain": {"main": "old.test"}, "key": "T0xES0VZ"}]}}`
	newStore = `{"le": {"Certificates": [{"domain": {"main": "new.test"}, "key": "TkVXS0VZ"}]}}`
	storeBak = "acme.json" + stamp
)

func storeRig(t *testing.T) (*rig, *fakeRestart) {
	r := newRig(t, "", nil)
	r.write("acme.json", oldStore)
	os.Chmod(r.dir+"/acme.json", 0o600)
	restart := &fakeRestart{}
	r.api.Certs = func(*log.Logger) (*CertStores, bool) {
		return &CertStores{Available: true, Paths: []string{r.dir + "/acme.json"}, Files: []string{r.dir + "/acme.json"}}, true
	}
	r.api.Control = restart
	r.api.Limits = traefikctl.NewLimits(&auth.RateStore{ConfigDir: r.dir}, r.api.Lookup)
	return r, restart
}

func TestStoreRestoreRefusesABackupThatIsNoStore(t *testing.T) {
	r, restart := storeRig(t)
	for body, text := range map[string]string{"{\"le\": ": "is not valid JSON", "[1]": "does not hold a resolver map", "\"x\"": "does not hold a resolver map", "\xff{}": "is not valid UTF-8"} {
		r.write("backups/"+storeBak, body)
		code, out, _ := r.do("POST", "/api/restore/"+storeBak, "")
		if msg, _ := out["error"].(string); code != 400 || !strings.Contains(msg, text) {
			t.Errorf("%q: %d %v", body, code, out)
		}
	}
	want(t, "store", r.read("acme.json"), oldStore)
	want(t, "restarts", restart.calls, 0)
}

func TestStoreRestoreCountsOnlyRealRestarts(t *testing.T) {
	r, restart := storeRig(t)
	r.write("backups/"+storeBak, newStore)
	restart.fail = &i18n.Spec{ID: "Unknown RESTART_METHOD: %(method)s", Params: []i18n.Param{{Key: "method", Value: "'x'"}}}
	for range 5 {
		code, out, body := r.do("POST", "/api/restore/"+storeBak, "")
		if code != 200 || out["restarted"] != false || out["restart_error"] != "Unknown RESTART_METHOD: 'x'" {
			t.Fatalf("%d %s", code, body)
		}
	}
	restart.fail = nil
	for range 3 {
		if code, out, body := r.do("POST", "/api/restore/"+storeBak, ""); code != 200 || out["restarted"] != true {
			t.Fatalf("%d %s", code, body)
		}
	}
	r.write("acme.json", oldStore)
	code, out, _ := r.do("POST", "/api/restore/"+storeBak, "")
	if code != 429 || out["code"] != "restart_rate_limited" {
		t.Errorf("fourth restart: %d %v", code, out)
	}
	want(t, "store after a refused restart", r.read("acme.json"), oldStore)
	want(t, "restarts", restart.calls, 8)
	if all := r.logs.String() + r.read("notifications.yml"); strings.Contains(all, "T0xES0VZ") || strings.Contains(all, "TkVXS0VZ") {
		t.Error("key material in a log or notification")
	}
}

func TestStoreRestoreWaitsForTheStoreLock(t *testing.T) {
	r, _ := storeRig(t)
	r.write("backups/"+storeBak, newStore)
	unlock := fileio.Lock(filepath.Join(r.dir, "backups", ".acme-store"))
	done := make(chan int, 1)
	go func() {
		code, _, _ := r.do("POST", "/api/restore/"+storeBak, "")
		done <- code
	}()
	select {
	case <-done:
		t.Fatal("restored while the store was locked")
	case <-time.After(200 * time.Millisecond):
	}
	want(t, "store", r.read("acme.json"), oldStore)
	unlock()
	want(t, "status", <-done, 200)
	want(t, "store", r.read("acme.json"), newStore)
	found, _ := filepath.Glob(r.dir + "/backups/acme.json.*.bak")
	kept := 0
	for _, f := range found {
		b, _ := os.ReadFile(f)
		st, _ := os.Stat(f)
		if string(b) == oldStore && st.Mode().Perm() == 0o600 {
			kept++
		}
	}
	want(t, "private backups of the old store", kept, 1)
}

func TestStoreRestoreFailuresKeepTheStoreAndTheSlot(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	r, restart := storeRig(t)
	r.write("backups/"+storeBak, newStore)
	os.Chmod(r.dir+"/acme.json", 0o400)
	for range 5 {
		if code, _, body := r.do("POST", "/api/restore/"+storeBak, ""); code != 500 || strings.Contains(body, r.dir+"/acme.json.") {
			t.Fatalf("%d %s", code, body)
		}
	}
	want(t, "store", r.read("acme.json"), oldStore)
	want(t, "restarts", restart.calls, 0)
}

func TestBigStoresAndLinksAreNotRestored(t *testing.T) {
	r, restart := storeRig(t)
	r.write("secret", newStore)
	os.MkdirAll(r.dir+"/backups", 0o755)
	os.Symlink(r.dir+"/secret", r.dir+"/backups/"+storeBak)
	code, _, _ := r.do("POST", "/api/restore/"+storeBak, "")
	want(t, "link", code, 400)
	os.Remove(r.dir + "/backups/" + storeBak)
	r.write("backups/"+storeBak, newStore)
	os.Truncate(r.dir+"/acme.json", acmestore.MaxStoreBytes+1)
	code, _, body := r.do("POST", "/api/restore/"+storeBak, "")
	want(t, "too large", code, 409)
	want(t, "named", strings.Contains(body, "acme.json is too large"), true)
	want(t, "restarts", restart.calls, 0)
}
