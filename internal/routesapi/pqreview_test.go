package routesapi

import (
	"context"
	"errors"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/pqlog"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestTheSameAddressWrittenDifferently(t *testing.T) {
	names := map[string][]string{"keeper": {"172.20.0.5"}, "keeper.lan": {"172.20.0.5", "fd00::5"}, "other": {"172.20.0.6"}}
	book := &addressBook{resolve: func(host string) []string { return names[host] }}
	for _, tc := range []struct {
		forward, service string
		same, sure       bool
	}{
		{"http://keeper:9091/check", "http://keeper:9091", true, true}, {"http://KEEPER:9091", "http://keeper:9091/", true, true},
		{"http://keeper:9091", "http://172.20.0.5:9091", true, true}, {"http://172.20.0.5:9091", "http://keeper.lan:9091", true, true},
		{"http://keeper/check", "http://172.20.0.5:80", true, true}, {"https://keeper", "https://172.20.0.5:443", true, true}, {"http://[fd00::5]:9091", "http://keeper.lan:9091", true, true},
		{"http://keeper", "https://172.20.0.5", false, true}, {"http://keeper:9091", "http://172.20.0.5:9092", false, true}, {"http://keeper:9091", "http://172.20.0.6:9091", false, true},
		{"http://keeper:9091", "http://other:9091", false, true}, {"http://nobody:9091", "http://172.20.0.5:9091", false, false}, {"http://nobody:9091", "http://172.20.0.5:1", false, true}, {"http://keeper:9091", "::", false, true},
	} {
		u, _ := url.Parse(tc.forward)
		if same, sure := book.same(u, tc.service); same != tc.same || sure != tc.sure {
			t.Errorf("%s and %s: %v %v", tc.forward, tc.service, same, sure)
		}
	}
}

func TestASignInPageThatIsNotCertain(t *testing.T) {
	h, tr := homeGate(t)
	service := func(name, url string) map[string]any {
		return map[string]any{"name": name, "loadBalancer": map[string]any{"servers": []any{map[string]any{"url": url}}}}
	}
	h.api.Names = func(_ context.Context, host string) ([]string, error) {
		if strings.TrimSuffix(host, ".") == "wild.test" {
			return []string{"172.20.0.5"}, nil
		}
		return nil, errors.New("no such name")
	}
	tr.services = []any{service("z@file", "http://10.9.9.9:80"), service("door@docker", "http://172.20.0.5:9091")}
	tr.routers["http"][5] = liveRouter("box@docker", "Host(`box.test`)", "", "service", "door")
	tr.middlewares = []any{map[string]any{"name": "ask@file", "forwardAuth": map[string]any{"address": "http://nobody.invalid:9091/check"}}}
	_, card, raw := h.pq("GET", "", nil)
	if r := card.row("box@docker"); r.SignIn || !r.May || !r.Listed || r.Keep || strings.Count(raw, `"maySignIn":true`) != 1 {
		t.Errorf("%s", raw)
	}
	for _, address := range []string{"http://172.20.0.5:9091/check", "http://wild.test:9091/check"} {
		tr.middlewares = []any{map[string]any{"name": "ask@file", "forwardAuth": map[string]any{"address": address}}}
		if _, card, raw = h.pq("GET", "", nil); !card.row("box@docker").SignIn || card.row("box@docker").May {
			t.Errorf("%s: %s", address, raw)
		}
	}
}

func TestThePortOfTheTest(t *testing.T) {
	p := &pqSetting{here: false}
	p.points = append(p.points, yamlrt.Map{{Key: "name", Value: "web"}, {Key: "address", Value: ":80"}}, yamlrt.Map{{Key: "name", Value: "websecure"}, {Key: "address", Value: ":8443/tcp"}})
	if got := strings.Join(p.portsOf("websecure", "5000"), " "); got != "8443 443" {
		t.Errorf("Traefik Manager opened by its own port: %s", got)
	}
	p.here = true
	if got := strings.Join(p.portsOf("websecure", "9443"), " "); got != "9443 8443 443" {
		t.Errorf("opened through this Traefik: %s", got)
	}
}

func TestTheListOfSitesIsAList(t *testing.T) {
	h, _ := homeGate(t)
	for _, open := range []any{"zebra@file", map[string]any{"a": 1}, 3, []any{1}} {
		if code, _, raw := h.pq("POST", "", map[string]any{"do": "look", "open": open}); code != 400 {
			t.Errorf("%v: %d %s", open, code, raw)
		}
	}
}

