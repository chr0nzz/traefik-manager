package routesapi

import (
	"net/url"
	"os"
	"strings"
	"testing"
)

const twinFile = "http:\n  routers:\n    twin: {rule: Host(`t`), service: s}\n    keep: {rule: Host(`k`), service: s}\n  services:\n    s: {loadBalancer: {servers: [{url: 'http://s'}]}}\n"

func TestDeletingADisabledRouteKeepsALiveTwin(t *testing.T) {
	for _, tc := range []struct {
		name, disabled, sent string
		code                 int
		live, kept           bool
	}{
		{"disabled tcp", "tcp", "", 200, true, false},
		{"disabled udp", "udp", "", 200, true, false},
		{"disabled tcp named", "tcp", "tcp", 200, true, false},
		{"live http named", "tcp", "HTTP", 200, false, true},
		{"nothing of that protocol", "tcp", "udp", 404, true, true},
		{"unknown protocol", "tcp", "x", 200, true, false},
		{"same protocol", "http", "", 200, false, true},
		{"no disabled route", "", "", 200, false, false},
	} {
		for _, agent := range []bool{false, true} {
			side, prefix := "host", ""
			if agent {
				side, prefix = "agent", "agent_a1::"
			}
			t.Run(tc.name+" on the "+side, func(t *testing.T) {
				f := newFileAgent(t, false, "dynamic.yml", twinFile)
				h := agentGate(t, map[string]string{"a1": f.srv.URL})
				if err := os.WriteFile(h.cfg, []byte(twinFile), 0o644); err != nil {
					t.Fatal(err)
				}
				if tc.disabled != "" {
					h.appendSettings(t, "disabled_routes: {'"+prefix+"dynamic.yml::twin': {protocol: "+tc.disabled+", router: {rule: x, service: d}, service: {}, configFile: dynamic.yml}}\n")
				}
				form := url.Values{"configFile": {"dynamic.yml"}}
				if tc.sent != "" {
					form.Set("protocol", tc.sent)
				}
				if agent {
					form.Set("agent_id", "a1")
				}
				w := h.do("POST", "/delete/dynamic.yml::twin", form.Encode(), formHeaders)
				host, _ := os.ReadFile(h.cfg)
				now, other := string(host), f.files["dynamic.yml"]
				if agent {
					now, other = other, now
				}
				settings, _ := readSettings(h.settings)
				if w.Code != tc.code {
					t.Fatalf("answer %d %s", w.Code, w.Body)
				}
				if strings.Contains(now, "twin:") != tc.live || !strings.Contains(now, "keep:") || other != twinFile {
					t.Errorf("live route kept should be %v, file\n%s", tc.live, now)
				}
				if strings.Contains(string(settings), "::twin") != tc.kept {
					t.Errorf("disabled route kept should be %v, settings\n%s", tc.kept, settings)
				}
			})
		}
	}
}

