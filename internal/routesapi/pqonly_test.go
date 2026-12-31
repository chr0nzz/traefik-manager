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
	services  []any
	address   string
	points    string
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
	if path == "/api/http/services" {
		out = tr.services
	}
	if path == "/api/entrypoints" && tr.points != "" {
		w.Write([]byte(tr.points))
		return
	}
	if path == "/api/entrypoints" && tr.address != "" {
		out = []any{map[string]any{"name": "websecure", "address": tr.address}}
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

type pqStepShown struct {
	Offer, Unsure bool
	Seen, File    string
	Reasons       []struct{ Code, Text string }
	Left          []string
	Changes       []struct {
		File  string
		Lines []struct{ Kind, Text string }
	}
}

type pqOwnShown struct {
	State, Why, Label     string
	Routes, Hosts, Points []string
}

type pqAnswer struct {
	State, File, Folder, Result, Code, Message, Yaml, Did, SignIn string
	Undone, Here                                                  bool
	Idle                                                          int
	Files, Kept, Left, Silent                                     []string
	Covered, Apart, Passthrough                                   readiness.Names
	Own                                                           pqOwnShown
	Also                                                          []pqOwnShown
	Keep, On, Off, Unkeep                                         pqStepShown
	Link                                                          map[string]any
	Way                                                           []wayTest
	Mark, Browser, Reason                                         string
}

func (h *entityGate) pq(method, query string, body map[string]any) (int, pqAnswer, string) {
	h.t.Helper()
	w := h.call(method, "/api/post-quantum-only"+query, body)
	var out pqAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil && w.Code == 200 {
		h.t.Fatalf("%d %s", w.Code, w.Body)
	}
	return w.Code, out, w.Body.String()
}

func (h *entityGate) do4(do string, more ...any) (int, pqAnswer, string) {
	h.t.Helper()
	server := ""
	for i := 0; i+1 < len(more); i += 2 {
		if more[i] == "server" {
			server = more[i+1].(string)
		}
	}
	_, seen, raw := h.pq("GET", "?server="+server, nil)
	step := map[string]pqStepShown{"keep": seen.Keep, "on": seen.On, "off": seen.Off, "unkeep": seen.Unkeep}[do]
	if !step.Offer {
		h.t.Fatalf("%s is not offered: %s", do, raw)
	}
	return h.pq("POST", "", with(map[string]any{"do": do, "seen": step.Seen, "accept": seen.Result, "lockout": true}, more...))
}

func diffOf(p pqStepShown) string {
	var b strings.Builder
	for _, c := range p.Changes {
		b.WriteString(c.File + "\n")
		for _, l := range c.Lines {
			b.WriteString(l.Kind + l.Text + "\n")
		}
	}
	return b.String()
}

func (h *entityGate) must(do string, more ...any) {
	h.t.Helper()
	if code, _, raw := h.do4(do, more...); code != 200 {
		h.t.Fatalf("%s: %d %s", do, code, raw)
	}
}

func (tr *pqTraefik) kept() {
	for _, item := range tr.routers["http"] {
		if m := item.(map[string]any); m["name"] == "tm@file" {
			m["tls"] = map[string]any{"options": "tm-compatible@file"}
		}
	}
}

func TestFourStepsOnTheHost(t *testing.T) {
	h, tr := pqGate(t, pqFileA, pqFileB)
	before := h.files()
	code, seen, raw := h.pq("GET", "", nil)
	if code != 200 || !seen.Keep.Offer || !seen.On.Offer || seen.Off.Offer || seen.Unkeep.Offer || seen.State != "off" || seen.File != "b.yml" || seen.Folder != h.dir || h.files() != before || seen.Idle != 180 {
		t.Fatalf("%d %s", code, raw)
	}
	if strings.Join(seen.Covered.List, " ") != "app@docker db@file tm@file" || strings.Join(seen.Apart.List, " ") != "mtls@file" || strings.Join(seen.Passthrough.List, " ") != "vault@file" || seen.Own.State != "keep" || seen.Own.Routes[0] != "tm@file" {
		t.Errorf("reach: %s", raw)
	}
	keep, on := diffOf(seen.Keep), diffOf(seen.On)
	if !strings.Contains(keep, "+    tm-compatible:\n") || strings.Contains(keep, "VersionTLS13") || strings.Contains(on, "tm-compatible") || !strings.Contains(on, "+      minVersion: VersionTLS13\n") || strings.Contains(keep+on, "RequireAnyClientCert") {
		t.Errorf("the steps are mixed:\n%s\n%s", keep, on)
	}
	h.must("keep")
	tr.kept()
	first := h.files()
	if first[1] != before[1] || !strings.Contains(first[0], "options: tm-compatible") || !strings.Contains(first[0], "VerifyClientCertIfGiven") || strings.Contains(first[0], "VersionTLS13") {
		t.Fatalf("step 1: %s\n%s", first[0], first[1])
	}
	h.must("on")
	if now := h.files(); now[0] != first[0] || !strings.Contains(now[1], "VersionTLS13") || !strings.Contains(now[1], "sniStrict: true  # keep") || !strings.Contains(now[1], "alpnProtocols: [h2]") {
		t.Fatalf("step 2 touches the routes or loses something:\n%s\n%s", now[0], now[1])
	}
	if _, on, raw := h.pq("GET", "", nil); on.State != "on" || !on.Off.Offer || on.On.Offer || strings.Contains(diffOf(on.Off), "tm-compatible") {
		t.Errorf("%s", raw)
	}
	os.WriteFile(h.b, []byte(strings.Replace(h.files()[1], "# careful", "# careful, edited later", 1)), 0o644)
	if code, back, raw := h.pq("POST", "", map[string]any{"do": "off"}); code != 200 || back.Did != "off" {
		t.Fatalf("%d %s", code, raw)
	}
	if now := h.files(); now[0] != first[0] || !strings.Contains(now[1], "edited later") || strings.Contains(now[1], "curvePreferences") || !strings.Contains(h.manager(), "post-quantum-only") {
		t.Errorf("back: %s\n%s", now[0], now[1])
	}
	h.must("unkeep")
	if now := h.files(); squeezed(now[0]) != squeezed(before[0]) || strings.Contains(h.manager(), "post-quantum-only") {
		t.Errorf("clean-up: %s", now[0])
	}
}

func TestEveryConfirmationIsNeeded(t *testing.T) {
	h, tr := pqGate(t, pqFileA, pqFileB)
	before := h.files()
	_, seen, _ := h.pq("GET", "", nil)
	for want, body := range map[string]map[string]any{
		"not_seen":      {"do": "on", "accept": "not_ready"},
		"needs_accept":  {"do": "on", "seen": seen.On.Seen},
		"changed_since": {"do": "on", "seen": "0123", "accept": "not_ready", "lockout": true},
		"needs_lockout": {"do": "on", "seen": seen.On.Seen, "accept": "not_ready"},
	} {
		if code, got, raw := h.pq("POST", "", body); code != 409 || got.Code != want || got.Message == "" {
			t.Errorf("%s: %d %s", want, code, raw)
		}
	}
	for _, body := range []map[string]any{{}, {"do": "strict"}, {"do": true}, {"on": true}, {"do": "on", "server": []any{"a"}}, {"do": "keep", "file": 1}} {
		if w := h.call("POST", "/api/post-quantum-only", body); w.Code != 400 {
			t.Errorf("%v: %d %s", body, w.Code, w.Body)
		}
	}
	if h.files() != before || strings.Contains(h.manager(), "post-quantum-only") {
		t.Error("a refused call wrote something")
	}
	h.must("keep")
	tr.kept()
	_, seen, _ = h.pq("GET", "", nil)
	if code, got, raw := h.pq("POST", "", map[string]any{"do": "on", "seen": seen.On.Seen, "accept": "not_ready"}); code != 409 || got.Code != "needs_lockout" {
		t.Errorf("a way nobody could test needs the confirmation: %d %s", code, raw)
	}
}

func TestStrictSwitchIsNotOffered(t *testing.T) {
	const none = "http: {}\n"
	for name, tc := range map[string]struct {
		a, b, code string
		change     func(h *entityGate, tr *pqTraefik)
	}{
		"unknown version":      {pqFileA, pqFileB, "version", func(_ *entityGate, tr *pqTraefik) { tr.version = "dev" }},
		"old Traefik":          {pqFileA, pqFileB, "traefik_old", func(_ *entityGate, tr *pqTraefik) { tr.version = "3.4.5" }},
		"no file provider":     {pqFileA, pqFileB, "no_file_provider", func(_ *entityGate, tr *pqTraefik) { tr.providers = []string{"Docker"} }},
		"no list of providers": {pqFileA, pqFileB, "providers", func(_ *entityGate, tr *pqTraefik) { tr.providers = nil }},
		"another provider":     {pqFileA, none, "other_provider", func(_ *entityGate, tr *pqTraefik) { tr.providers = []string{"File", "Redis"} }},
		"default there too": {pqFileA, pqFileB, "other_provider", func(_ *entityGate, tr *pqTraefik) {
			tr.providers = []string{"File", "Redis"}
			tr.routers["http"][0].(map[string]any)["error"] = []any{"building router handler: unknown TLS options: default"}
		}},
		"default in two files":  {pqFileA + "    default: {}\n", pqFileB, "two_files", nil},
		"a broken file":         {pqFileA, pqFileB + "  x: [", "unreadable", nil},
		"a list instead of map": {pqFileA, "- a\n", "unreadable", nil},
		"default is text":       {pqFileA, "tls: {options: {default: strict}}\n", "not_safe", nil},
		"two cases of a key":    {pqFileA, "tls: {options: {default: {minversion: a, minVersion: b}}}\n", "not_safe", nil},
		"default is an anchor":  {pqFileA, "tls:\n  options:\n    default: &o {minVersion: VersionTLS12}\n    other: *o\n", "raw_anchor_used", nil},
		"default is a template": {pqFileA, "tls:\n  options:\n    default: {minVersion: '{{ env \"V\" }}'}\n", "not_safe", nil},
		"maximum too low":       {pqFileA, "tls: {options: {default: {maxVersion: VersionTLS12}}}\n", "", nil},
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
		if code != 200 || seen.On.Offer || len(seen.On.Reasons) == 0 || seen.On.Reasons[0].Code != tc.code || seen.On.Reasons[0].Text == "" {
			t.Errorf("%s: %d %s", name, code, raw)
		}
		if code, _, raw := h.pq("POST", "", map[string]any{"do": "on", "seen": seen.On.Seen, "accept": seen.Result, "lockout": true}); code < 400 || h.files() != before {
			t.Errorf("%s: saved anyway: %d %s", name, code, raw)
		}
	}
}

func TestStrictSwitchLeavesAnchorsOfOthersAlone(t *testing.T) {
	h, _ := pqGate(t, "http:\n  routers:\n    tm: {rule: a, service: s, tls: {}}\n", "x-base: &b {sniStrict: true}\ntls:\n  options:\n    other:\n      <<: *b\n    default:\n      <<: *b\n      cipherSuites: [TLS_AES_128_GCM_SHA256]\n")
	h.must("on")
	if now := h.files()[1]; strings.Count(now, "<<: *b") != 2 || !strings.Contains(now, "x-base: &b {sniStrict: true}") {
		t.Errorf("%s", now)
	}
}

func TestBackAsksWhenSomebodyChangedTheProfile(t *testing.T) {
	h, _ := pqGate(t, pqFileA, pqFileB)
	h.must("on")
	os.WriteFile(h.b, []byte(strings.Replace(h.files()[1], "        - MLKEM1024\n", "", 1)), 0o644)
	changed := h.files()
	if _, seen, raw := h.pq("GET", "", nil); seen.State != "changed" || !seen.Off.Offer {
		t.Fatalf("%s", raw)
	}
	if code, got, raw := h.pq("POST", "", map[string]any{"do": "off"}); code != 409 || got.Code != "needs_confirm" || h.files() != changed {
		t.Errorf("%d %s", code, raw)
	}
	if code, _, raw := h.pq("POST", "", map[string]any{"do": "off", "force": true}); code != 200 || strings.Contains(h.files()[1], "curvePreferences") || !strings.Contains(h.files()[1], "sniStrict") {
		t.Errorf("%d %s\n%s", code, raw, h.files()[1])
	}
	h, _ = pqGate(t, pqFileA, "tls: {options: {default: {minVersion: VersionTLS13, curvePreferences: [X25519MLKEM768], sniStrict: true}}}\n")
	if _, seen, _ := h.pq("GET", "", nil); seen.State != "by_hand" {
		t.Errorf("%+v", seen)
	}
	if code, _, raw := h.pq("POST", "", map[string]any{"do": "off", "force": true}); code != 200 || strings.Contains(h.files()[1], "VersionTLS13") || !strings.Contains(h.files()[1], "sniStrict") {
		t.Errorf("%d %s\n%s", code, raw, h.files()[1])
	}
}

func TestTakenBackByHand(t *testing.T) {
	h, _ := pqGate(t, pqFileA, pqFileB)
	h.must("on")
	os.WriteFile(h.b, []byte(pqFileB), 0o644)
	_, seen, raw := h.pq("GET", "", nil)
	if !seen.Undone || seen.State != "off" || !seen.Off.Offer || !seen.On.Offer {
		t.Fatalf("%s", raw)
	}
	if code, _, raw := h.pq("POST", "", map[string]any{"do": "off"}); code != 200 || h.files()[1] != pqFileB || strings.Contains(h.manager(), "post-quantum-only") {
		t.Errorf("%d %s", code, raw)
	}
}

func TestASignInBehindTheSameTraefikIsSaid(t *testing.T) {
	for address, want := range map[string]string{"https://app.test/realm": "app.test", "https://else.test": "", "https://m.test": "", "": ""} {
		h, _ := pqGate(t, pqFileA, pqFileB)
		raw, _ := os.ReadFile(h.settings)
		os.WriteFile(h.settings, append(raw, []byte("oidc_enabled: true\noidc_provider_url: '"+address+"'\n")...), 0o600)
		if _, seen, raw := h.pq("GET", "", nil); seen.SignIn != want {
			t.Errorf("%s: %q %s", address, seen.SignIn, raw)
		}
	}
}

func squeezed(s string) string { return strings.Join(strings.Fields(s), " ") }

func TestOldAndOddNotesCanBeUndone(t *testing.T) {
	const strict = "tls: {options: {default: {minVersion: VersionTLS13, curvePreferences: [X25519MLKEM768], sniStrict: true}}}\n"
	for note, want := range map[string]string{
		`{kind: post-quantum-only, file: b.yml, made: false, names: [X25519MLKEM768], minVersion: "", curvePreferences: [X25519, CurveP256], keep: [], keepPrint: ""}`: "X25519, CurveP256",
		`{kind: post-quantum-only, strict: true, file: b.yml, made: false, names: [X25519MLKEM768], minVersion: VersionTLS12, curvePreferences: [Brainpool, X25519]}`:  "[X25519]",
	} {
		h, _ := pqGate(t, pqFileA, strict)
		raw, _ := os.ReadFile(h.settings)
		os.WriteFile(h.settings, append(raw, []byte("managed_middlewares: {\"pq::default\": "+note+"}\n")...), 0o600)
		if _, seen, raw := h.pq("GET", "", nil); seen.State != "on" {
			t.Errorf("%s", raw)
		}
		if code, _, raw := h.pq("POST", "", map[string]any{"do": "off"}); code != 200 || !strings.Contains(h.files()[1], want) || strings.Contains(h.files()[1], "Brainpool") || strings.Contains(h.manager(), "post-quantum-only") {
			t.Errorf("%d %s\n%s", code, raw, h.files()[1])
		}
	}
}
