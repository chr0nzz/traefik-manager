package agentrole

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const sharedService = `# routes
http:
  routers:
    one:
      rule: Host(` + "`one.example.test`" + `)
      service: both # used twice
    two:
      rule: Host(` + "`two.example.test`" + `)
      service: both
    own:
      rule: Host(` + "`own.example.test`" + `)
      service: own
  services:
    both:
      loadBalancer:
        servers:
          - url: http://10.0.0.1:80
    own:
      loadBalancer:
        servers:
          - url: http://10.0.0.2:80
`

const elsewhereUses = "http:\n  routers:\n    far:\n      rule: Host(`far.example.test`)\n      service: own\n"

func routeText(name, service string) string {
	return "http:\n  routers:\n    " + name + ":\n      rule: Host(`new.example.test`)\n      service: " + service + "\n"
}

func TestASharedServiceSurvivesARawSaveWithoutIt(t *testing.T) {
	for _, c := range []struct {
		name, route, service string
		files                map[string]string
		stays                bool
	}{
		{"another route uses it", "one", "api@internal", nil, true},
		{"nothing uses it", "own", "api@internal", nil, false},
		{"a route in another file uses it", "own", "api@internal", map[string]string{"config/far.yml": elsewhereUses}, true},
		{"another file cannot be read", "own", "api@internal", map[string]string{"config/far.yml": "http: [\n"}, true},
		{"the route still names it", "own", "own", nil, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			lay(t, dir, map[string]string{"config/routes.yml": sharedService})
			lay(t, dir, c.files)
			a := within(t, dir)
			expect(t, a.saveRaw("routes.yml::"+c.route, routeText(c.route, c.service)), 200, "")
			got := text(t, dir, "config/routes.yml")
			address := map[string]string{"one": "10.0.0.1", "own": "10.0.0.2"}[c.route]
			if strings.Contains(got, address) != c.stays || !strings.Contains(got, "new.example.test") {
				t.Errorf("the service stays: want %v\n%s", c.stays, got)
			}
			if !strings.Contains(got, "# routes") || !strings.Contains(got, "two.example.test") {
				t.Errorf("something else is gone:\n%s", got)
			}
		})
	}
}

func TestRawEditorTakesListedFilesOnly(t *testing.T) {
	dir := t.TempDir()
	store := `{"le":{"Account":{},"Certificates":[]}}`
	lay(t, dir, map[string]string{"config/routes.yml": sharedService, "config/acme.json": store, "config/certs.yml": sharedService, "config/a.toml": "a = 1\n"})
	a := within(t, dir, "ACME_JSON_PATH="+filepath.Join(dir, "config/certs.yml"))
	before := names(filepath.Join(dir, "config"))
	for file, code := range map[string]string{"acme.json": "raw_file_unlisted", "evil.sh": "raw_file_unlisted", "new.yml": "raw_file_unlisted", "a.toml": "raw_file_unlisted", "routes": "raw_file_unlisted",
		"ROUTES.yml": "raw_file_unlisted", "certs.yml": "raw_file_store"} {
		expect(t, a.saveRaw(file+"::own", routeText("own", "own")), 409, code)
	}
	for _, file := range []string{"..", "..%2Froutes.yml", "%2Fetc%2Fx.yml", "a%5Cb.yml", "x%00.yml"} {
		expect(t, a.saveRaw(file+"::own", routeText("own", "own")), 400, "invalid_config_file")
		expect(t, a.ask("GET", "/api/routes/"+file+"::own/raw", "", mainKey), 400, "invalid_config_file")
	}
	if now := names(filepath.Join(dir, "config")); len(now) != len(before) || text(t, dir, "config/acme.json") != store || text(t, dir, "config/certs.yml") != sharedService || text(t, dir, "config/routes.yml") != sharedService {
		t.Errorf("something was written: %v", now)
	}
}

