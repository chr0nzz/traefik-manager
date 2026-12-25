package providers

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/ownfile/v1form"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const testKey = "H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E="

func newTabs(t *testing.T) (*Tabs, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	var out bytes.Buffer
	logger := log.New(&out, "", 0)
	secrets := &auth.Secrets{ConfigDir: dir, Getenv: func(k string) string {
		if k == "OTP_ENCRYPTION_KEY" {
			return testKey
		}
		return ""
	}}
	path := filepath.Join(dir, "manager.yml")
	store := &settings.Store{Path: path, Env: func(string) (string, bool) { return "", false }, Secrets: secrets, Info: logger, Warn: logger, Error: logger}
	return &Tabs{Settings: store, Agents: agentstore.Open(path, secrets, logger, logger)}, &out
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

func overview(names ...string) any {
	list := []any{}
	for _, n := range names {
		list = append(list, n)
	}
	return yamlrt.Map{{Key: "providers", Value: list}}
}

func english(tab string) string {
	if spec, ok := Label(tab).(*i18n.Spec); ok {
		return notify.Translated(spec).Text
	}
	return Label(tab).(string)
}

func TestFilesMatchV1(t *testing.T) {
	var v struct {
		Cases []struct {
			Kind   string
			Before *string
			Steps  []struct {
				Overview json.RawMessage
				Turned   []string
				Types    [][]string
				After    *string
			}
		}
	}
	load(t, "write.json.gz", &v)
	if len(v.Cases) != 400 {
		t.Fatal("vectors missing")
	}
	turnedOn := 0
	for i, c := range v.Cases {
		tabs, _ := newTabs(t)
		path := tabs.Settings.Path
		apply := tabs.Host
		if c.Kind == "agent" {
			path = tabs.Agents.Path
			apply = func(o any) ([]string, error) { return tabs.Agent("a1", o) }
		}
		if c.Before != nil {
			write(t, path, *c.Before)
		}
		for n, s := range c.Steps {
			turned, err := apply(value(t, s.Overview))
			if err != nil {
				t.Fatalf("%d %s: %v", i, c.Kind, err)
			}
			got := []string{}
			for _, tab := range turned {
				got = append(got, english(tab))
			}
			turnedOn += len(got)
			if !reflect.DeepEqual(got, s.Turned) {
				t.Errorf("%d step %d: %v, v1 %v", i, n, got, s.Turned)
			}
			after := ""
			if s.After != nil {
				after = *s.After
			}
			if now := read(path); !v1form.Same(now, after) {
				t.Fatalf("%d %s step %d:\n got %s\nwant %s", i, c.Kind, n, now, after)
			}
		}
	}
	if turnedOn < 500 {
		t.Fatalf("only %d tabs", turnedOn)
	}
}

const twoAgents = `agents:
  - {id: a1, name: one, url: 'http://a1:8090', api_key: secret-one, visible_tabs: {docker: false}, provider_tabs_seen: [docker]}
  - {id: a2, name: two, url: 'http://a2:8090', api_key: secret-two, provider_tabs_seen: []}
`

func TestATabTurnedOffStaysOffAfterARestart(t *testing.T) {
	tabs, _ := newTabs(t)
	write(t, tabs.Settings.Path, "visible_tabs: {docker: false}\nprovider_tabs_seen: [docker]\n")
	write(t, tabs.Agents.Path, twoAgents)
	host, agents := read(tabs.Settings.Path), read(tabs.Agents.Path)
	for i := 0; i < 2; i++ {
		on, err := tabs.Host(overview("Docker", "File"))
		more, err2 := tabs.Agent("a1", overview("Docker"))
		if len(on)+len(more) != 0 || err != nil || err2 != nil {
			t.Fatalf("%v %v %v %v", on, more, err, err2)
		}
		tabs = &Tabs{Settings: tabs.Settings, Agents: tabs.Agents}
	}
	if read(tabs.Settings.Path) != host || read(tabs.Agents.Path) != agents {
		t.Fatal("a file was written for a tab that was offered before")
	}
}

func TestAnUnchangedOverviewReadsNoFile(t *testing.T) {
	tabs, _ := newTabs(t)
	write(t, tabs.Settings.Path, "domains: [a.com]\n")
	write(t, tabs.Agents.Path, twoAgents)
	if on, err := tabs.Host(overview("Docker")); len(on) != 1 || err != nil {
		t.Fatalf("%v %v", on, err)
	}
	if on, err := tabs.Agent("a1", overview("Nomad")); len(on) != 1 || err != nil {
		t.Fatalf("%v %v", on, err)
	}
	os.Remove(tabs.Settings.Path)
	os.Remove(tabs.Agents.Path)
	tabs.Host(overview("Docker", "File", "x"))
	tabs.Agent("a1", overview("nomad"))
	if read(tabs.Settings.Path) != "" || read(tabs.Agents.Path) != "" {
		t.Fatal("the files are opened again each minute")
	}
	write(t, tabs.Agents.Path, twoAgents)
	if on, _ := tabs.Agent("a1", overview("Nomad")); len(on) != 0 || read(tabs.Agents.Path) != twoAgents {
		t.Fatal("agents.yml is read again for the same list")
	}
	if on, _ := tabs.Agent("a1", overview("Nomad", "ECS")); len(on) != 2 {
		t.Fatalf("a provider that comes later is missed: %v", on)
	}
	tabs.Keep(map[string]bool{"a2": true})
	if len(tabs.last) != 0 {
		t.Fatal("a removed agent is remembered")
	}
}

func TestAgentFieldsAndSecretsStay(t *testing.T) {
	tabs, out := newTabs(t)
	write(t, tabs.Agents.Path, twoAgents)
	os.Chmod(tabs.Agents.Path, 0o600)
	if on, err := tabs.Agent("a2", overview("Docker")); !reflect.DeepEqual(on, []string{"docker"}) || err != nil {
		t.Fatalf("%v %v", on, err)
	}
	agents, err := tabs.Agents.Load()
	if err != nil || len(agents) != 2 || agents[0].Text("api_key") != "secret-one" || agents[1].Text("api_key") != "secret-two" {
		t.Fatalf("%v %v", agents, err)
	}
	if v, _ := agents[0].Get("visible_tabs").(yamlrt.Map).Get("docker"); v != false {
		t.Fatal("the other agent changed")
	}
	if now := read(tabs.Agents.Path); strings.Contains(now, "secret-") || strings.Contains(out.String(), "secret-") {
		t.Fatal("a key is in plain text")
	}
	if st, _ := os.Stat(tabs.Agents.Path); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", st.Mode().Perm())
	}
	if on, err := tabs.Agent("gone", overview("Docker")); len(on) != 0 || err != nil {
		t.Fatalf("%v %v", on, err)
	}
}

