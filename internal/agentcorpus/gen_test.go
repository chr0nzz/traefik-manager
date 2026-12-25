package agentcorpus

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func repository(t *testing.T) string {
	t.Helper()
	root, err := Root()
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestEveryCaseIsRecordedOnce(t *testing.T) {
	known, err := Load(repository(t))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range Cases() {
		if seen[c.ID()] {
			t.Errorf("%s is there twice", c.ID())
		}
		seen[c.ID()] = true
		r := known[c.ID()]
		if r == nil {
			t.Errorf("%s is not recorded, run the generator", c.ID())
			continue
		}
		if len(r.Steps) != len(c.Steps) || len(c.Steps) == 0 {
			t.Errorf("%s: %d answers for %d steps", c.ID(), len(r.Steps), len(c.Steps))
		}
		for _, s := range r.Steps {
			if s.Missed != "" {
				t.Errorf("%s: %s: %s", c.ID(), s.Do, s.Missed)
			}
		}
	}
	for id := range known {
		if !seen[id] {
			t.Errorf("%s is recorded but no case", id)
		}
	}
}

func matches(r Route, do string) bool {
	method, path, _ := strings.Cut(do, " ")
	path, _, _ = strings.Cut(path, "?")
	return regexp.MustCompile("^" + strings.ReplaceAll(regexp.QuoteMeta(r.Method+" "+r.Path), `\{\}`, ".+") + "$").MatchString(method + " " + path)
}

func TestEveryRouteIsAnsweredAndRefused(t *testing.T) {
	if len(Routes) != 42 {
		t.Fatalf("%d routes", len(Routes))
	}
	known, err := Load(repository(t))
	if err != nil {
		t.Fatal(err)
	}
	good, refused := map[Route]int{}, map[Route]int{}
	for _, record := range known {
		for _, s := range record.Steps {
			for _, r := range Routes {
				if !matches(r, s.Do) {
					continue
				}
				if s.Status == 200 {
					good[r]++
				}
				if s.Status == 401 {
					refused[r]++
				}
			}
		}
	}
	for _, r := range Routes {
		if good[r] == 0 || refused[r] < 3 && r.Path != "/health" {
			t.Errorf("%s %s: %d good answers, %d refusals", r.Method, r.Path, good[r], refused[r])
		}
	}
}

func TestTheRecordingsHoldNothingOfThisMachine(t *testing.T) {
	root := repository(t)
	files, _ := filepath.Glob(filepath.Join(dataDir(root), "*.json"))
	if len(files) != len(Areas()) {
		t.Fatalf("%d files for %d areas", len(files), len(Areas()))
	}
	places := []string{"/tmp/tmc-", "/home/", "auto-detect email", os.TempDir() + "/"}
	odd := regexp.MustCompile(`127\.0\.0\.1:([2-9]|\d{2,})|\b\d{10}\b[^0-9]*"at"|[^0-9a-f][0-9a-f]{40}[^0-9a-f]`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range places {
			if strings.Contains(string(b), p) {
				t.Errorf("%s holds %s", f, p)
			}
		}
		if m := odd.Find(b); m != nil {
			t.Errorf("%s holds %s", f, m)
		}
	}
}

func TestNothingIsStartedThatCouldReachTheRealDocker(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "x")
	for text, ok := range map[string]bool{"harmless docker.sock": true, "a /var/run/docker.sock b": false, "unix:///run/docker.sock": false} {
		if err := os.WriteFile(bin, []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := withoutRealSocket(bin); (err == nil) != ok {
			t.Errorf("%q: %v", text, err)
		}
		if _, err := os.Stat(bin); (err == nil) != ok {
			t.Errorf("%q: the program is still there: %v", text, err)
		}
	}
	for _, c := range Cases() {
		if m := c.Env["RESTART_METHOD"]; (m == "socket" || m == "proxy") && c.Env["TRAEFIK_CONTAINER"] != container {
			t.Errorf("%s would restart a container with a common name", c.ID())
		}
		for name, v := range c.Env {
			if strings.Contains(v, "docker.sock") {
				t.Errorf("%s: %s names a real socket", c.ID(), name)
			}
		}
	}
}

func TestTheSocketOfThisMachineIsBuiltOut(t *testing.T) {
	root, bin := repository(t), filepath.Join(t.TempDir(), "x")
	if err := build(root, bin, "./cmd/traefik-manager", "internal", "cmd"); err != nil {
		t.Errorf("the whole program: %v", err)
	}
	if err := build(root, bin, "./cmd/traefik-manager", "cmd"); err == nil {
		t.Error("a build that keeps the address was accepted")
	}
	if err := BuildV1(root, bin); err != nil {
		t.Error(err)
	}
}
