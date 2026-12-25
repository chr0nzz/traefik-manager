package routes

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	plainWeb     = "http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n    keep: {rule: Host(`k`), service: web}\n  services:\n    web: {loadBalancer: {servers: [url: 'http://w']}}\n"
	commentedWeb = "# top\nhttp:\n  routers:\n    # the web route\n    web:\n      rule: Host(`w`) # why\n      service: web\n    keep: {rule: Host(`k`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n"
)

func moveForm() url.Values {
	return url.Values{"serviceName": {"web"}, "protocol": {"http"}, "targetIp": {"10.0.0.1"}, "targetPort": {"80"}, "isEdit": {"true"}, "originalId": {"a.yml::web"}, "configFile": {"b.yml"}}
}

func twoFiles(t *testing.T, text string) (*EditEnv, string, string) {
	dirA, dirB := t.TempDir(), t.TempDir()
	a, b := filepath.Join(dirA, "a.yml"), filepath.Join(dirB, "b.yml")
	os.WriteFile(a, []byte(text), 0o644)
	os.WriteFile(b, []byte("http: {}\n"), 0o644)
	env := editEnv(t, yamlrt.Map{})
	env.Raw.Paths = []string{a, b}
	return env, a, b
}

func readAs(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAFileChangedDuringAnEditIsKept(t *testing.T) {
	for name, text := range map[string]string{"plain": plainWeb, "commented": commentedWeb, "linked": commentedWeb} {
		for what, change := range map[string]func(path string){
			"edited":  func(path string) { os.WriteFile(path, []byte(text+"# by hand\n"), 0o644) },
			"removed": func(path string) { os.Remove(path) },
		} {
			env, a, b := twoFiles(t, text)
			if name == "linked" {
				real := filepath.Join(filepath.Dir(a), "real.yml")
				os.Rename(a, real)
				os.Symlink(real, a)
			}
			res, err := Save(env, SaveInput{Form: moveForm(), Settings: saveSettings()})
			if err != nil || res.Status != 200 || res.Preflight() != nil || res.careful != (name == "linked") {
				t.Fatalf("%s: %v %+v", name, err, res)
			}
			change(a)
			called := false
			err = res.ApplyAround(func() error { called = true; return nil })
			var refused *WriteRefused
			if !errors.As(err, &refused) || refused.ref.code != "raw_file_changed" || called {
				t.Errorf("%s, %s: %v, settings saved %v", name, what, err, called)
			}
			if readAs(t, b) != "http: {}\n" {
				t.Errorf("%s, %s: the other file was written", name, what)
			}
			if what == "edited" && !strings.HasSuffix(readAs(t, a), "# by hand\n") {
				t.Errorf("%s: the change by hand is gone", name)
			}
		}
	}
}

func TestAFailedSecondWriteUndoesTheFirst(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	for name, text := range map[string]string{"plain": plainWeb, "commented": commentedWeb} {
		env, a, b := twoFiles(t, text)
		res, err := Save(env, SaveInput{Form: moveForm(), Settings: saveSettings()})
		if err != nil || res.Status != 200 || res.Preflight() != nil {
			t.Fatalf("%s: %v %+v", name, err, res)
		}
		err = res.ApplyAround(func() error { return os.Chmod(filepath.Dir(a), 0o555) })
		os.Chmod(filepath.Dir(a), 0o755)
		if err == nil {
			t.Fatalf("%s: the second write did not fail", name)
		}
		if readAs(t, a) != text || readAs(t, b) != "http: {}\n" {
			t.Errorf("%s: half saved\n%s\n%s", name, readAs(t, a), readAs(t, b))
		}
	}
	env, a, b := twoFiles(t, commentedWeb)
	link := filepath.Join(filepath.Dir(b), "link.yml")
	os.Rename(b, link)
	os.Symlink(link, b)
	n := 0
	env.Raw.Put = func(p *fileio.Place, data []byte) error {
		if n++; n == 2 {
			return errors.New("disk full")
		}
		return p.WriteAtomic(data, fileio.Options{})
	}
	res, err := Save(env, SaveInput{Form: moveForm(), Settings: saveSettings()})
	if err != nil || res.Status != 200 || res.Preflight() != nil || !res.careful {
		t.Fatalf("link: %v %+v", err, res)
	}
	var refused *WriteRefused
	if err := res.Apply(); !errors.As(err, &refused) || refused.ref.code != "raw_write_failed" || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("link: %v", err)
	}
	if n != 3 || readAs(t, a) != commentedWeb || readAs(t, link) != "http: {}\n" {
		t.Errorf("link: %d writes\n%s", n, readAs(t, link))
	}
}