func TestADeleteNamesTheLiveOrTheDisabledRoute(t *testing.T) {
	for _, tc := range []struct {
		name, saved, id, enabled, protocol string
		code                               int
		live                               bool
		kept                               string
	}{
		{"disabled", "dynamic.yml::twin", "dynamic.yml::twin", "false", "", 200, true, ""},
		{"live", "dynamic.yml::twin", "dynamic.yml::twin", "true", "", 200, false, "dynamic.yml::twin"},
		{"disabled with its protocol", "dynamic.yml::twin", "dynamic.yml::twin", " False ", "http", 200, true, ""},
		{"disabled of another protocol", "dynamic.yml::twin", "dynamic.yml::twin", "false", "tcp", 404, true, "dynamic.yml::twin"},
		{"live of another protocol", "dynamic.yml::twin", "dynamic.yml::twin", "true", "udp", 404, true, "dynamic.yml::twin"},
		{"no disabled one", "", "dynamic.yml::twin", "false", "", 404, true, ""},
		{"no live one", "dynamic.yml::gone", "dynamic.yml::gone", "true", "", 404, true, "dynamic.yml::gone"},
		{"disabled of another file", "old.yml::twin", "dynamic.yml::twin", "false", "", 404, true, "old.yml::twin"},
		{"disabled by its name alone", "old.yml::twin", "twin", "false", "", 200, true, ""},
		{"not named", "dynamic.yml::twin", "dynamic.yml::twin", "", "", 200, false, "dynamic.yml::twin"},
		{"other value", "dynamic.yml::twin", "dynamic.yml::twin", "x", "", 200, false, "dynamic.yml::twin"},
	} {
		for _, agent := range []bool{false, true} {
			side, prefix, stranger := "host", "", "agent_a1::"
			if agent {
				side, prefix, stranger = "agent", "agent_a1::", ""
			}
			t.Run(tc.name+" on the "+side, func(t *testing.T) {
				f := newFileAgent(t, false, "dynamic.yml", twinFile)
				h := agentGate(t, map[string]string{"a1": f.srv.URL})
				if err := os.WriteFile(h.cfg, []byte(twinFile), 0o644); err != nil {
					t.Fatal(err)
				}
				snapshot := ": {protocol: http, router: {rule: x, service: d}, service: {}, configFile: dynamic.yml}"
				rows := "'" + stranger + "third.yml::twin'" + snapshot
				if tc.saved != "" {
					rows += ", '" + prefix + tc.saved + "'" + snapshot
				}
				h.appendSettings(t, "disabled_routes: {"+rows+"}\n")
				form := url.Values{"enabled": {tc.enabled}, "protocol": {tc.protocol}}
				if strings.Contains(tc.id, "::") {
					form.Set("configFile", "dynamic.yml")
				}
				if agent {
					form.Set("agent_id", "a1")
				}
				w := h.do("POST", "/delete/"+tc.id, form.Encode(), formHeaders)
				host, _ := os.ReadFile(h.cfg)
				now, other := string(host), f.files["dynamic.yml"]
				if agent {
					now, other = other, now
				}
				saved, _ := readSettings(h.settings)
				if w.Code != tc.code {
					t.Fatalf("answer %d %s", w.Code, w.Body)
				}
				if strings.Contains(now, "twin:") != tc.live || !strings.Contains(now, "keep:") || other != twinFile {
					t.Errorf("live route kept should be %v, file\n%s", tc.live, now)
				}
				text := string(saved)
				if !strings.Contains(text, stranger+"third.yml::twin") {
					t.Errorf("the disabled route of another server is gone\n%s", text)
				}
				if tc.kept != "" && !strings.Contains(text, prefix+tc.kept) || tc.kept == "" && tc.saved != "" && strings.Contains(text, prefix+tc.saved) {
					t.Errorf("disabled route kept should be %q, settings\n%s", tc.kept, text)
				}
			})
		}
	}
}

func TestAHostDeleteKeepsTheDisabledRouteOfAnAgent(t *testing.T) {
	h := agentGate(t, map[string]string{})
	h.appendSettings(t, "disabled_routes: {'agent_a1::twin': {protocol: http, router: {rule: x, service: d}, service: {}, configFile: dynamic.yml}}\n")
	if w := h.do("POST", "/delete/twin", "enabled=false", formHeaders); w.Code != 404 {
		t.Fatalf("answer %d %s", w.Code, w.Body)
	}
	if saved, _ := readSettings(h.settings); !strings.Contains(string(saved), "agent_a1::twin") {
		t.Errorf("the disabled route of the agent is gone\n%s", saved)
	}
}

func TestADisabledRouteIsDeletedWhileTheFilesCannotBeRead(t *testing.T) {
	f := newFileAgent(t, false, "dynamic.yml", twinFile)
	h := agentGate(t, map[string]string{"a1": f.srv.URL})
	h.appendSettings(t, "disabled_routes: {'agent_a1::dynamic.yml::twin': {protocol: http, router: {rule: x, service: d}, service: {}, configFile: dynamic.yml}}\n")
	f.srv.Close()
	if w := h.do("POST", "/delete/dynamic.yml::twin", "agent_id=a1&enabled=true", formHeaders); w.Code == 200 {
		t.Fatalf("live: %d %s", w.Code, w.Body)
	}
	if w := h.do("POST", "/delete/dynamic.yml::twin", "agent_id=a1&enabled=false", formHeaders); w.Code != 200 {
		t.Fatalf("disabled: %d %s", w.Code, w.Body)
	}
}

func TestDeleteUnderAnOldNameUsesTheOnlyFileOfTheAgent(t *testing.T) {
	f := newFileAgent(t, true, "only.yml", twinFile)
	h := agentGate(t, map[string]string{"a1": f.srv.URL})
	w := h.do("POST", "/delete/old.yml::twin", "agent_id=a1&configFile=old.yml", formHeaders)
	if got := f.files["only.yml"]; w.Code != 200 || strings.Contains(got, "twin:") || !strings.Contains(got, "keep:") {
		t.Fatalf("answer %d %s, file\n%s", w.Code, w.Body, got)
	}
	if len(f.posts) != 1 || f.posts[0] != "only.yml" {
		t.Fatalf("written %v", f.posts)
	}
}
