package agentrole

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

const linkedRoute = "http:\n  routers:\n    linked:\n      rule: Host(`l.example.test`)\n      service: linked\n  services:\n    linked:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.9:80\n"

func linkTree(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	lay(t, dir, map[string]string{"config/real.yml": keptRoute, "out/file.yml": linkedRoute, "far/one/chain.yml": "http: {}\n", "far/two/folder.yml": "http: {}\n", "outside.yml": "http: {}\n"})
	for name, to := range map[string]string{"config/plain.yml": dir + "/out/file.yml", "config/chain.yml": dir + "/hop.yml", "hop.yml": dir + "/far/one/chain.yml",
		"config/folder.yml": dir + "/two/folder.yml", "two": dir + "/far/two", "config/inside.yml": "real.yml", "config/round.yml": dir + "/back.yml", "back.yml": dir + "/config/real.yml"} {
		if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func checkRefusedLinks(t *testing.T, a *inside, dir string, refused map[string]string) {
	t.Helper()
	for name := range refused {
		lay(t, dir, map[string]string{"backups/backups/" + name + oldBackup: "http: {}\n"})
	}
	before := map[string]string{}
	for _, f := range []string{"out/file.yml", "far/one/chain.yml", "far/two/folder.yml"} {
		before[f] = text(t, dir, f)
	}
	l := a.listed(t)
	missed := map[string]string{}
	for _, u := range l.Unreadable {
		missed[u.Name] = u.Error
		if u.Code != "link_owner" || !strings.Contains(u.Error, "belongs to another user") || !strings.Contains(u.Error, "chown -h") {
			t.Errorf("%+v", u)
		}
	}
	if len(missed) != len(refused) || len(l.Files)+len(l.Unreadable) != 6 {
		t.Errorf("read %+v, not read %v", l.Files, missed)
	}
	refusal := func(what, name string, w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != 409 || codeOf(w) != "link_owner" || !strings.Contains(w.Body.String(), refused[name]) {
			t.Errorf("%s %s: %d %s", what, name, w.Code, w.Body)
		}
	}
	for name, link := range refused {
		if !strings.Contains(missed[name], link) {
			t.Errorf("%s does not name %s: %q", name, link, missed[name])
		}
		refusal("save", name, a.saveConfig(name, "changed: 1\n"))
		refusal("restore", name, a.ask("POST", "/api/restore/"+name+oldBackup, "", mainKey))
		refusal("raw save", name, a.saveRaw(name+"::linked", linkedRoute))
		refusal("raw read", name, a.ask("GET", "/api/routes/"+name+"::linked/raw", "", mainKey))
	}
	if w := a.ask("POST", "/api/backup/create", "", mainKey); len(refused) > 0 && (w.Code != 500 || !strings.Contains(w.Body.String(), "belongs to another user")) {
		t.Errorf("backup: %d %s", w.Code, w.Body)
	}
	set, notPushed, err := a.git.(*git).toPush()
	if err != nil || len(notPushed) != len(refused) {
		t.Errorf("push: %v %v", notPushed, err)
	}
	for name := range refused {
		if !slices.Contains(set.Keep, "dynamic/"+name) {
			t.Errorf("the backup does not keep %s: %v", name, set.Keep)
		}
		if err := a.git.(*git).save(restored{path: filepath.Join(dir, "config", name), data: []byte("changed: 1\n")}); err == nil {
			t.Errorf("git restore through %s", name)
		}
	}
	for f, want := range before {
		if text(t, dir, f) != want {
			t.Errorf("%s was changed", f)
		}
	}
}

func TestLinksOfAnotherUserAreNotFollowed(t *testing.T) {
	old := linkOwner
	defer func() { linkOwner = old }()
	for link, name := range map[string]string{"config/plain.yml": "plain.yml", "config/chain.yml": "chain.yml", "hop.yml": "chain.yml", "config/folder.yml": "folder.yml", "two": "folder.yml",
		"config/inside.yml": "", "config/round.yml": "", "back.yml": ""} {
		dir := linkTree(t)
		linkOwner = func(l fileio.Link) int {
			if l.Path == filepath.Join(dir, link) {
				return 4242
			}
			return l.UID
		}
		refused := map[string]string{}
		if name != "" {
			refused[name] = filepath.Join(dir, link)
		}
		checkRefusedLinks(t, within(t, dir), dir, refused)
	}
	dir := linkTree(t)
	linkOwner = func(fileio.Link) int { return 0 }
	a := within(t, dir)
	checkRefusedLinks(t, a, dir, nil)
	for _, name := range []string{"plain.yml", "chain.yml", "folder.yml", "inside.yml"} {
		expect(t, a.saveConfig(name, "saved: 1\n"), 200, "")
	}
	for _, f := range []string{"out/file.yml", "far/one/chain.yml", "far/two/folder.yml", "config/real.yml"} {
		if text(t, dir, f) != "saved: 1\n" {
			t.Errorf("%s was not saved through its link", f)
		}
	}
}

func TestARefusedLinkIsReportedOnce(t *testing.T) {
	dir := linkTree(t)
	old := linkOwner
	defer func() { linkOwner = old }()
	uid := 4242
	linkOwner = func(l fileio.Link) int {
		if l.Path == filepath.Join(dir, "config/plain.yml") {
			return uid
		}
		return l.UID
	}
	os.Symlink("/nonexistent/x.yml", filepath.Join(dir, "config/lost.yml"))
	a := within(t, dir)
	check := func(when string, want int) {
		t.Helper()
		for range 3 {
			a.listed(t)
			a.saveConfig("plain.yml", "a: 1\n")
			a.ask("GET", "/api/routes/plain.yml::linked/raw", "", mainKey)
		}
		items, _ := a.events.since(0)
		logged := strings.Count(a.out.String(), "is not used: ")
		if len(items) != want || logged != want {
			t.Errorf("%s: %d events, %d log lines, want %d: %+v", when, len(items), logged, want, items)
		}
	}
	check("refused", 2)
	uid = 4343
	check("another reason", 3)
	uid = os.Geteuid()
	check("fixed", 3)
	uid = 4343
	check("refused again", 4)
	items, _ := a.events.since(0)
	for _, e := range items {
		if e.Kind != "storage" || !strings.Contains(e.Message, ".yml is not used: ") {
			t.Errorf("%+v", e)
		}
	}
}

func TestAStaticConfigBehindALinkOfAnotherUser(t *testing.T) {
	dir := linkTree(t)
	static := filepath.Join(dir, "etc", "traefik.yml")
	os.MkdirAll(filepath.Dir(static), 0o755)
	if err := os.Symlink(dir+"/far/one/chain.yml", static); err != nil {
		t.Fatal(err)
	}
	old := linkOwner
	defer func() { linkOwner = old }()
	linkOwner = func(fileio.Link) int { return 4242 }
	a := within(t, dir, "STATIC_CONFIG_PATH="+static)
	expect(t, a.ask("POST", "/api/static", body("content", "a: 1\n"), mainKey), 409, "link_owner")
	if w := a.ask("GET", "/api/static", "", mainKey); codeOf(w) != "static_config_unreadable" || !strings.Contains(w.Body.String(), "chown -h") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if text(t, dir, "far/one/chain.yml") != "http: {}\n" {
		t.Error("written")
	}
}

func TestAnExchangedConfigFileIsNeverFollowed(t *testing.T) {
	for _, what := range []string{"file", "folder"} {
		dir := t.TempDir()
		lay(t, dir, map[string]string{"config/x.yml": "a: 0\n", "secret/x.yml": private})
		a := within(t, dir)
		conf := filepath.Join(dir, "config")
		a.backups = &meddling{a.backups, 1, func() {
			if what == "folder" {
				os.Rename(conf, filepath.Join(dir, "moved"))
				os.Symlink(filepath.Join(dir, "secret"), conf)
				return
			}
			os.Remove(filepath.Join(conf, "x.yml"))
			os.Symlink(filepath.Join(dir, "secret/x.yml"), filepath.Join(conf, "x.yml"))
		}}
		w := a.saveConfig("x.yml", "a: 1\n")
		if text(t, dir, "secret/x.yml") != private {
			t.Errorf("%s: written outside: %d %s", what, w.Code, w.Body)
		}
		if what == "folder" && (w.Code != 200 || text(t, dir, "moved/x.yml") != "a: 1\n") {
			t.Errorf("folder: %d %s", w.Code, w.Body)
		}
		if what == "file" && w.Code == 200 {
			t.Error("file: saved")
		}
		for _, name := range names(filepath.Join(dir, "backups/backups")) {
			if text(t, dir, "backups/backups", name) != "a: 0\n" {
				t.Errorf("%s: a backup of another file: %s", what, name)
			}
		}
	}
}

func TestRealLinkOwners(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to give links away")
	}
	for uid, refused := range map[int]bool{0: false, 1: true, 1000: true} {
		for link, name := range map[string]string{"config/plain.yml": "plain.yml", "hop.yml": "chain.yml", "two": "folder.yml", "config/inside.yml": "", "back.yml": ""} {
			dir := linkTree(t)
			if err := os.Lchown(filepath.Join(dir, link), uid, uid); err != nil {
				t.Fatal(err)
			}
			want := map[string]string{}
			if refused && name != "" {
				want[name] = filepath.Join(dir, link)
			}
			checkRefusedLinks(t, within(t, dir), dir, want)
		}
	}
	if err := syscall.Seteuid(1000); err != nil {
		t.Fatal(err)
	}
	defer syscall.Seteuid(0)
	dir := "/tmp/links-of-1000"
	lay(t, dir, map[string]string{"config/real.yml": keptRoute, "out.yml": "http: {}\n"})
	defer os.RemoveAll(dir)
	os.Symlink(dir+"/out.yml", dir+"/config/mine.yml")
	a := within(t, dir)
	if l := a.listed(t); len(l.Files) != 2 || len(l.Unreadable) != 0 {
		t.Errorf("a link of the agent's own user: %+v", l)
	}
	expect(t, a.saveConfig("mine.yml", "saved: 1\n"), 200, "")
}
