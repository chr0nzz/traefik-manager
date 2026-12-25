package agentrole

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheRingKeepsTheNewestEvents(t *testing.T) {
	log := newEventLog()
	for range keptEvents + 25 {
		log.record("git", "failure")
	}
	all, latest := log.since(0)
	if len(all) != keptEvents || all[0].ID != 26 || latest != keptEvents+25 {
		t.Fatalf("%d events from %d, latest %d", len(all), all[0].ID, latest)
	}
	for i := 1; i < len(all); i++ {
		if all[i].ID <= all[i-1].ID {
			t.Fatal("ids must rise")
		}
	}
	if some, _ := log.since(latest - 1); len(some) != 1 {
		t.Fatalf("%d", len(some))
	}
	if none, _ := log.since(latest + 5); none == nil || len(none) != 0 {
		t.Fatal("an empty list, not null")
	}
}

func TestEventsOfAnotherStartAreSentAgain(t *testing.T) {
	a, b := within(t, t.TempDir()), newEventLog()
	if a.events.boot == "" || a.events.boot == b.boot {
		t.Fatal("each start needs its own token")
	}
	a.failed("git", "auto-push failed: %v", os.ErrPermission)
	a.failed("backup", "two")
	read := func(query string) (out struct {
		Events []event
		Latest int64
		Boot   string
	}) {
		t.Helper()
		w := a.ask("GET", "/api/events"+query, "", mainKey)
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return
	}
	all := read("")
	if len(all.Events) != 2 || all.Events[0].Message != "auto-push failed: permission denied" || all.Events[0].Kind != "git" || !strings.Contains(a.out.String(), "git: auto-push failed: permission denied") {
		t.Fatalf("%+v %s", all, a.out)
	}
	if got := read("?since=1&boot=" + all.Boot); len(got.Events) != 1 || got.Latest != 2 {
		t.Fatalf("%+v", got)
	}
	if got := read("?since=57&boot=before"); len(got.Events) != 2 {
		t.Fatalf("%+v", got)
	}
}

func problems(t *testing.T, environ ...string) []storageProblem {
	t.Helper()
	return storageProblems(loaded(t, environ...))
}

func TestStartCheckOfTheFolders(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write everywhere")
	}
	dir := t.TempDir()
	config, backups := filepath.Join(dir, "config"), filepath.Join(dir, "backups")
	os.MkdirAll(config, 0o755)
	environ := []string{"CONFIG_PATH=" + config, "BACKUP_DIR=" + backups}
	if got := problems(t, environ...); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*", ".*")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	os.Chmod(config, 0o500)
	defer os.Chmod(config, 0o700)
	if got := problems(t, append(environ, "STATIC_CONFIG_PATH="+filepath.Join(config, "traefik.yml"))...); len(got) != 1 || got[0].label != "Dynamic config" || got[0].path != config || got[0].reason == "" {
		t.Fatalf("%+v", got)
	}
	other := filepath.Join(dir, "static")
	os.MkdirAll(other, 0o500)
	os.WriteFile(filepath.Join(dir, "one.yml"), nil, 0o600)
	if got := problems(t, "CONFIG_PATH="+filepath.Join(dir, "one.yml"), "BACKUP_DIR="+filepath.Join(config, "new"), "STATIC_CONFIG_PATH="+other+"/traefik.yml"); len(got) != 2 ||
		got[0].label != "Backups" || !strings.HasPrefix(got[0].reason, "cannot be created: ") || got[1].label != "Static config" {
		t.Fatalf("%+v", got)
	}
}

func TestTheProbeNeverWritesThroughALink(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(t.TempDir(), "victim")
	os.WriteFile(victim, []byte("important"), 0o600)
	probe := filepath.Join(dir, ".tma-write-probe."+strings.TrimSpace(jsonText(os.Getpid())))
	if err := os.Symlink(victim, probe); err != nil {
		t.Fatal(err)
	}
	if got := probeFolder(dir); got != "" {
		t.Fatal(got)
	}
	if b, _ := os.ReadFile(victim); string(b) != "important" {
		t.Fatalf("%q", b)
	}
	if _, err := os.Lstat(probe); err == nil {
		t.Fatal("probe left behind")
	}
}

func jsonText(v any) string { b, _ := json.Marshal(v); return string(b) }