func TestALinkedConfigFileIsFollowed(t *testing.T) {
	env := editEnv(t, yamlrt.Map{})
	real := filepath.Join(t.TempDir(), "real.yml")
	os.WriteFile(real, []byte(commentedWeb), 0o640)
	os.Symlink(real, env.Raw.Paths[0])
	res, err := Toggle(env, "web", false)
	if err != nil || res.Status != 200 || res.Preflight() != nil || res.Apply() != nil {
		t.Fatalf("%v %+v", err, res)
	}
	st, _ := os.Lstat(env.Raw.Paths[0])
	if now := readAs(t, real); st.Mode()&os.ModeSymlink == 0 || strings.Contains(now, "the web route") || !strings.Contains(now, "# top") {
		t.Errorf("link %v\n%s", st.Mode(), now)
	}
	own := editEnv(t, yamlrt.Map{})
	os.Symlink(real, own.Raw.Paths[0])
	own.Raw.OwnState = func(p string) bool { return p == real }
	before := readAs(t, real)
	if res, err := Toggle(own, "keep", false); err != nil || res.Status != 409 || res.Writes() || res.Body["code"] != "raw_file_type" {
		t.Errorf("a link into an own file: %v %+v", err, res)
	}
	os.WriteFile(real, []byte(plainWeb), 0o600)
	before = plainWeb
	if res, err := Toggle(own, "keep", false); err != nil || res.Status == 200 && res.Preflight() == nil && res.Apply() == nil {
		t.Errorf("a plain file: wrote through a link into an own file: %v", err)
	}
	if readAs(t, real) != before {
		t.Error("an own file was changed")
	}
}

