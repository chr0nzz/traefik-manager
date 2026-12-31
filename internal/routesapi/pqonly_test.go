package routesapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/readiness"
)

type pqTraefik struct {
	version   string
	providers []string
	routers   map[string][]any
	srv       *httptest.Server
}

func liveRouter(name, rule, options string, more ...any) map[string]any {
	tls := map[string]any{}
	if options != "" {
		tls["options"] = options
	}
	return with(map[string]any{"name": name, "provider": strings.Split(name, "@")[1], "rule": rule, "entryPoints": []any{"websecure"}, "service": "s", "tls": tls}, more...)
}

func newPQTraefik(t *testing.T) *pqTraefik {
	tr := &pqTraefik{version: "3.8.3", providers: []string{"File", "Docker"}, routers: map[string][]any{
		"http": {liveRouter("tm@file", "Host(`tm.test`)", ""), liveRouter("app@docker", "Host(`app.test`)", ""), liveRouter("mtls@file", "Host(`m.test`)", "clients@file")},
		"tcp":  {liveRouter("db@file", "HostSNI(`db.test`)", ""), liveRouter("vault@file", "HostSNI(`v.test`)", "", "tls", map[string]any{"passthrough": true})}}}
	tr.srv = httptest.NewServer(http.HandlerFunc(tr.serve))
	t.Cleanup(tr.srv.Close)
	return tr
}

func (tr *pqTraefik) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	path := strings.Replace(r.URL.Path, "/api/traefik/", "/api/", 1)
	var out any = []any{}
	switch path {
	case "/api/version":
		out = map[string]any{"Version": tr.version}
	case "/api/overview":
		out = map[string]any{"providers": tr.providers}
	case "/api/entrypoints":
		out = []any{map[string]any{"name": "websecure", "address": ":1"}}
	case "/api/http/routers":
		out = tr.routers["http"]
	case "/api/tcp/routers":
		out = tr.routers["tcp"]
	case "/api/routers":
		out = map[string]any{"http": tr.routers["http"], "tcp": tr.routers["tcp"], "udp": []any{}}
	}
	json.NewEncoder(w).Encode(out)
}

const pqFileA = `# mine
http:
  routers:
    tm: {rule: "Host(` + "`tm.test`" + `)", service: s, tls: {certResolver: le}}  # me
    mtls: {rule: "Host(` + "`m.test`" + `)", service: s, tls: {options: clients}}
tls:
  options:
    clients: {clientAuth: {clientAuthType: RequireAnyClientCert}}
`

const pqFileB = `tls:
  options:
    # careful
    default:
      sniStrict: true  # keep
      minVersion: VersionTLS12
      cipherSuites:
        - TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256
      clientAuth:
        clientAuthType: VerifyClientCertIfGiven
      alpnProtocols: [h2]
`

const pqSettings = "self_route: {domain: tm.test}\n"

func pqGate(t *testing.T, a, b string) (*entityGate, *pqTraefik) {
	tr := newPQTraefik(t)
	h := newEntityGate(t, a, b, pqSettings)
	raw, _ := os.ReadFile(h.settings)
	os.WriteFile(h.settings, []byte(strings.Replace(string(raw), "http://127.0.0.1:1", tr.srv.URL, 1)), 0o600)
	h.api.PqCount = func(*gate.Call, string) []byte {
		return []byte(`{"known":true,"source":"log","whole":true,"classic":3,"pq":9,"routers":[{"router":"app@docker","entryPoint":"websecure","classic":3,"pq":9}]}`)
	}
	return h, tr
}

type pqAnswer struct {
	State, Seen, File, Result, Code, Message, Yaml string
	Offer                                          bool
	Reasons                                        []struct{ Code, Text string }
	Files, Kept, Left                              []string
	Covered, Apart, Passthrough                    readiness.Names
	Own                                            struct {
		State, Why, Label string
		Routes, Hosts     []string
		LocksOut          bool
		SignIn            string
	}
	Changes []struct {
		File  string
		Lines []struct{ Kind, Text string }
	}
	Link   map[string]any
	Errors []struct{ Router, Error string }
	Taken  string
}