func TestRawEditorWorksBesideABrokenFile(t *testing.T) {
	dir := t.TempDir()
	broken := "http: [\n"
	lay(t, dir, map[string]string{"config/a.yml": broken, "config/routes.yml": sharedService})
	a := within(t, dir)
	w := a.ask("GET", "/api/routes/own/raw", "", mainKey)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"configFile":"routes.yml"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	expect(t, a.saveRaw("own", strings.Replace(routeText("own", "own"), "new.", "beside.", 1)), 200, "")
	if !strings.Contains(text(t, dir, "config/routes.yml"), "beside.example.test") || text(t, dir, "config/a.yml") != broken {
		t.Errorf("%s", text(t, dir, "config/routes.yml"))
	}
	expect(t, a.saveRaw("none", routeText("none", "own")), 409, "raw_file_broken")
	expect(t, a.saveRaw("a.yml::own", routeText("own", "own")), 409, "raw_file_broken")
}

func TestRawSaveWithoutABackupWritesNothing(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"config/routes.yml": sharedService, "backups/backups": "not a folder"})
	a := within(t, dir)
	expect(t, a.saveRaw("own", routeText("own", "own")), 409, "raw_backup_folder")
	if text(t, dir, "config/routes.yml") != sharedService {
		t.Error("the file changed")
	}
	if items, _ := a.events.since(0); len(items) != 1 || items[0].Kind != "backup" {
		t.Errorf("%+v", items)
	}
}

type countedPushes struct {
	gitArea
	a       *inside
	actions []string
	locked  bool
}

func (g *countedPushes) changed(action string) {
	g.actions = append(g.actions, action)
	if g.a.files.TryLock() {
		g.a.files.Unlock()
	} else {
		g.locked = true
	}
}

func TestOnlySavedConfigsStartAPush(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"config/routes.yml": sharedService, "traefik.yml": "a: 1\n", "backups/backups/routes.yml" + oldBackup: sharedService})
	a := within(t, dir, "STATIC_CONFIG_PATH="+filepath.Join(dir, "traefik.yml"))
	pushes := &countedPushes{gitArea: a.git, a: a}
	a.git = pushes
	a.saveConfig("../x.yml", "a: 1\n")
	a.saveRaw("none", routeText("none", "own"))
	a.saveRaw("own", "")
	expect(t, a.ask("POST", "/api/static", body("content", "a: 2\n"), mainKey), 200, "")
	expect(t, a.ask("POST", "/api/restore/routes.yml"+oldBackup, "", mainKey), 200, "")
	if len(pushes.actions) != 0 {
		t.Errorf("pushed for %v", pushes.actions)
	}
	expect(t, a.saveConfig("b.yml", "a: 1\n"), 200, "")
	expect(t, a.saveRaw("own", routeText("own", "own")), 200, "")
	if strings.Join(pushes.actions, ",") != "config save,route raw save" || pushes.locked {
		t.Errorf("%v, files locked: %v", pushes.actions, pushes.locked)
	}
}

func TestStaticConfigMustBeAMap(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "traefik.yml")
	lay(t, dir, map[string]string{"traefik.yml": "a: 1\n"})
	a := within(t, dir, "STATIC_CONFIG_PATH="+path)
	for _, content := range []string{"- a\n", "text\n", "5\n", "[a]\n", "a: 1\na: 2\n", "a: [\n", "a: [" + strings.Repeat("{}, ", 400_000) + "{}]\n", strings.Repeat("[", 20_000)} {
		expect(t, a.ask("POST", "/api/static", body("content", content), mainKey), 400, "invalid_yaml")
	}
	if text(t, path) != "a: 1\n" || len(names(filepath.Join(dir, "backups/backups"))) != 0 {
		t.Error("something was written")
	}
	expect(t, a.ask("POST", "/api/static", body("content", "# nothing\n"), mainKey), 200, "")
}