func TestBrokenFilesAreNotWrittenOverAndTriedAgain(t *testing.T) {
	tabs, _ := newTabs(t)
	const broken = "domains: [a.com\n"
	write(t, tabs.Settings.Path, broken)
	write(t, tabs.Agents.Path, "agents: [\n")
	on, _ := tabs.Host(overview("Docker"))
	more, err := tabs.Agent("a1", overview("Docker"))
	if len(on)+len(more) != 0 || err == nil || read(tabs.Settings.Path) != broken || read(tabs.Agents.Path) != "agents: [\n" {
		t.Fatalf("%v %v %v %q %q", on, more, err, read(tabs.Settings.Path), read(tabs.Agents.Path))
	}
	write(t, tabs.Settings.Path, "domains: [a.com]\n")
	write(t, tabs.Agents.Path, twoAgents)
	on, err = tabs.Host(overview("Docker"))
	more, err2 := tabs.Agent("a2", overview("Docker"))
	if len(on) != 1 || len(more) != 1 || err != nil || err2 != nil {
		t.Fatalf("not tried again: %v %v %v %v", on, more, err, err2)
	}
}

func TestAgentTabsWaitForTheLock(t *testing.T) {
	tabs, _ := newTabs(t)
	write(t, tabs.Agents.Path, twoAgents)
	unlock, ok := tabs.Agents.Lock()
	if !ok {
		t.Fatal("no lock")
	}
	done := make(chan error)
	go func() {
		_, err := tabs.Agent("a1", overview("Nomad"))
		done <- err
	}()
	select {
	case <-done:
		t.Error("written without the lock")
	case <-time.After(150 * time.Millisecond):
	}
	write(t, tabs.Agents.Path, strings.Replace(twoAgents, "name: two", "name: renamed", 1))
	unlock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if now := read(tabs.Agents.Path); !strings.Contains(now, "renamed") || !strings.Contains(now, "nomad") {
		t.Fatalf("a change is lost: %s", now)
	}
}