func (h *entityGate) pq(method, query string, body map[string]any) (int, pqAnswer, string) {
	h.t.Helper()
	w := h.call(method, "/api/post-quantum-only"+query, body)
	var out pqAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		h.t.Fatalf("%d %s", w.Code, w.Body)
	}
	return w.Code, out, w.Body.String()
}

func (h *entityGate) switchOn(more ...any) (int, pqAnswer, string) {
	h.t.Helper()
	_, seen, raw := h.pq("GET", "", nil)
	if !seen.Offer || seen.State != "off" {
		h.t.Fatalf("not offered: %s", raw)
	}
	return h.pq("POST", "", with(map[string]any{"on": true, "seen": seen.Seen, "accept": seen.Result}, more...))
}

func diffOf(p pqAnswer) string {
	var b strings.Builder
	for _, c := range p.Changes {
		b.WriteString(c.File + "\n")
		for _, l := range c.Lines {
			b.WriteString(l.Kind + l.Text + "\n")
		}
	}
	return b.String()
}

func TestStrictSwitchOnAndBack(t *testing.T) {
	h, _ := pqGate(t, pqFileA, pqFileB)
	before := h.files()
	code, seen, raw := h.pq("GET", "", nil)
	if code != 200 || !seen.Offer || seen.State != "off" || seen.File != "b.yml" || h.files() != before {
		t.Fatalf("%d %s", code, raw)
	}
	if strings.Join(seen.Covered.List, " ") != "app@docker db@file" || strings.Join(seen.Apart.List, " ") != "mtls@file tm@file" || strings.Join(seen.Passthrough.List, " ") != "vault@file" || seen.Own.State != "keep" || seen.Own.Routes[0] != "tm@file" {
		t.Errorf("reach: %s", raw)
	}
	diff := diffOf(seen)
	for _, line := range []string{"+      minVersion: VersionTLS13", "-      minVersion: VersionTLS12", "+        - X25519MLKEM768", "+    tm-compatible:", "+      sniStrict: true"} {
		if !strings.Contains(diff, line+"\n") {
			t.Errorf("the change does not show %q:\n%s", line, diff)
		}
	}
	if strings.Contains(diff, "RequireAnyClientCert") {
		t.Errorf("the change shows lines it does not touch:\n%s", diff)
	}
	code, done, raw := h.pq("POST", "", map[string]any{"on": true, "seen": seen.Seen, "accept": "not_ready"})
	if code != 200 || done.State != "on" || done.Kept[0] != "tm" {
		t.Fatalf("%d %s", code, raw)
	}
	now := h.files()
	for _, kept := range []string{"# careful", "sniStrict: true  # keep", "TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256", "VerifyClientCertIfGiven", "alpnProtocols: [h2]", "minVersion: VersionTLS13", "- X25519MLKEM768", "- MLKEM1024"} {
		if !strings.Contains(now[1], kept) {
			t.Errorf("%q is gone:\n%s", kept, now[1])
		}
	}
	for _, kept := range []string{"# mine", "certResolver: le", "options: tm-compatible", "# me", "minVersion: VersionTLS12", "VerifyClientCertIfGiven", "options: clients"} {
		if !strings.Contains(now[0], kept) {
			t.Errorf("%q is missing:\n%s", kept, now[0])
		}
	}
	if !strings.Contains(h.manager(), "post-quantum-only") {
		t.Errorf("not remembered: %s", h.manager())
	}
	if _, on, raw := h.pq("GET", "", nil); on.State != "on" || !on.Offer || !strings.Contains(diffOf(on), "-      minVersion: VersionTLS13") {
		t.Errorf("the way back is not shown: %s", raw)
	}
	os.WriteFile(h.b, []byte(strings.Replace(now[1], "# careful", "# careful, edited later", 1)+"    later: {minVersion: VersionTLS12}\n"), 0o644)
	if code, back, raw := h.pq("POST", "", map[string]any{"on": false}); code != 200 || back.State != "off" || len(back.Left) != 0 {
		t.Fatalf("%d %s", code, raw)
	}
	after := h.files()
	if squeezed(after[0]) != squeezed(before[0]) {
		t.Errorf("the file of the route is not as before:\n%s", after[0])
	}
	if !strings.Contains(after[1], "edited later") || !strings.Contains(after[1], "later: {minVersion: VersionTLS12}") || strings.Contains(after[1], "curvePreferences") || !strings.Contains(after[1], "minVersion: VersionTLS12\n") {
		t.Errorf("%s", after[1])
	}
	if strings.Contains(h.manager(), "post-quantum-only") {
		t.Error("the record stays")
	}
}

