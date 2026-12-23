package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func TestGitStageWritesRegularFilesOfTheClone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need privileges")
	}
	cases := map[string]func(outside string) map[string]string{
		"config file":    func(o string) map[string]string { return map[string]string{"dynamic/dynamic.yml": o + "/keep.yml"} },
		"static file":    func(o string) map[string]string { return map[string]string{"static/traefik.yml": o + "/keep.yml"} },
		"dynamic folder": func(o string) map[string]string { return map[string]string{"dynamic": o} },
		"static folder":  func(o string) map[string]string { return map[string]string{"static": o} },
		"missing target": func(o string) map[string]string {
			return map[string]string{"dynamic/dynamic.yml": o + "/new.yml", "static": o + "/newdir"}
		},
		"none": func(string) map[string]string { return nil },
	}
	for name, links := range cases {
		for _, single := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				root := t.TempDir()
				repo, outside, cfg := filepath.Join(root, "repo"), filepath.Join(root, "outside"), filepath.Join(root, "cfg")
				for _, d := range []string{repo, outside, cfg} {
					os.MkdirAll(d, 0o755)
				}
				os.WriteFile(filepath.Join(outside, "keep.yml"), []byte("keep"), 0o644)
				os.WriteFile(filepath.Join(root, "real.yml"), []byte("http: {}\n"), 0o644)
				if err := os.Symlink(filepath.Join(root, "real.yml"), filepath.Join(cfg, "dynamic.yml")); err != nil {
					t.Skip("links not available")
				}
				os.WriteFile(filepath.Join(root, "traefik.yml"), []byte("log: {}\n"), 0o644)
				for link, target := range links(outside) {
					p := filepath.Join(repo, link)
					os.MkdirAll(filepath.Dir(p), 0o755)
					if err := os.Symlink(target, p); err != nil {
						t.Fatal(err)
					}
				}
				a := &App{cfg: &Config{ConfigPath: cfg, StaticConfigPath: filepath.Join(root, "traefik.yml")}}
				if single {
					a.cfg.ConfigPath = filepath.Join(cfg, "dynamic.yml")
				}
				if err := a.gitStage(filepath.Join(repo, "dynamic"), filepath.Join(repo, "static")); err != nil {
					t.Fatal(err)
				}
				if b, _ := os.ReadFile(filepath.Join(outside, "keep.yml")); string(b) != "keep" {
					t.Errorf("a file outside the clone changed: %q", b)
				}
				if entries, _ := os.ReadDir(outside); len(entries) != 1 {
					t.Errorf("files outside the clone: %v", entries)
				}
				for p, want := range map[string]string{"dynamic": "", "static": "", "dynamic/dynamic.yml": "http: {}\n", "static/traefik.yml": "log: {}\n"} {
					info, err := os.Lstat(filepath.Join(repo, p))
					if err != nil || info.Mode()&os.ModeSymlink != 0 {
						t.Fatalf("%s: %v %v", p, info, err)
					}
					if want != "" {
						if b, _ := os.ReadFile(filepath.Join(repo, p)); string(b) != want {
							t.Errorf("%s: %q", p, b)
						}
					}
				}
				if info, err := os.Lstat(filepath.Join(cfg, "dynamic.yml")); err != nil || info.Mode()&os.ModeSymlink == 0 {
					t.Errorf("the config link was replaced: %v %v", info, err)
				}
			})
		}
	}
}

func TestGitStageStopsWhenAFolderCannotBeMade(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "dynamic"), []byte("x"), 0o644)
	a := &App{cfg: &Config{ConfigPath: filepath.Join(root, "missing.yml")}}
	if err := a.gitStage(filepath.Join(root, "dynamic"), filepath.Join(root, "static")); err == nil {
		t.Fatal("no error")
	}
}

func TestGitCommitTakesOneTurnAtATime(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := t.TempDir()
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(root, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	repo, cfg := filepath.Join(root, "repo"), filepath.Join(root, "dynamic.yml")
	os.MkdirAll(repo, 0o755)
	os.WriteFile(cfg, []byte("http: {}\n"), 0o644)
	a := &App{cfg: &Config{ConfigPath: cfg}}
	for _, args := range [][]string{{"init"}, {"config", "user.email", "test@localhost"}, {"config", "user.name", "test"}} {
		if _, errOut, rc := a.gitRun(args, repo); rc != 0 {
			t.Fatal(errOut)
		}
	}
	var wg sync.WaitGroup
	results := make(chan bool, 8)
	for i := 0; i < 8; i++ {
		wg.Go(func() {
			changed, err := a.gitCommit(repo, "backup", false)
			if err != nil {
				t.Error(err)
			}
			results <- changed
		})
	}
	wg.Wait()
	close(results)
	commits := 0
	for changed := range results {
		if changed {
			commits++
		}
	}
	if commits != 1 {
		t.Errorf("%d commits for one change", commits)
	}
	if out, _, _ := a.gitRun([]string{"show", "HEAD:dynamic/dynamic.yml"}, repo); out != "http: {}" {
		t.Errorf("committed %q", out)
	}
}