func TestRightAfterAStartItIsStillCounting(t *testing.T) {
	h, _ := homeGate(t)
	h.api.Days = &pqlog.Store{Path: t.TempDir() + "/" + pqlog.StoreName}
	if _, card, raw := h.pq("GET", "", nil); !card.Counted.Filling || card.Counted.Known {
		t.Errorf("%s", raw)
	}
	h.api.Days.Put("", pqlog.NewDaily(), time.Now())
	if _, card, raw := h.pq("GET", "", nil); card.Counted.Filling {
		t.Errorf("counted, nothing there: %s", raw)
	}
}

func TestTurningOffGivesAnOwnProfileBack(t *testing.T) {
	for _, gone := range []bool{false, true} {
		h, tr := homeGate(t)
		open := []any{"zebra@file"}
		h.must("prepare", open)
		_, look, _ := h.step("look", open)
		if code, _, raw := h.step("on", open, "seen", look.Seen, "anyway", true); code != 200 {
			t.Fatalf("%d %s", code, raw)
		}
		if code, _, raw := h.step("confirm", nil); code != 200 {
			t.Fatalf("%d %s", code, raw)
		}
		path := filepath.Join(h.dir, "dynamic.yml")
		text, _ := os.ReadFile(path)
		if strings.Contains(string(text), "options: mine") {
			t.Fatalf("%s", text)
		}
		if gone {
			os.WriteFile(path, []byte(strings.Replace(string(text), "    mine:", "    renamed:", 1)), 0o644)
		}
		code, _, raw := h.step("off", nil)
		if code != 200 || strings.Contains(raw, `"lost":["lax (mine)"]`) != gone || strings.Contains(raw, "Some sites did not get their own TLS profile back. lax: its TLS profile mine is gone") != gone || strings.Contains(h.files()[0], "options: mine") == gone {
			t.Fatalf("gone %v: %d %s\n%s", gone, code, raw, h.files()[0])
		}
		if gone {
			continue
		}
		tr.routers["http"][2] = liveRouter("lax@file", "Host(`lax.test`)", "mine@file")
		if _, card, raw := h.pq("GET", "", nil); card.row("lax@file").State != "open" || card.row("lax@file").Keep || !card.row("zebra@file").Keep {
			t.Errorf("the choice is remembered: %s", raw)
		}
	}
}

func TestANewNameKeepsTheNoteOfASite(t *testing.T) {
	const file = "http:\n  routers:\n    bank:\n      rule: Host(`bank.test`)\n      entryPoints: [websecure]\n      service: bank\n      tls: {}\n  services:\n    bank:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.1:80\ntls:\n  options:\n    default: {minVersion: VersionTLS13, curvePreferences: [X25519MLKEM768]}\n    modern: {minVersion: VersionTLS13}\n"
	for _, hosts := range []string{"", "hosts: [tm.test], keep: [tm], "} {
		note := "managed_middlewares: {\"pq::default\": {kind: post-quantum-only, strict: true, " + hosts + "sites: [], old: {bank: modern}, own: {bank: {minversion: VersionTLS13}}}}\n"
		for how, do := range map[string]func(h *entityGate) *httptest.ResponseRecorder{
			"raw editor": func(h *entityGate) *httptest.ResponseRecorder {
				return h.call("POST", "/api/routes/bank/raw", map[string]any{"content": "http:\n  routers:\n    vault:\n      rule: Host(`bank.test`)\n      entryPoints: [websecure]\n      service: bank\n      tls: {}\n"})
			},
			"form": func(h *entityGate) *httptest.ResponseRecorder {
				form := rename(guardForm("bank.test", "default"), "bank", "vault")
				form.Set("serviceRef", "bank")
				return h.do("POST", "/save", form.Encode(), formHeaders)
			},
		} {
			h := newEntityGate(t, file, "http: {}\n", note)
			if w := do(h); w.Code != 200 || !strings.Contains(h.files()[0], "vault:") {
				t.Fatalf("%s: %d %s\n%s", how, w.Code, w.Body, h.files()[0])
			}
			s, _ := h.api.readableSettings()
			ledger, _ := dictSetting(s, "managed_middlewares")
			if got := routes.OwnSites(ledger, ""); !slices.Equal(got, []string{"vault"}) {
				t.Errorf("%s, hosts %q: %v\n%s", how, hosts, got, h.manager())
			}
		}
	}
}