func TestOnlyOwnedChildrenAndTransportsGo(t *testing.T) {
	text := "http:\n  routers:\n    web: {rule: Host(`w`), service: web-service}\n    other: {rule: Host(`o`), service: other}\n  services:\n" +
		"    web-service: {weighted: {services: [{name: web-backend-1, weight: 1}, {name: web-backend-2, weight: 1}]}}\n" +
		"    web-backend-1: {loadBalancer: {servers: [url: 'http://1']}}\n    web-backend-2: {loadBalancer: {servers: [url: 'http://2']}}\n" +
		"    other: {loadBalancer: {servers: [url: 'http://o'], serversTransport: web-transport}}\n" +
		"  serversTransports:\n    web-transport: {insecureSkipVerify: true}\n"
	row := func(name string) yamlrt.Item {
		return yamlrt.Item{Key: "svc::" + name, Value: yamlrt.Map{{Key: "kind", Value: "composite-service"}, {Key: "child", Value: true}, {Key: "parent", Value: "web-service"}}}
	}
	env := editEnv(t, yamlrt.Map{})
	env.Ledger = yamlrt.Map{row("web-backend-1"), {Key: "tp::web-transport", Value: yamlrt.Map{{Key: "kind", Value: "route-transport"}, {Key: "route", Value: "web"}}}}
	os.WriteFile(env.Raw.Paths[0], []byte(text), 0o644)
	res, err := Delete(env, DeleteInput{RouterID: "web"})
	if err != nil || res.Status != 200 {
		t.Fatalf("%v %+v", err, res)
	}
	got := string(res.writes[0].data)
	if strings.Contains(got, "web-backend-1") || !strings.Contains(got, "web-backend-2") || !strings.Contains(got, "    web-transport:") {
		t.Errorf("delete\n%s", got)
	}
	used := strings.Replace(text, "    other: {rule: Host(`o`), service: other}\n", "    other: {rule: Host(`o`), service: web-backend-1}\n", 1)
	os.WriteFile(env.Raw.Paths[0], []byte(used), 0o644)
	if res, err := Delete(env, DeleteInput{RouterID: "web"}); err != nil || res.Status != 200 || !strings.Contains(string(res.writes[0].data), "    web-backend-1:") {
		t.Errorf("an owned child that another route uses: %v %+v", err, res)
	}
	os.WriteFile(env.Raw.Paths[0], []byte(text), 0o644)
	form := url.Values{"serviceName": {"web"}, "protocol": {"http"}, "isEdit": {"true"}, "originalId": {"web"}, "serviceRef": {"other"}, "httpRule": {"Host(`w`)"}}
	res, err = Save(env, SaveInput{Form: form, Settings: saveSettings()})
	if err != nil || res.Status != 200 || !strings.Contains(string(res.writes[0].data), "    web-transport:") {
		t.Errorf("reference: %v %+v", err, res)
	}
	os.WriteFile(env.Raw.Paths[0], []byte(strings.Replace(text, ", serversTransport: web-transport", "", 1)), 0o644)
	res, err = Save(env, SaveInput{Form: form, Settings: saveSettings()})
	if err != nil || res.Status != 200 || strings.Contains(string(res.writes[0].data), "web-transport") {
		t.Errorf("owned and unused: %v %+v", err, res)
	}
	if _, left := res.LedgerAfter.Get("tp::web-transport"); left || !res.SaveLedger {
		t.Error("the row of the removed transport stays")
	}
}

func TestStaleTextOfASavedCopyIsNotUsed(t *testing.T) {
	env := editEnv(t, yamlrt.Map{})
	os.WriteFile(env.Raw.Paths[0], []byte(commentedWeb), 0o644)
	off, err := Toggle(env, "web", false)
	if err != nil || off.Status != 200 {
		t.Fatalf("%v %+v", err, off)
	}
	os.WriteFile(env.Raw.Paths[0], off.writes[0].data, 0o644)
	on := func(saved yamlrt.Map) string {
		again := editEnv(t, yamlrt.Map{{Key: "web", Value: saved}})
		again.Raw.Paths = env.Raw.Paths
		res, err := Toggle(again, "web", true)
		if err != nil || res.Status != 200 || len(res.writes) != 1 {
			t.Fatalf("%v %+v", err, res)
		}
		return string(res.writes[0].data)
	}
	snap, _ := off.DisabledAfter.Get("web")
	saved := snap.(yamlrt.Map)
	if got := on(saved); !strings.Contains(got, "    # the web route\n    web:\n      rule: Host(`w`) # why\n") {
		t.Errorf("own text is not used\n%s", got)
	}
	router, _ := saved.Get("router")
	changed := setItem(copyMap(saved), "router", setItem(copyMap(router.(yamlrt.Map)), "rule", "Host(`other`)"))
	if got := on(changed); strings.Contains(got, "Host(`w`)") || !strings.Contains(got, "Host(`other`)") {
		t.Errorf("a stale text won over the values\n%s", got)
	}
	for _, bad := range []any{"x: [", "other:\n  rule: Host(`evil`)\n", "web:\n  rule: Host(`w`) # why\n  service: web\nevil:\n  rule: x\n", int64(5), yamlrt.Map{}} {
		odd := setItem(copyMap(saved), sourceKey, yamlrt.Map{{Key: "router", Value: bad}})
		if got := on(odd); strings.Contains(got, "evil") || !strings.Contains(got, "Host(`w`)") {
			t.Errorf("%v\n%s", bad, got)
		}
	}
}

