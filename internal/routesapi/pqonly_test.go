package routesapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
)

type pqTraefik struct {
	version     string
	providers   []string
	routers     map[string][]any
	services    []any
	middlewares []any
	address     string
	points      string
	srv         *httptest.Server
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
	if path == "/api/http/middlewares" {
		out = tr.middlewares
	}
	if path == "/api/services" || path == "/api/middlewares" {
		out = map[string]any{"http": map[string][]any{"/api/services": tr.services, "/api/middlewares": tr.middlewares}[path]}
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

type pqAnswer struct {
	State, Went, File, Folder, Seen, Code, Message, Mark, Browser string
	Idle                                                          int
	Left, Strict                                                  int
	More, Wait, Late, Offer, Next, On, Tick, Prove, Here          bool
	Reopened, Reopens, Moved                                      bool
	Opens, Closes, Merged                                         []string
	Profile, Instead                                              string
	Undo, Defined                                                 bool
	Open                                                          any
	Rows                                                          []pqRow
	Tm                                                            struct {
		State, Why, Label, No string
		Routes, Hosts         []string
		Strict, Can           bool
	}
	Reasons []struct{ Code, Text string }
	Changes []struct {
		File  string
		Lines []struct{ Kind, Text string }
	}
	Counted struct {
		Known, Filling, Names bool
		Reason                string
		Bots, Classic         int
	}
	Failed []pqFailed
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

func (h *entityGate) step(do string, open []any, more ...any) (int, pqAnswer, string) {
	h.t.Helper()
	return h.pq("POST", "", with(map[string]any{"do": do, "open": open}, more...))
}

func (h *entityGate) must(do string, open []any, more ...any) pqAnswer {
	h.t.Helper()
	body := append([]any{}, more...)
	if do == "prepare" || do == "on" {
		_, look, raw := h.step("look", open, more...)
		if look.Seen == "" {
			h.t.Fatalf("look for %s: %s", do, raw)
		}
		body = append(body, "seen", look.Seen)
	}
	code, got, raw := h.step(do, open, body...)
	if code != 200 {
		h.t.Fatalf("%s: %d %s", do, code, raw)
	}
	return got
}

func (a pqAnswer) row(id string) pqRow {
	for _, r := range a.Rows {
		if r.ID == id {
			return r
		}
	}
	return pqRow{}
}

func (tr *pqTraefik) profile(name, profile string) {
	for _, item := range tr.routers["http"] {
		if m := item.(map[string]any); m["name"] == name {
			m["tls"] = map[string]any{"options": profile}
		}
	}
}

func (tr *pqTraefik) kept() { tr.profile("tm@file", "compatible@file") }

const pqHomeFile = `# mine
http:
  routers:
    tm: {rule: "Host(` + "`tm.test`" + `)", entryPoints: [websecure], service: s, tls: {certResolver: le}}  # me
    zebra: {rule: "Host(` + "`zebra.test`" + `)", entryPoints: [websecure], service: z, tls: {}}
    lax: {rule: "Host(` + "`lax.test`" + `)", entryPoints: [websecure], service: z, tls: {options: mine}}
    vault: {rule: "Host(` + "`vault.test`" + `)", entryPoints: [websecure], service: z, tls: {options: hard}}
    odd: {rule: "Host(` + "`odd.test`" + `)", entryPoints: [websecure], service: z, tls: {options: certs}}
tls:
  options:
    mine: {minVersion: VersionTLS12}
    hard: {curvePreferences: [X25519MLKEM768]}
    certs: {clientAuth: {clientAuthType: RequireAnyClientCert}}
`

func homeGate(t *testing.T) (*entityGate, *pqTraefik) {
	h, tr := pqGate(t, pqHomeFile, "http: {}\n")
	now := time.Now()
	h.api.Now = func() time.Time { return now }
	tr.routers = map[string][]any{"http": {liveRouter("tm@file", "Host(`tm.test`)", ""), liveRouter("zebra@file", "Host(`zebra.test`)", ""), liveRouter("lax@file", "Host(`lax.test`)", "mine@file"),
		liveRouter("vault@file", "Host(`vault.test`)", "hard@file"), liveRouter("odd@file", "Host(`odd.test`)", "certs@file"), liveRouter("box@docker", "Host(`box.test`)", "")}}
	tr.address = ":" + strings.Split(tlsServer(t, nil, func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "tm.test" {
			thisTM(w, r)
		}
	}), ":")[1]
	return h, tr
}

func TestTheCardAndEveryStep(t *testing.T) {
	h, tr := homeGate(t)
	before := h.files()
	code, card, raw := h.pq("GET", "", nil)
	if code != 200 || card.State != "off" || !card.Offer || card.Left != 0 || h.files() != before || card.Tm.State != "keep" || len(card.Rows) != 5 {
		t.Fatalf("%d %s", code, raw)
	}
	for id, want := range map[string]string{"zebra@file": "default true", "lax@file": "open true", "vault@file": "strict false", "odd@file": "open false", "box@docker": "default false"} {
		r := card.row(id)
		if got := r.State + " " + strconv.FormatBool(r.Can); got != want || r.Can == (r.Why != "") {
			t.Errorf("%s: %s, %+v", id, got, r)
		}
	}
	if r := card.row("box@docker"); card.Defined || r.Label != "traefik.http.routers.box.tls.options=compatible@file" {
		t.Errorf("%+v", r)
	}
	open := []any{"zebra@file", "lax@file"}
	code, look, raw := h.step("look", open)
	if code != 200 || look.Strict != 2 || len(look.Open.([]any)) != 3 || !look.Next || look.Tick || look.File != "dynamic.yml" || look.Folder != h.dir || !strings.Contains(raw, "VersionTLS13") || h.files() != before {
		t.Fatalf("%d %s", code, raw)
	}
	if code, got, raw := h.step("on", open, "seen", look.Seen); code != 409 || got.Code != "test_failed" && got.Code != "changed_since" || h.files() != before {
		t.Errorf("strict before the sites are ready: %d %s", code, raw)
	}
	if got := h.must("prepare", open); !got.Next {
		t.Errorf("%+v", got)
	}
	prepared := h.files()
	if strings.Count(prepared[0], "options: compatible") != 2 || strings.Contains(prepared[0], "VersionTLS13") || !strings.Contains(prepared[0], "options: mine") {
		t.Fatalf("%s", prepared[0])
	}
	tr.kept()
	tr.profile("zebra@file", "compatible@file")
	if _, card, raw = h.pq("GET", "", nil); !card.Wait || card.State != "off" || card.row("zebra@file").State != "open" {
		t.Errorf("the card offers to go on: %s", raw)
	}
	if code, _, raw := h.step("on", open, "seen", look.Seen); code != 200 {
		t.Fatalf("what was shown is what is written: %d %s", code, raw)
	}
	_, card, raw = h.pq("GET", "", nil)
	if card.State != "on" || card.Left < 55 || card.Left > 60 || card.More || card.Wait || card.Strict != 2 || int(card.Open.(float64)) != 3 {
		t.Fatalf("%s", raw)
	}
	if code, got, raw := h.step("look", open); code != 409 || got.Code != "waiting" {
		t.Errorf("a second browser: %d %s", code, raw)
	}
	h.must("more", nil)
	if _, card, _ = h.pq("GET", "", nil); card.Left < 290 || !card.More {
		t.Errorf("%+v", card)
	}
	h.must("confirm", nil)
	strict := h.files()
	if _, card, raw = h.pq("GET", "", nil); card.Left != 0 || card.State != "on" {
		t.Errorf("%s", raw)
	}
	if code, got, raw := h.step("confirm", nil); code != 409 || got.Code != "too_late" {
		t.Errorf("%d %s", code, raw)
	}
	if got := h.must("on", []any{"zebra@file"}); !got.Next || strings.Contains(h.files()[0], "options: mine") {
		t.Errorf("a site was taken out: %s", h.files()[0])
	}
	tr.profile("lax@file", "")
	h.must("back", nil)
	if squeezed(h.files()[0]) != squeezed(strict[0]) {
		t.Errorf("and came back:\n%s", h.files()[0])
	}
	h.must("off", nil)
	if strings.Contains(h.files()[0], "VersionTLS13") || strings.Count(h.files()[0], "options: compatible") != 2 {
		t.Errorf("%s", h.files()[0])
	}
	h.must("unkeep", nil)
	if squeezed(h.files()[0]) != squeezed(before[0]) || strings.Contains(h.manager(), "post-quantum-only") {
		t.Errorf("%s\n%s", h.files()[0], h.manager())
	}
}

func TestASiteThatFailsIsNamedBefore(t *testing.T) {
	h, tr := homeGate(t)
	answer := 421
	tr.address = ":" + strings.Split(tlsServer(t, nil, func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "tm.test" {
			thisTM(w, r)
			return
		}
		w.WriteHeader(answer)
	}), ":")[1]
	h.must("prepare", []any{"zebra@file"})
	tr.kept()
	tr.profile("zebra@file", "compatible@file")
	_, look, _ := h.step("look", []any{"zebra@file"})
	before := h.files()
	code, got, raw := h.step("on", []any{"zebra@file"}, "seen", look.Seen)
	if code != 409 || got.Code != "test_failed" || len(got.Failed) != 2 || got.Failed[1].Name != "zebra" || got.Failed[1].Result != "misdirected" || h.files() != before {
		t.Fatalf("%d %s", code, raw)
	}
	for _, status := range []int{401, 302, 404, 502} {
		answer = status
		if failed := len(got.Failed); failed > 0 {
			code, got, raw = h.step("on", []any{"zebra@file"}, "seen", look.Seen)
		}
		if code != 200 {
			t.Errorf("%d has passed: %d %s", status, code, raw)
		}
		h.must("back", nil)
		got.Failed = []pqFailed{{}}
	}
	answer = 421
	if code, _, raw := h.step("on", []any{"zebra@file"}, "seen", look.Seen, "anyway", true); code != 200 {
		t.Errorf("anyway: %d %s", code, raw)
	}
}

func TestEveryConfirmationIsNeeded(t *testing.T) {
	h, tr := homeGate(t)
	tr.routers["http"][0] = liveRouter("tm@docker", "Host(`tm.test`)", "")
	before := h.files()
	_, card, raw := h.pq("GET", "?hostname=tm.test", nil)
	if card.Tm.State != "blocked" || !card.Prove || !card.Offer || card.Tm.Label == "" {
		t.Fatalf("%s", raw)
	}
	_, look, raw := h.step("look", nil, "hostname", "tm.test")
	if !look.Tick {
		t.Fatalf("%s", raw)
	}
	for want, body := range map[string][]any{"not_seen": {}, "changed_since": {"seen", "0123", "lockout", true}, "needs_lockout": {"seen", look.Seen}} {
		if code, got, raw := h.step("on", nil, append(body, "hostname", "tm.test")...); code != 409 || got.Code != want || got.Message == "" || h.files() != before {
			t.Errorf("%s: %d %s", want, code, raw)
		}
	}
	for _, body := range []map[string]any{{}, {"do": "strict"}, {"do": true}, {"do": "on", "server": []any{"a"}}, {"do": "look", "open": []any{1}}, {"do": "confirm", "mark": 1}} {
		if w := h.call("POST", "/api/post-quantum-only", body); w.Code != 400 {
			t.Errorf("%v: %d %s", body, w.Code, w.Body)
		}
	}
	if code, got, _ := h.step("look", []any{"nobody@file"}); code != 409 || got.Code != "changed_since" {
		t.Errorf("a site that is not there: %d", code)
	}
	if code, _, raw := h.step("on", nil, "seen", look.Seen, "lockout", true, "hostname", "tm.test"); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	var lines []string
	h.api.LogLines = func(*gate.Call, int64) ([]string, bool) { return lines, true }
	mark := func(curve string) string {
		_, made, _ := h.pq("GET", "?mark=new", nil)
		h.pq("GET", "?mark="+made.Mark, nil)
		lines = []string{`{"RequestPath":"/api/post-quantum-only?mark=` + made.Mark + `","TLSCurve":"` + curve + `"}`}
		return made.Mark
	}
	for name, sent := range map[string]string{"nothing": "", "an old browser": mark("X25519")} {
		if code, got, raw := h.step("confirm", nil, "mark", sent, "hostname", "tm.test"); code != 409 || got.Code != "not_proven" {
			t.Errorf("%s confirmed: %d %s", name, code, raw)
		}
	}
	h.must("confirm", nil, "mark", mark("X25519MLKEM768"), "hostname", "tm.test")
}

func TestWithoutProofItIsNotOffered(t *testing.T) {
	h, tr := homeGate(t)
	tr.routers["http"][0] = liveRouter("tm@docker", "Host(`tm.test`)", "")
	h.api.PqCount = func(*gate.Call, string) []byte { return []byte(`{"known":false,"reason":"not_json"}`) }
	_, card, raw := h.pq("GET", "?hostname=tm.test", nil)
	if card.Offer || len(card.Reasons) != 1 || card.Reasons[0].Code != "no_proof" || card.Tm.Label == "" {
		t.Fatalf("%s", raw)
	}
	if code, got, raw := h.step("look", nil, "hostname", "tm.test"); code != 409 || got.Code != "no_proof" {
		t.Errorf("%d %s", code, raw)
	}
	tr.routers["http"][0] = liveRouter("tm@docker", "Host(`tm.test`)", "compatible@file")
	os.WriteFile(h.cfg, []byte(strings.Replace(pqHomeFile, "  options:\n", "  options:\n    compatible: {}\n", 1)), 0o644)
	if _, card, raw := h.pq("GET", "?hostname=tm.test", nil); !card.Offer || card.Prove {
		t.Errorf("with the label: %s", raw)
	}
}

func TestSignInSitesAreFoundByTheSettings(t *testing.T) {
	h, tr := homeGate(t)
	if _, card, raw := h.pq("GET", "", nil); strings.Contains(raw, `"signIn":true`) || len(card.Rows) != 5 {
		t.Fatalf("there is no sign-in page: %s", raw)
	}
	tr.services = []any{map[string]any{"name": "z@file", "loadBalancer": map[string]any{"servers": []any{map[string]any{"url": "http://10.9.9.9:80"}}}}, map[string]any{"name": "door@docker", "loadBalancer": map[string]any{"servers": []any{map[string]any{"url": "http://Keeper:9091"}}}}}
	tr.routers["http"][5] = liveRouter("box@docker", "Host(`box.test`)", "", "service", "door")
	for address, want := range map[string]string{"http://keeper:9091/check": "box@docker", "https://zebra.test/outpost": "zebra@file", "http://elsewhere:1/": ""} {
		tr.middlewares = []any{map[string]any{"name": "x@file", "forwardAuth": map[string]any{"address": address}}}
		_, card, raw := h.pq("GET", "", nil)
		for _, r := range card.Rows {
			if r.SignIn != (r.ID == want) || r.SignIn && (!r.Listed || r.Keep) {
				t.Errorf("%s: %s %+v\n%s", address, r.ID, r, raw)
			}
		}
	}
	tr.middlewares = nil
	raw, _ := os.ReadFile(h.settings)
	os.WriteFile(h.settings, append(raw, []byte("oidc_enabled: true\noidc_provider_url: 'https://zebra.test/realm'\n")...), 0o600)
	if _, card, raw := h.pq("GET", "", nil); !card.row("zebra@file").SignIn || card.row("lax@file").SignIn {
		t.Errorf("the provider of the settings: %s", raw)
	}
}

func TestStrictSwitchIsNotOffered(t *testing.T) {
	for name, tc := range map[string]struct {
		a, b, code string
		change     func(h *entityGate, tr *pqTraefik)
	}{
		"unknown version":      {"", "", "version", func(_ *entityGate, tr *pqTraefik) { tr.version = "dev" }},
		"old Traefik":          {"", "", "traefik_old", func(_ *entityGate, tr *pqTraefik) { tr.version = "3.4.5" }},
		"no file provider":     {"", "", "no_file_provider", func(_ *entityGate, tr *pqTraefik) { tr.providers = []string{"Docker"} }},
		"no list of providers": {"", "", "providers", func(_ *entityGate, tr *pqTraefik) { tr.providers = nil }},
		"another provider":     {"", "", "other_provider", func(_ *entityGate, tr *pqTraefik) { tr.providers = []string{"File", "Redis"} }},
		"default there too": {"    default: {}\n", "", "other_provider", func(_ *entityGate, tr *pqTraefik) {
			tr.providers = []string{"File", "Redis"}
			tr.routers["http"][0].(map[string]any)["error"] = []any{"building router handler: unknown TLS options: default"}
		}},
		"default in two files":         {"    default: {}\n", "tls: {options: {default: {}}}\n", "two_files", nil},
		"default in a file not read":   {"", "tls: {options: {default: {}}}\n", "no_file", nil},
		"no route from a file is live": {"", "", "no_file", func(_ *entityGate, tr *pqTraefik) { tr.routers["http"] = tr.routers["http"][5:] }},
		"a broken file":                {"", "x: [", "unreadable", nil},
		"default is text":              {"    default: strict\n", "", "not_safe", nil},
		"default is an anchor":         {"    default: &o {minVersion: VersionTLS12}\n    other: *o\n", "", "raw_anchor_used", nil},
		"default is a template":        {"    default: {minVersion: '{{ env \"V\" }}'}\n", "", "not_safe", nil},
		"maximum too low":              {"    default: {maxVersion: VersionTLS12}\n", "", "", nil},
		"read-only": {"", "", "raw_read_only", func(h *entityGate, _ *pqTraefik) {
			dir := h.dir + "/locked"
			os.Mkdir(dir, 0o755)
			os.Rename(h.cfg, dir+"/a.yml")
			h.env["CONFIG_PATHS"] = dir + "/a.yml," + h.b
			h.cfg = dir + "/a.yml"
			os.Chmod(h.cfg, 0o444)
			os.Chmod(dir, 0o555)
			h.t.Cleanup(func() { os.Chmod(dir, 0o755) })
		}},
	} {
		h, tr := homeGate(t)
		os.WriteFile(h.cfg, []byte(pqHomeFile+tc.a), 0o644)
		if tc.b != "" {
			os.WriteFile(h.b, []byte(tc.b), 0o644)
		}
		if tc.change != nil {
			tc.change(h, tr)
		}
		before := h.files()
		code, card, raw := h.pq("GET", "", nil)
		if code != 200 || card.Offer || len(card.Reasons) == 0 || card.Reasons[0].Code != tc.code || card.Reasons[0].Text == "" {
			t.Errorf("%s: %d %s", name, code, raw)
		}
		for _, do := range []string{"look", "prepare", "on"} {
			if code, _, raw := h.step(do, nil, "seen", "0", "lockout", true, "anyway", true); code < 400 || h.files() != before {
				t.Errorf("%s: %s anyway: %d %s", name, do, code, raw)
			}
		}
	}
}

func TestTurnedOnByHand(t *testing.T) {
	h, tr := homeGate(t)
	os.WriteFile(h.cfg, []byte(pqHomeFile+"    default: {minVersion: VersionTLS13, curvePreferences: [X25519MLKEM768], sniStrict: true}\n"), 0o644)
	_, card, raw := h.pq("GET", "", nil)
	if card.State != "by_hand" || card.Strict != 3 || card.Left != 0 {
		t.Fatalf("%s", raw)
	}
	if code, got, raw := h.step("off", nil); code != 409 || got.Code != "needs_confirm" {
		t.Errorf("%d %s", code, raw)
	}
	if code, _, raw := h.step("off", nil, "force", true); code != 200 || strings.Contains(h.files()[0], "VersionTLS13") || !strings.Contains(h.files()[0], "sniStrict") {
		t.Errorf("%d %s\n%s", code, raw, h.files()[0])
	}
	_ = tr
}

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

func squeezed(s string) string { return strings.Join(strings.Fields(s), " ") }