func TestStrictSwitchWithoutADefaultProfile(t *testing.T) {
	h, _ := pqGate(t, "http:\n  routers:\n    tm: {rule: a, service: s, tls: {}}\n", "http: {}\n")
	before := h.files()
	_, seen, raw := h.pq("GET", "?file=b.yml", nil)
	if !seen.Offer || seen.File != "b.yml" || len(seen.Files) != 2 {
		t.Fatalf("%s", raw)
	}
	if code, _, raw := h.pq("POST", "", map[string]any{"on": true, "file": "b.yml", "seen": seen.Seen, "accept": seen.Result}); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	now := h.files()
	if !strings.Contains(now[1], "default:") || !strings.Contains(now[0], "tm-compatible:") || !strings.Contains(now[0], "minVersion: VersionTLS12") || strings.Contains(now[1], "tm-compatible") {
		t.Fatalf("%s\n%s", now[0], now[1])
	}
	if code, _, raw := h.pq("POST", "", map[string]any{"on": false}); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if after := h.files(); after != before {
		t.Errorf("not as before:\n%s\n%s", after[0], after[1])
	}
}

func TestStrictSwitchNeedsEveryConfirmation(t *testing.T) {
	h, _ := pqGate(t, pqFileA, pqFileB)
	before := h.files()
	_, seen, _ := h.pq("GET", "", nil)
	_, open, _ := h.pq("GET", "?keep=0", nil)
	if !open.Own.LocksOut || seen.Own.LocksOut || open.Seen == seen.Seen {
		t.Errorf("without the tick: %+v", open.Own)
	}
	for want, body := range map[string]map[string]any{
		"not_seen":      {"on": true, "accept": "not_ready"},
		"needs_accept":  {"on": true, "seen": seen.Seen},
		"changed_since": {"on": true, "seen": "0123", "accept": "not_ready"},
		"needs_lockout": {"on": true, "seen": open.Seen, "accept": "not_ready", "keep": false},
	} {
		if code, got, raw := h.pq("POST", "", body); code != 409 || got.Code != want || got.Message == "" {
			t.Errorf("%s: %d %s", want, code, raw)
		}
	}
	if code, _, raw := h.pq("POST", "", map[string]any{"on": true, "accept": "ready", "seen": seen.Seen}); code != 409 {
		t.Errorf("another verdict: %d %s", code, raw)
	}
	for _, body := range []map[string]any{{}, {"on": "yes"}, {"on": 1}, {"on": true, "server": []any{"a"}}, {"on": true, "file": 1}} {
		if w := h.call("POST", "/api/post-quantum-only", body); w.Code != 400 {
			t.Errorf("%v: %d %s", body, w.Code, w.Body)
		}
	}
	if h.files() != before || strings.Contains(h.manager(), "post-quantum-only") {
		t.Error("a refused call wrote something")
	}
	if code, done, raw := h.pq("POST", "", map[string]any{"on": true, "seen": open.Seen, "accept": "not_ready", "keep": false, "lockout": true}); code != 200 || len(done.Kept) != 0 || strings.Contains(h.files()[0], "tm-compatible") {
		t.Errorf("%d %s", code, raw)
	}
}