func TestPluginsWithOddValuesCanBeSent(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"traefik.yml": "experimental:\n  plugins:\n    a:\n      settings: {1: x, n: .nan, l: [{2: y}]}\n"})
	a := within(t, dir, "STATIC_CONFIG_PATH="+filepath.Join(dir, "traefik.yml"))
	w := a.ask("GET", "/api/traefik/plugins", "", mainKey)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"settings":{"1":"x","l":[{"2":"y"}],"n":"NaN"}`) {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestAUsedPluginIsFoundBehindTemplates(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"traefik.yml": "experimental:\n  plugins:\n    demo: {moduleName: x}\n",
		"config/x.yml": "http:\n  middlewares:\n    '{{ env \"MW\" }}':\n      plugin:\n        demo: {a: {{ env \"A\" }}}\n"})
	a := within(t, dir, "STATIC_CONFIG_PATH="+filepath.Join(dir, "traefik.yml"))
	w := a.ask("POST", "/api/static", body("content", "a: 1\n"), mainKey)
	expect(t, w, 409, "plugin_in_use")
	if !strings.Contains(w.Body.String(), `{{ env \"MW\" }}`) {
		t.Errorf("%s", w.Body)
	}
	os.Remove(filepath.Join(dir, "config/x.yml"))
	expect(t, a.ask("POST", "/api/static", body("content", "a: 1\n"), mainKey), 200, "")
}

func TestHostileConfigsDoNotSlowTheStaticSave(t *testing.T) {
	shapes := map[string]func(n int) string{
		"many middlewares": func(n int) string {
			var b strings.Builder
			b.WriteString("http:\n  middlewares:\n")
			for i := range n {
				fmt.Fprintf(&b, "    m%d: {plugin: {p%d: {a: \"{{ x }}\"}}}\n", i, i)
			}
			return b.String()
		},
		"aliases": func(n int) string {
			return "a: &a {plugin: {p: {}}}\nhttp:\n  middlewares:\n" + strings.Repeat("    m: *a\n", 1) + "l: [" + strings.Repeat("*a, ", n) + "*a]\n"
		},
		"doubling aliases": func(int) string {
			var b strings.Builder
			b.WriteString("a0: &a0 [x, x]\n")
			for i := 1; i < 40; i++ {
				fmt.Fprintf(&b, "a%d: &a%d [*a%d, *a%d]\n", i, i, i-1, i-1)
			}
			return b.String()
		},
	}
	for name, shape := range shapes {
		dir := t.TempDir()
		lay(t, dir, map[string]string{"traefik.yml": "experimental:\n  plugins:\n    demo: {moduleName: x}\n", "config/x.yml": shape(20_000)})
		a := within(t, dir, "STATIC_CONFIG_PATH="+filepath.Join(dir, "traefik.yml"))
		began := time.Now()
		w := a.ask("POST", "/api/static", body("content", "a: 1\n"), mainKey)
		if took := time.Since(began); w.Code != 200 || took > 10*time.Second {
			t.Errorf("%s: %d after %v", name, w.Code, took)
		}
	}
}

func TestRawBackupsAreNamedAndCountedLikeTheOthers(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"config/routes.yml": sharedService, "backups/backups/routes.yml" + oldBackup: "old"})
	was := time.Local
	time.Local = time.FixedZone("far", 9*3600)
	defer func() { time.Local = was }()
	a := within(t, dir, "BACKUP_KEEP_COUNT=1")
	expect(t, a.saveRaw("own", routeText("own", "own")), 200, "")
	got := names(filepath.Join(dir, "backups/backups"))
	if len(got) != 1 {
		t.Fatalf("%v", got)
	}
	_, at := splitBackupName(got[0])
	if d := time.Since(at); d < 0 || d > time.Minute {
		t.Errorf("%s is %v old", got[0], d)
	}
}

func TestParallelRawSavesAreAllKept(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"config/routes.yml": sharedService})
	a := within(t, dir)
	var wg sync.WaitGroup
	for _, name := range []string{"one", "two", "own"} {
		wg.Go(func() {
			if w := a.saveRaw(name, strings.Replace(routeText(name, "own"), "new.", "saved-"+name+".", 1)); w.Code != 200 {
				t.Errorf("%s: %d %s", name, w.Code, w.Body)
			}
		})
	}
	wg.Wait()
	for _, name := range []string{"one", "two", "own"} {
		if !strings.Contains(text(t, dir, "config/routes.yml"), "saved-"+name+".") {
			t.Errorf("%s is lost", name)
		}
	}
}