func TestOneFileUnderTwoNamesIsNotAMove(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.yml")
	os.WriteFile(path, []byte(plainWeb), 0o644)
	os.Symlink(path, filepath.Join(dir, "b.yml"))
	env := editEnv(t, yamlrt.Map{})
	env.Raw.Paths = []string{path, filepath.Join(dir, "b.yml")}
	form := moveForm()
	form.Set("configFile", "a.yml")
	form.Set("originalId", "b.yml::web")
	res, err := Save(env, SaveInput{Form: form, Settings: saveSettings()})
	if err != nil || res.Status != 200 || len(res.writes) != 1 {
		t.Fatalf("%v %+v", err, res)
	}
	if got := keysOf(values(t, string(res.writes[0].data)), "http", "routers"); strings.Join(got, " ") != "keep web" {
		t.Errorf("routes %v", got)
	}
}

const aliasWeb = "x: &m [auth]\nhttp:\n  routers:\n    # the web route\n    web:\n      rule: Host(`{{ env \"H\" }}`) # why\n      service: web\n      middlewares: *m # shared\n    keep: {rule: Host(`k`), service: other}\n  services:\n    web:\n      loadBalancer: {servers: [{url: 'http://w'}]} # one\n  middlewares:\n    auth: {basicAuth: {users: ['a:b']}}\n"

func TestCommentsOfADisabledRouteOutliveEditsAndRenames(t *testing.T) {
	step := func(env *EditEnv, res *EditResult, err error) (string, yamlrt.Map) {
		t.Helper()
		if err != nil || res.Status != 200 {
			t.Fatalf("%v %+v", err, res)
		}
		for _, w := range res.writes {
			os.WriteFile(w.path, w.data, 0o644)
		}
		if res.SaveDisabled {
			env.Disabled = res.DisabledAfter
		}
		return readAs(t, env.Raw.Paths[0]), env.Disabled
	}
	has := func(text string, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Fatalf("%q is gone\n%s", want, text)
			}
		}
	}
	env := editEnv(t, yamlrt.Map{})
	os.WriteFile(env.Raw.Paths[0], []byte(aliasWeb), 0o644)
	res, err := Toggle(env, "web", false)
	step(env, res, err)
	res, err = Toggle(env, "web", true)
	text, _ := step(env, res, err)
	has(text, "    # the web route\n    web:\n", "# why\n", "middlewares: *m # shared\n", "# one\n", "Host(`{{ env \"H\" }}`)")

	env = editEnv(t, yamlrt.Map{})
	os.WriteFile(env.Raw.Paths[0], []byte(strings.Replace(aliasWeb, "*m # shared", "[auth] # shared", 1)), 0o644)
	res, err = Toggle(env, "web", false)
	step(env, res, err)
	res, err = MiddlewareSave(env, MiddlewareSaveInput{Form: url.Values{"middlewareName": {"login"}, "isMwEdit": {"true"}, "originalMwId": {"auth"}, "middlewareContent": {"basicAuth: {users: ['a:b']}"}}})
	step(env, res, err)
	form := url.Values{"serviceName": {"site"}, "protocol": {"http"}, "isEdit": {"true"}, "originalId": {"web"}, "targetIp": {"10.0.0.7"}, "targetPort": {"80"}, "httpRule": {"Host(`new`)"}, "middlewares": {"login"}}
	res, err = Save(env, SaveInput{Form: form, Settings: saveSettings()})
	if _, dis := step(env, res, err); len(dis) != 1 || dis[0].Key != "site" {
		t.Fatalf("saved copies %v", dis)
	}
	res, err = Toggle(env, "site", true)
	text, _ = step(env, res, err)
	has(text, "    # the web route\n    site:\n", "Host(`new`) # why\n", "[login] # shared\n", "http://10.0.0.7:80", "# one\n")
}