func TestStrictSwitchIsNotOffered(t *testing.T) {
	const none = "http: {}\n"
	for name, tc := range map[string]struct {
		a, b, code string
		change     func(h *entityGate, tr *pqTraefik)
	}{
		"unknown version":       {pqFileA, pqFileB, "version", func(_ *entityGate, tr *pqTraefik) { tr.version = "dev" }},
		"old Traefik":           {pqFileA, pqFileB, "traefik_old", func(_ *entityGate, tr *pqTraefik) { tr.version = "3.4.5" }},
		"no file provider":      {pqFileA, pqFileB, "no_file_provider", func(_ *entityGate, tr *pqTraefik) { tr.providers = []string{"Docker"} }},
		"no list of providers":  {pqFileA, pqFileB, "providers", func(_ *entityGate, tr *pqTraefik) { tr.providers = nil }},
		"another provider":      {pqFileA, none, "other_provider", func(_ *entityGate, tr *pqTraefik) { tr.providers = []string{"File", "Redis"} }},
		"default in two files":  {pqFileA + "    default: {}\n", pqFileB, "two_files", nil},
		"a broken file":         {pqFileA, pqFileB + "  x: [", "unreadable", nil},
		"a list instead of map": {pqFileA, "- a\n", "unreadable", nil},
		"default is text":       {pqFileA, "tls: {options: {default: strict}}\n", "not_safe", nil},
		"default is an anchor":  {pqFileA, "tls:\n  options:\n    default: &o {minVersion: VersionTLS12}\n    other: *o\n", "raw_anchor_used", nil},
		"default is a template": {pqFileA, "tls:\n  options:\n    default: {minVersion: '{{ env \"V\" }}'}\n", "not_safe", nil},
		"maximum too low":       {pqFileA, "tls: {options: {default: {maxVersion: VersionTLS12}}}\n", "", nil},
		"profile name is taken": {pqFileA, "tls: {options: {tm-compatible: {minVersion: VersionTLS12}}}\n", "own_route", nil},
		"read-only": {pqFileA, pqFileB, "raw_read_only", func(h *entityGate, _ *pqTraefik) {
			dir := h.dir + "/locked"
			os.Mkdir(dir, 0o755)
			os.Rename(h.b, dir+"/b.yml")
			h.b = dir + "/b.yml"
			h.env["CONFIG_PATHS"] = h.cfg + "," + h.b
			os.Chmod(h.b, 0o444)
			os.Chmod(dir, 0o555)
			h.t.Cleanup(func() { os.Chmod(dir, 0o755) })
		}},
	} {
		h, tr := pqGate(t, tc.a, tc.b)
		if tc.change != nil {
			tc.change(h, tr)
		}
		before := h.files()
		code, seen, raw := h.pq("GET", "", nil)
		if code != 200 || seen.Offer || len(seen.Reasons) == 0 || seen.Reasons[0].Code != tc.code || seen.Reasons[0].Text == "" || !strings.Contains(seen.Yaml, "minVersion: VersionTLS13") && tc.code != "version" && tc.code != "traefik_old" {
			t.Errorf("%s: %d %s", name, code, raw)
		}
		if code, _, raw := h.pq("POST", "", map[string]any{"on": true, "seen": seen.Seen, "accept": seen.Result, "lockout": true}); code < 400 || h.files() != before {
			t.Errorf("%s: saved anyway: %d %s", name, code, raw)
		}
	}
}

func TestStrictSwitchLeavesAnchorsOfOthersAlone(t *testing.T) {
	h, _ := pqGate(t, "http:\n  routers:\n    tm: {rule: a, service: s, tls: {}}\n", "x-base: &b {sniStrict: true}\ntls:\n  options:\n    other:\n      <<: *b\n    default:\n      <<: *b\n      cipherSuites: [TLS_AES_128_GCM_SHA256]\n")
	if code, _, raw := h.switchOn(); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if now := h.files()[1]; strings.Count(now, "<<: *b") != 2 || !strings.Contains(now, "x-base: &b {sniStrict: true}") {
		t.Errorf("%s", now)
	}
}