func TestAPluginUserIsNamedOnce(t *testing.T) {
	dir := t.TempDir()
	mw := "  middlewares:\n    same:\n      plugin:\n        demo: {}\n"
	lay(t, dir, map[string]string{"traefik.yml": "experimental:\n  plugins:\n    demo: {moduleName: x}\n", "config/x.yml": "http:\n" + mw + "tcp:\n" + mw})
	a := within(t, dir, "STATIC_CONFIG_PATH="+filepath.Join(dir, "traefik.yml"))
	if w := a.ask("POST", "/api/static", body("content", "a: 1\n"), mainKey); !strings.Contains(w.Body.String(), `"inUseBy":["same"]`) {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestPlaceholderTextInARawSaveStaysText(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"config/routes.yml": strings.Replace(sharedService, "http://10.0.0.1:80", `"http://{{ env \"IP\" }}:80"`, 1)})
	a := within(t, dir)
	for _, mark := range []string{"__TM_TPL_41__", "__TM_USER_0__", "__TM_TEMPLATE_0__"} {
		w := a.saveRaw("own", strings.Replace(routeText("own", "own"), "new", mark, 1))
		got := text(t, dir, "config/routes.yml")
		if w.Code == 200 && !strings.Contains(got, mark) || strings.Count(got, "{{") != 1 || !strings.Contains(got, `{{ env "IP" }}`) && !strings.Contains(got, `{{ env \"IP\" }}`) {
			t.Errorf("%s: %d %s\n%s", mark, w.Code, w.Body, got)
		}
	}
}

func TestRawEditorDoesNotShowRoutesBehindABadLink(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"config/routes.yml": sharedService, "other/routes.conf": keptRoute, "backups/backups/old.yml": keptRoute})
	for name, target := range map[string]string{"conf": "other/routes.conf", "own": "backups/backups/old.yml"} {
		os.Symlink(filepath.Join(dir, target), filepath.Join(dir, "config", name+".yml"))
	}
	a := within(t, dir)
	for _, id := range []string{"keep", "conf.yml::keep", "own.yml::keep"} {
		if w := a.ask("GET", "/api/routes/"+id+"/raw", "", mainKey); w.Code == 200 || strings.Contains(w.Body.String(), "keep.example") {
			t.Errorf("%s: %d %s", id, w.Code, w.Body)
		}
		expectNot200(t, a.saveRaw(id, keptRoute))
	}
	if text(t, dir, "other/routes.conf") != keptRoute || text(t, dir, "backups/backups/old.yml") != keptRoute {
		t.Error("a file behind a link changed")
	}
}

func expectNot200(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code == 200 {
		t.Errorf("saved: %s", w.Body)
	}
}

func TestTheRawPromptNamesRoutesOfEntryPointsAndDocker(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/http/middlewares" {
			fmt.Fprint(w, `[{"name":"m@file","usedBy":["web@file","box@docker"]}]`)
			return
		}
		fmt.Fprint(w, `[]`)
	}))
	defer api.Close()
	const file = "http:\n  routers:\n    web: {rule: a, service: api@internal, middlewares: [m, n], entryPoints: [int]}\n    two: {rule: b, service: api@internal, entryPoints: [web]}\n" +
		"  middlewares:\n    m: {headers: {frameDeny: true}}\n    n: {headers: {browserXssFilter: true}}\n"
	view := "http:\n  routers:\n    web: {rule: a, service: api@internal, middlewares: [m, n], entryPoints: [int]}\n" + file[strings.Index(file, "  middlewares:"):]
	for _, c := range []struct{ static, from, want string }{
		{"", "frameDeny: true", `"box@docker"`},
		{"entryPoints: {web: {address: ':80', http: {middlewares: ['n@file']}}}\n", "browserXssFilter: true", `"two"`},
		{"", "browserXssFilter: true", ""},
	} {
		dir := t.TempDir()
		lay(t, dir, map[string]string{"config/routes.yml": file, "traefik.yml": c.static})
		a := within(t, dir, "STATIC_CONFIG_PATH="+filepath.Join(dir, "traefik.yml"))
		a.cfg.TraefikAPIURL = api.URL
		w := a.saveRaw("routes.yml::web", strings.Replace(view, c.from, strings.Replace(c.from, "true", "false", 1), 1))
		if got := w.Body.String(); c.want == "" && w.Code != 200 || c.want != "" && (w.Code != 409 || !strings.Contains(got, c.want)) {
			t.Errorf("%s: %d %s", c.from, w.Code, got)
		}
	}
}
