package routes

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func editEnv(t *testing.T, dis yamlrt.Map) *EditEnv {
	raw := &RawEnv{Paths: []string{filepath.Join(t.TempDir(), "dynamic.yml")}, Realpath: pypath.Realpath, BackupDir: t.TempDir(), T: i18n.Null, Now: time.Now}
	return &EditEnv{Raw: raw, Disabled: dis, Ledger: yamlrt.Map{}}
}

func TestOnlyTCPSnapshotsProtectATCPTransport(t *testing.T) {
	snap := func(proto string) yamlrt.Map {
		return yamlrt.Map{{Key: "x", Value: yamlrt.Map{{Key: "protocol", Value: proto},
			{Key: "service", Value: yamlrt.Map{{Key: "loadBalancer", Value: yamlrt.Map{{Key: "serversTransport", Value: "ttp"}}}}}}}}
	}
	for proto, want := range map[string]bool{"tcp": true, "http": false} {
		er := newEditRun(editEnv(t, snap(proto)))
		if got := er.tcpTransportInUse(NewDict(), "ttp"); got != want {
			t.Errorf("%s snapshot: in use %v, want %v", proto, got, want)
		}
	}
}

func TestSnapshotFallbackOwnState(t *testing.T) {
	dir := t.TempDir()
	own := filepath.Join(dir, "manager.yml")
	for cf, want := range map[string]int{"manager": 409, "other": 200} {
		snap := yamlrt.Map{{Key: "web", Value: yamlrt.Map{{Key: "protocol", Value: "http"},
			{Key: "router", Value: yamlrt.Map{{Key: "rule", Value: "Host(`w`)"}}}, {Key: "service", Value: yamlrt.Map{}},
			{Key: "configFile", Value: cf}, {Key: "serviceConfigFile", Value: cf}}}}
		env := editEnv(t, snap)
		env.Raw.Paths = []string{filepath.Join(dir, "dynamic.yml")}
		env.Raw.ActiveDir = dir
		env.Raw.OwnState = func(p string) bool { return p == own }
		res, err := Toggle(env, "web", true)
		if err != nil || res.Status != want || want == 409 && (res.Writes() || res.Body["code"] != "raw_file_unlisted") {
			t.Fatalf("snapshot file %s: %v %+v, want %d", cf, err, res, want)
		}
		if want == 200 && !res.SaveDisabled {
			t.Fatalf("snapshot file %s: result %+v", cf, res)
		}
	}
}

func TestLocalAgentNamedSnapshotIsTaken(t *testing.T) {
	snap := yamlrt.Map{{Key: "protocol", Value: "http"}, {Key: "router", Value: yamlrt.Map{{Key: "rule", Value: "Host(`a`)"}}},
		{Key: "service", Value: yamlrt.Map{}}, {Key: "configFile", Value: ""}}
	form := url.Values{"serviceName": {"agent_x"}, "protocol": {"http"}, "targetIp": {"10.0.0.1"}, "targetPort": {"80"}}
	for key, want := range map[string]int{"agent_x": 409, "dynamic.yml::agent_x": 409, "agent_f.yml::agent_x": 409, "agent_a1::agent_x": 200, "agent_y": 200} {
		res, err := Save(editEnv(t, yamlrt.Map{{Key: key, Value: snap}}), SaveInput{Form: form, Settings: saveSettings()})
		if err != nil || res.Status != want {
			t.Errorf("snapshot %s: %v %+v, want %d", key, err, res, want)
		}
	}
}

func TestMoveWritesTargetBeforeSource(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.yml"), filepath.Join(dir, "b.yml")
	os.WriteFile(a, []byte("http:\n  routers:\n    web: {rule: Host(`w`), service: web-service}\n  services:\n    web-service: {loadBalancer: {servers: [url: 'http://h']}}\n"), 0o644)
	os.WriteFile(b, []byte("http:\n  routers:\n    other: {rule: Host(`o`), service: other}\n"), 0o644)
	env := editEnv(t, yamlrt.Map{})
	env.Raw.Paths = []string{a, b}
	form := url.Values{"serviceName": {"web"}, "protocol": {"http"}, "targetIp": {"10.0.0.1"}, "targetPort": {"80"},
		"isEdit": {"true"}, "originalId": {"a.yml::web"}, "configFile": {"b.yml"}}
	res, err := Save(env, SaveInput{Form: form, Settings: saveSettings()})
	if err != nil || res.Status != 200 {
		t.Fatalf("move: %v %+v", err, res)
	}
	if len(res.writes) != 2 || res.writes[0].path != b || res.writes[1].path != a {
		paths := []string{}
		for _, w := range res.writes {
			paths = append(paths, w.path)
		}
		t.Fatalf("write order %v, want target then source", paths)
	}
	form.Set("backendsJsonHttp", `{"children": [{"kind": "manual", "address": "h:1"}, {"kind": "manual", "address": "h:2"}, {"kind": "manual", "address": "h:3"}], "compositeType": "failover"}`)
	res, err = Save(env, SaveInput{Form: form, Settings: saveSettings()})
	if err != nil || res.Status != 400 || len(res.writes) != 0 {
		t.Fatalf("late refusal after the move cut: %v %+v", err, res)
	}
}

func TestEnableIntoAFileThatIsNoMapIsRefused(t *testing.T) {
	env := editEnv(t, yamlrt.Map{{Key: "web", Value: yamlrt.Map{{Key: "protocol", Value: "http"},
		{Key: "router", Value: yamlrt.Map{{Key: "rule", Value: "Host(`w`)"}}}, {Key: "service", Value: yamlrt.Map{}}}}})
	os.WriteFile(env.Raw.Paths[0], []byte("- a\n- b\n"), 0o644)
	if res, err := Toggle(env, "web", true); err != nil || res.Status != 409 || res.Writes() {
		t.Fatalf("enable into a list file: %v %+v", err, res)
	}
	if b, _ := os.ReadFile(env.Raw.Paths[0]); string(b) != "- a\n- b\n" {
		t.Fatalf("file now %q", b)
	}
}