func TestStrictSwitchOnAnAliasLeavesTheOtherProfile(t *testing.T) {
	h, _ := pqGate(t, pqFileA, "tls:\n  options:\n    other: &o {minVersion: VersionTLS12}\n    default: *o\n")
	if code, _, raw := h.switchOn(); code != 200 || !strings.Contains(h.files()[1], "other: &o {minVersion: VersionTLS12}") || !strings.Contains(h.files()[1], "minVersion: VersionTLS13") {
		t.Fatalf("%d %s\n%s", code, raw, h.files()[1])
	}
	if code, _, raw := h.pq("POST", "", map[string]any{"on": false}); code != 200 || strings.Contains(h.files()[1], "VersionTLS13") || strings.Count(h.files()[1], "VersionTLS12") != 2 {
		t.Errorf("%d %s\n%s", code, raw, h.files()[1])
	}
}

func TestBackAsksWhenSomebodyChangedTheProfile(t *testing.T) {
	h, _ := pqGate(t, pqFileA, pqFileB)
	if code, _, raw := h.switchOn(); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	os.WriteFile(h.b, []byte(strings.Replace(h.files()[1], "        - MLKEM1024\n", "", 1)), 0o644)
	changed := h.files()
	_, seen, raw := h.pq("GET", "", nil)
	if seen.State != "changed" || len(seen.Changes) == 0 {
		t.Fatalf("%s", raw)
	}
	if code, got, raw := h.pq("POST", "", map[string]any{"on": false}); code != 409 || got.Code != "needs_confirm" || h.files() != changed {
		t.Errorf("%d %s", code, raw)
	}
	if code, _, raw := h.pq("POST", "", map[string]any{"on": false, "force": true}); code != 200 || strings.Contains(h.files()[1], "curvePreferences") || !strings.Contains(h.files()[1], "sniStrict") {
		t.Errorf("%d %s\n%s", code, raw, h.files()[1])
	}

	h, _ = pqGate(t, pqFileA, "tls: {options: {default: {minVersion: VersionTLS13, curvePreferences: [X25519MLKEM768], sniStrict: true}}}\n")
	_, seen, _ = h.pq("GET", "", nil)
	if code, _, _ := h.pq("POST", "", map[string]any{"on": false}); seen.State != "by_hand" || code != 409 {
		t.Errorf("a profile somebody else made: %+v %d", seen, code)
	}
	if code, _, raw := h.pq("POST", "", map[string]any{"on": false, "force": true}); code != 200 || !strings.Contains(h.files()[1], "minVersion: VersionTLS13") || strings.Contains(h.files()[1], "curvePreferences") {
		t.Errorf("%d %s\n%s", code, raw, h.files()[1])
	}
}

func TestBackKeepsWhatOthersUseNow(t *testing.T) {
	h, _ := pqGate(t, pqFileA, pqFileB)
	h.switchOn()
	os.WriteFile(h.cfg, []byte(strings.Replace(h.files()[0], "options: clients}", "options: tm-compatible}", 1)), 0o644)
	if code, back, raw := h.pq("POST", "", map[string]any{"on": false}); code != 200 || len(back.Left) != 1 || !strings.Contains(h.files()[0], "tm-compatible:") {
		t.Errorf("%d %s\n%s", code, raw, h.files()[0])
	}
	h, _ = pqGate(t, pqFileA, pqFileB)
	h.switchOn()
	os.WriteFile(h.b, []byte("http: {}\n"), 0o644)
	if code, _, raw := h.pq("POST", "", map[string]any{"on": false}); code != 200 || strings.Contains(h.files()[0], "tm-compatible") || strings.Contains(h.manager(), "post-quantum-only") {
		t.Errorf("default is gone already: %d %s\n%s", code, raw, h.files()[0])
	}
}

func squeezed(s string) string { return strings.Join(strings.Fields(s), " ") }

func TestASignInBehindTheSameTraefikIsSaid(t *testing.T) {
	for address, want := range map[string]string{"https://app.test/realm": "app.test", "https://else.test": "", "https://m.test": "", "": ""} {
		h, _ := pqGate(t, pqFileA, pqFileB)
		raw, _ := os.ReadFile(h.settings)
		os.WriteFile(h.settings, append(raw, []byte("oidc_enabled: true\noidc_provider_url: '"+address+"'\n")...), 0o600)
		if _, seen, raw := h.pq("GET", "", nil); seen.Own.SignIn != want {
			t.Errorf("%s: %q %s", address, seen.Own.SignIn, raw)
		}
	}
}