func v1(t *testing.T, dir string) func(string) {
	t.Helper()
	python := ""
	for _, c := range []string{os.Getenv("TM_PYTHON"), filepath.Join(os.Getenv("HOME"), ".venvs", "traefik-manager", "bin", "python"), "python3"} {
		if p, err := exec.LookPath(c); c != "" && err == nil && exec.Command(p, "-c", "import ruamel.yaml, flask_babel, requests").Run() == nil {
			python = p
			break
		}
	}
	if python == "" {
		if os.Getenv("TM_PYTHON") != "" {
			t.Fatal("TM_PYTHON cannot run v1")
		}
		t.Skip("no Python with the v1 requirements (set TM_PYTHON)")
	}
	cmd := exec.Command(python, "-I", filepath.Join("testdata", "share_v1.py"))
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "SETTINGS_PATH=" + filepath.Join(dir, "manager.yml"),
		"CONFIG_PATH=" + filepath.Join(dir, "dynamic.yml"), "BACKUP_DIR=" + filepath.Join(dir, "b"), "OTP_ENCRYPTION_KEY=" + testKey}
	in, _ := cmd.StdinPipe()
	pipe, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); cmd.Wait() })
	out := bufio.NewScanner(pipe)
	wait := func(want string) {
		for out.Scan() {
			if strings.HasPrefix(out.Text(), want) {
				return
			}
		}
		t.Error("v1 stopped")
	}
	wait("ready")
	return func(what string) { fmt.Fprintln(in, what); wait("done") }
}

func TestV1AndGoChangeTheFilesAtTheSameTime(t *testing.T) {
	tabs, _ := newTabs(t)
	write(t, tabs.Settings.Path, "domains: [a.com]\n")
	write(t, tabs.Agents.Path, twoAgents)
	ask := v1(t, filepath.Dir(tabs.Settings.Path))
	names := []string{"Docker", "Swarm", "Nomad", "ECS", "Consul", "Etcd", "Redis", "ZooKeeper", "HTTP", "Internal"}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range names {
			ask(fmt.Sprintf("host d%d.com", i))
			ask(fmt.Sprintf("agent d%d.com", i))
			ask("tabs " + names[len(names)-1-i])
		}
	}()
	for _, n := range names {
		if _, err := tabs.Host(overview(n)); err != nil {
			t.Error(err)
		}
		if _, err := tabs.Agent("a1", overview(n)); err != nil {
			t.Error(err)
		}
	}
	<-done
	s := tabs.Settings.Load()
	domains, _ := s.Get("domains")
	seen, _ := s.Get("provider_tabs_seen")
	agents, err := tabs.Agents.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(domains.([]any)) != 11 || len(seen.([]any)) != 10 {
		t.Errorf("manager.yml lost a change: %v %v", domains, seen)
	}
	if n := len(agents[1].Get("domains").([]any)); n != 10 {
		t.Errorf("agents.yml lost a change: %d", n)
	}
	if n := len(agents[0].Get("provider_tabs_seen").([]any)); n != 10 {
		t.Errorf("tabs offered to a1: %v", agents[0].Get("provider_tabs_seen"))
	}
	if agents[0].Text("api_key") != "secret-one" {
		t.Error("a key is lost")
	}
}
