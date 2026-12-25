package agentrole

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const upgrades = "../../contract/upgrade/agent/fixtures"

var ownLocks = []string{"backups/.git-push.lock", "backups/.acme-store.lock"}

type leftBehind struct {
	Version, Kind, PUID string
	Phone, Gone         string
	PhoneID             string   `json:"phone_id"`
	Remote              []string `json:"commits_on_the_remote"`
	Backups             struct {
		Backups []struct{ Name, Kind string }
	}
}

func unpack(t *testing.T, file, dir string) {
	t.Helper()
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	for r := tar.NewReader(z); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, filepath.FromSlash(h.Name))
		if !filepath.IsLocal(h.Name) {
			t.Fatalf("%s leaves the folder", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(path, 0o755)
		case tar.TypeReg:
			var b []byte
			if b, err = io.ReadAll(r); err == nil {
				err = os.WriteFile(path, b, h.FileInfo().Mode().Perm())
			}
			err = errors.Join(err, os.Chmod(path, h.FileInfo().Mode().Perm()), os.Chtimes(path, h.ModTime, h.ModTime))
		default:
			t.Fatalf("%s has type %c", h.Name, h.Typeflag)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func everyFile(t *testing.T, dir string, skip ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, _ := filepath.Rel(dir, path)
		if slices.ContainsFunc(skip, func(s string) bool { return name == s || strings.HasPrefix(name, s+"/") }) {
			return nil
		}
		info, err := d.Info()
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		out[name] = fmt.Sprintf("%v %d %d\n%s", info.Mode(), info.Sys().(*syscall.Stat_t).Ino, info.ModTime().UnixNano(), b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func changes(before, after map[string]string) []string {
	var out []string
	for name, was := range before {
		if is, ok := after[name]; !ok {
			out = append(out, name+" gone")
		} else if is != was {
			out = append(out, name+" changed")
		}
	}
	for name := range after {
		if _, ok := before[name]; !ok {
			out = append(out, name+" new")
		}
	}
	slices.Sort(out)
	return out
}

type upgraded struct {
	t    *testing.T
	dir  string
	left leftBehind
	git  *gitServer
	env  []string
}

func upgradeOf(t *testing.T, version, kind string) *upgraded {
	t.Helper()
	u := &upgraded{t: t, dir: t.TempDir(), git: gitHost(t)}
	raw, err := os.ReadFile(filepath.Join(upgrades, version, kind+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &u.left); err != nil {
		t.Fatal(err)
	}
	unpack(t, filepath.Join(upgrades, version, kind+".tar.gz"), u.dir)
	if err := os.RemoveAll(u.git.bare()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(u.dir, "remote", "r.git"), u.git.bare()); err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(u.dir, "config")
	if kind == "single" {
		conf = filepath.Join(conf, "dynamic.yml")
	}
	u.env = u.git.env("CONFIG_PATH="+conf, "STATIC_CONFIG_PATH="+u.path("traefik/traefik.yml"), "ACME_JSON_PATH="+u.path("traefik/acme.json"),
		"GIT_BACKUP_USERNAME=bot", "GIT_BACKUP_TOKEN=fixture-git-token-0123456789", "TMA_RATE_LIMIT=0")
	return u
}

func (u *upgraded) path(name string) string { return filepath.Join(u.dir, filepath.FromSlash(name)) }

func (u *upgraded) must(r *running, method, path, body string) string {
	u.t.Helper()
	a := r.main(method, path, body)
	if a.status != 200 || strings.Contains(a.body, `"ok":false`) {
		u.t.Fatalf("%s %s: %d %s\n%s", method, path, a.status, a.body, r.out)
	}
	return a.body
}

func (u *upgraded) checkKeys(r *running) {
	u.t.Helper()
	if a := r.ask("GET", "/api/configs", "", "X-Api-Key", u.left.Phone); a.status != 200 {
		u.t.Errorf("the key of the phone: %d %s", a.status, a.body)
	}
	if a := r.ask("GET", "/api/configs", "", "X-Api-Key", u.left.Gone); a.status != 401 {
		u.t.Errorf("a key deleted by v1 works: %d", a.status)
	}
	if got := u.must(r, "GET", "/api/keys", ""); !strings.Contains(got, u.left.PhoneID) {
		u.t.Errorf("keys: %s", got)
	}
}

func (u *upgraded) commits() []string {
	return strings.Split(plainGit(u.t, u.git.bare(), "log", "--format=%H", "main"), "\n")
}

func (u *upgraded) push(r *running, port int) {
	u.t.Helper()
	before := u.commits()
	u.edit(r, port)
	u.must(r, "POST", "/api/backup/git/push", "")
	if after := u.commits(); len(after) != len(before)+1 || !slices.Equal(after[1:], before) {
		u.t.Errorf("the history does not go on: %v, then %v", before, after)
	}
	if got := u.git.content("dynamic/dynamic.yml"); !strings.Contains(got+"\n", fmt.Sprintf(":%d\n", port)) {
		u.t.Errorf("the push does not hold the change: %s", got)
	}
}

func (u *upgraded) edit(r *running, port int) {
	u.t.Helper()
	text := strings.Replace(gitText(u.t, u.path("config/dynamic.yml")), "http://10.0.0.10:8082", "http://10.0.0.10:"+fmt.Sprint(port), 1)
	if !strings.Contains(text, fmt.Sprint(":", port)) {
		at := strings.Index(text, "http://10.0.0.10:") + len("http://10.0.0.10:")
		text = text[:at] + fmt.Sprint(port) + text[at+4:]
	}
	body, _ := json.Marshal(map[string]string{"name": "dynamic.yml", "content": text})
	u.must(r, "POST", "/api/configs", string(body))
	if got := gitText(u.t, u.path("config/dynamic.yml")); got != text {
		u.t.Errorf("saved %q", got)
	}
}

func upgradeCases(t *testing.T) [][2]string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(upgrades, "*", "*.json"))
	var out [][2]string
	for _, f := range files {
		out = append(out, [2]string{filepath.Base(filepath.Dir(f)), strings.TrimSuffix(filepath.Base(f), ".json")})
	}
	return out
}

func TestUpgradeFixturesCoverEveryReleaseWithAnAgent(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range upgradeCases(t) {
		parts := strings.Split(c[0], ".")
		seen[parts[1]+" "+c[1]] = true
	}
	for minor := 5; minor <= 17; minor++ {
		for _, kind := range []string{"folder", "single"} {
			if !seen[fmt.Sprint(minor, " ", kind)] {
				t.Errorf("no %s fixture of 1.%d", kind, minor)
			}
		}
		if minor >= 15 && !seen[fmt.Sprint(minor, " puid")] {
			t.Errorf("no PUID fixture of 1.%d", minor)
		}
	}
}

func TestUpgradeFromEveryRelease(t *testing.T) {
	for _, c := range upgradeCases(t) {
		t.Run(c[0]+"/"+c[1], func(t *testing.T) {
			t.Parallel()
			u := upgradeOf(t, c[0], c[1])
			before := everyFile(t, u.dir, ownLocks...)
			for i := range 2 {
				r := start(t, "v2", u.dir, u.env...)
				if r.main("GET", "/health", "").status != 200 {
					t.Fatal("no health")
				}
				for _, path := range []string{"/api/configs", "/api/static", "/api/backups", "/api/backup/git/status", "/api/backup/git/commits", "/api/traefik/certs", "/api/traefik/certs/status", "/api/routes/web/raw", "/api/static/status"} {
					u.must(r, "GET", path, "")
				}
				if got := strings.Count(u.must(r, "GET", "/api/backup/git/commits", ""), `"sha"`); got != len(u.left.Remote) {
					t.Errorf("%d commits, want %d", got, len(u.left.Remote))
				}
				r.stop()
				if got := changes(before, everyFile(t, u.dir, ownLocks...)); len(got) != 0 {
					t.Fatalf("start %d changed files: %v", i+1, got)
				}
				if strings.Contains(r.out.String(), "storage") || strings.Contains(r.out.String(), "cannot") {
					t.Errorf("start %d: %s", i+1, r.out)
				}
			}
			u.restoreAll()
			u.gitWorks()
			u.backToV1()
		})
	}
}

func (u *upgraded) restoreAll() {
	r := start(u.t, "v2", u.dir, u.env...)
	defer r.stop()
	u.checkKeys(r)
	if len(u.left.Backups.Backups) < 4 {
		u.t.Fatalf("only %d backups", len(u.left.Backups.Backups))
	}
	var now struct{ Backups []struct{ Name string } }
	json.Unmarshal([]byte(u.must(r, "GET", "/api/backups", "")), &now)
	for _, b := range u.left.Backups.Backups {
		if !slices.ContainsFunc(now.Backups, func(n struct{ Name string }) bool { return n.Name == b.Name }) {
			u.t.Errorf("%s is not listed", b.Name)
		}
		target := u.path("config/dynamic.yml")
		switch {
		case strings.HasPrefix(b.Name, "apps.yaml."):
			target = u.path("config/apps.yaml")
		case strings.HasPrefix(b.Name, "traefik.yml."):
			target = u.path("traefik/traefik.yml")
		}
		u.must(r, "POST", "/api/restore/"+b.Name, "")
		if want := gitText(u.t, u.path("backups/backups/"+b.Name)); gitText(u.t, target) != want || want == absent {
			u.t.Errorf("%s was not restored", b.Name)
		}
	}
}

func (u *upgraded) gitWorks() {
	r := start(u.t, "v2", u.dir, u.env...)
	defer r.stop()
	u.push(r, 9001)
	oldest := strings.Fields(u.left.Remote[len(u.left.Remote)-2])[0]
	u.must(r, "GET", "/api/backup/git/commit/"+oldest+"/diff", "")
	want := plainGit(u.t, u.git.bare(), "show", oldest+":dynamic/dynamic.yml")
	u.must(r, "POST", "/api/backup/git/restore/"+oldest, "")
	if got := strings.TrimSpace(gitText(u.t, u.path("config/dynamic.yml"))); got != want {
		u.t.Errorf("restored %q, want %q", got, want)
	}
	if text := gitText(u.t, u.path("backups/git-repo/.git/config")); strings.Contains(text, "fixture-git-token") {
		u.t.Errorf("the clone still holds the token: %s", text)
	}
}

func (u *upgraded) backToV1() {
	var made struct{ Key string }
	r := start(u.t, "v2", u.dir, u.env...)
	json.Unmarshal([]byte(u.must(r, "POST", "/api/keys", `{"name":"made by v2"}`)), &made)
	r.stop()
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
	old := start(u.t, "v1", u.dir, u.env...)
	defer old.stop()
	u.checkKeys(old)
	if a := old.ask("GET", "/api/configs", "", "X-Api-Key", made.Key); a.status != 200 {
		u.t.Errorf("v1 does not take a key made by v2: %d", a.status)
	}
	u.push(old, 9002)
	for _, b := range u.left.Backups.Backups[:1] {
		u.must(old, "POST", "/api/restore/"+b.Name, "")
	}
}
