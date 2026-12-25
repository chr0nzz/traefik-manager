package monitor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/reach"
)

func (b *bench) in(days float64) string {
	return b.now.Add(time.Duration(days * 86400e9)).UTC().Format("2006-01-02T15:04:05Z")
}

func certRow(main, until string) string {
	return fmt.Sprintf(`{"resolver": "le", "main": "%s", "not_after": "%s"}`, main, until)
}

func (b *bench) certs(rows ...string) {
	b.web.answers["http://a1:8090/api/traefik/certs"] = good(`{"certs": [` + strings.Join(rows, ",") + `]}`)
}

func TestTwoCertificatesWithOneNameAreToldOnceEach(t *testing.T) {
	b := newBench(t, plainSettings, fleetOf("a1"), "").only("certs")
	b.alive("a1")
	old, fresh, third := b.in(-5.5), b.in(10.5), b.in(60)
	b.certs(certRow("x.test", old), certRow("x.test", fresh), certRow("x.test", third), certRow("x.test", old))
	same(t, "first day", b.run(), []string{"error certs A1: Certificate for x.test (le) expired 6 days ago", "warning certs A1: Certificate for x.test (le) expires in 10 days"})
	same(t, "same day", b.run(), nil)
	b.now = b.now.Add(24 * time.Hour)
	same(t, "next day", b.run(), nil)
	b.now = b.now.Add(7 * 24 * time.Hour)
	same(t, "a week later", b.run(), []string{"warning certs A1: Certificate for x.test (le) expires in 2 days"})
	b.certs(certRow("x.test", third))
	b.run()
	if got := b.state(); !strings.Contains(got, `{"a1|le:x.test": {"not_after": "`+third+`", "fired": []}}`) {
		t.Fatalf("%s", got)
	}
}

func TestManyExpiringCertificatesAreSpreadAndNoneIsLost(t *testing.T) {
	b := newBench(t, plainSettings, fleetOf("a1"), "").only("certs")
	b.alive("a1")
	var rows []string
	for i := range 120 {
		rows = append(rows, certRow(fmt.Sprintf("n%d.test", i), b.in(2.5)))
	}
	b.certs(rows...)
	var all []string
	for _, want := range []int{50, 50, 20, 0} {
		got := b.run()
		if len(got) != want {
			t.Fatalf("%d told, want %d", len(got), want)
		}
		all = append(all, got...)
	}
	slices.Sort(all)
	if n := len(slices.Compact(all)); n != 120 {
		t.Fatalf("%d of 120 told", n)
	}
	rows = nil
	for i := range 9000 {
		rows = append(rows, certRow(fmt.Sprintf("m%d.test", i), b.in(80)))
	}
	b.certs(rows...)
	for range 4 {
		b.run()
	}
	if n := strings.Count(b.state(), "not_after"); n > maxCerts+maxKeptForever {
		t.Fatalf("%d entries kept", n)
	}
}

func TestCertificatesThatCannotBeReadKeepTheirState(t *testing.T) {
	b := newBench(t, plainSettings, fleetOf("a1"), "").only("certs")
	b.alive("a1")
	state := fmt.Sprintf(`{"certs": {"host|le:h.test": {"not_after": "%s", "fired": [14]}, "a1|le:x.test": {"not_after": "%s", "fired": [14]}, "gone|le:y": {"not_after": "x", "fired": []}}}`, b.in(9), b.in(9))
	os.WriteFile(b.m.File.Path, []byte(state), 0o600)
	os.WriteFile(filepath.Join(b.dir, "data", "acme.json"), []byte("{broken"), 0o600)
	b.web.answers["http://a1:8090/api/traefik/certs"] = good(`{"certs": [], "error": "Permission denied reading /acme.json"}`)
	same(t, "raised", b.run(), nil)
	if got := b.state(); !strings.Contains(got, "h.test") || !strings.Contains(got, "x.test") || strings.Contains(got, "gone") {
		t.Fatalf("%s", got)
	}
	b.run()
	if n := strings.Count(b.logs.String(), "Not every certificate in "); n != 1 {
		t.Fatalf("logged %d times\n%s", n, b.logs.String())
	}
	b.certs(certRow("x.test", b.in(9)))
	same(t, "readable again", b.run(), nil)
	os.WriteFile(filepath.Join(b.dir, "data", "acme.json"), []byte("{}"), 0o600)
	if b.run(); strings.Contains(b.state(), "h.test") {
		t.Fatalf("a removed certificate stays: %s", b.state())
	}
	b.Configs = func() (configpaths.List, bool) { return configpaths.List{}, false }
	before := b.state()
	if b.run(); b.state() != before {
		t.Fatalf("%s", b.state())
	}
}

func TestAConfigListThatFailsChangesNoState(t *testing.T) {
	state := `{"certs": {"host|le:h.test": {"not_after": "x", "fired": [14]}}, "storage": {"/etc/traefik/d": "old"}}`
	b := newBench(t, plainSettings, "", state).only("certs", "storage")
	b.Configs = func() (configpaths.List, bool) { return configpaths.List{}, false }
	same(t, "raised", b.run(), nil)
	if got := b.state(); !strings.HasPrefix(got, strings.TrimSuffix(state, "}")) {
		t.Fatalf("%s", got)
	}
}

func TestAnAgentThatRenamesItsCertificatesCannotFillTheState(t *testing.T) {
	b := newBench(t, plainSettings, fleetOf("a1"), "").only("certs")
	b.alive("a1")
	for round := range 5 {
		var rows []string
		for i := range maxCerts {
			rows = append(rows, certRow(fmt.Sprintf("r%d-%d.test", round, i), b.in(80)))
		}
		b.web.answers["http://a1:8090/api/traefik/certs"] = good(`{"error": "half", "certs": [` + strings.Join(rows, ",") + `]}`)
		b.run()
	}
	if n := strings.Count(b.state(), "not_after"); n != maxCerts+maxKeptForever {
		t.Fatalf("%d entries kept", n)
	}
}

func TestTheEventRequest(t *testing.T) {
	b := newBench(t, plainSettings, fleetOf("a1", "a2"), `{"agent_events": {"a1": {"boot": "a b&x=1/\u00e9", "id": 3}}}`).only("agent_events")
	b.alive("a1", "a2")
	b.web.answers["http://a1:8090/api/events"] = good(`{"events": [], "latest": 3, "boot": "n"}`)
	b.web.answers["http://a2:8090/api/events"] = scripted{wait: make(chan struct{})}
	b.m.Checks[0].Limit = 100 * time.Millisecond
	b.run()
	if b.web.asked("/api/events?since=3&boot=a%20b%26x%3D1%2F%C3%A9") != 1 || strings.Contains(b.state(), "a2") {
		t.Fatalf("%s", b.state())
	}
}

func TestHostileCertificateNames(t *testing.T) {
	b := newBench(t, plainSettings, fleetOf("a1"), "").only("certs")
	b.alive("a1")
	b.certs(certRow(`a\nb\u001b[31m\u202e`+strings.Repeat("x", 999), b.in(-1)), `{"main": {"a": 1}, "not_after": "2020-01-01T00:00:00Z"}`, `{"main": "y", "not_after": ["x"]}`, `{"main": "z", "not_after": "99999-01-01T00:00:00Z"}`, `7`)
	got := b.run()
	if len(got) != 1 || len(got[0]) > 330 || strings.ContainsAny(got[0], "\n\x1b\u202e") || !strings.Contains(got[0], "a b [31mx") {
		t.Fatalf("%q", got)
	}
}

type fakeAgent struct {
	boot   string
	events []string
	fails  bool
}

func (f *fakeAgent) web(b *bench) {
	next := b.web
	b.Reach.Getter = getterFunc(func(ctx context.Context, r *reach.Request) (*reach.Response, error) {
		_, query, isEvents := strings.Cut(r.URL, "/api/events?")
		if !isEvents {
			return next.Send(ctx, r)
		}
		if f.fails {
			return nil, context.DeadlineExceeded
		}
		since := 0
		fmt.Sscanf(query, "since=%d", &since)
		if _, boot, has := strings.Cut(query, "&boot="); has && boot != f.boot {
			since = 0
		}
		var out []string
		for i, text := range f.events {
			if i+1 > since {
				out = append(out, fmt.Sprintf(`{"id": %d, "kind": "git", "message": "%s"}`, i+1, text))
			}
		}
		return &reach.Response{Status: 200, Body: fmt.Appendf(nil, `{"events": [%s], "latest": %d, "boot": "%s"}`, strings.Join(out, ","), len(f.events), f.boot)}, nil
	})
}

func TestAgentEventsAreToldOnceAndNoneIsLost(t *testing.T) {
	b := newBench(t, plainSettings, fleetOf("a1"), "").only("agent_events")
	b.alive("a1")
	f := &fakeAgent{boot: "one", events: []string{"old"}}
	f.web(b)
	told := func(texts ...string) []string {
		var out []string
		for _, text := range texts {
			out = append(out, "error agent A1: git backup - "+text)
		}
		return out
	}
	same(t, "the first poll", b.run(), nil)
	f.events = append(f.events, "e2")
	same(t, "a new failure", b.run(), told("e2"))
	same(t, "again", b.run(), nil)
	f.fails, f.events = true, append(f.events, "e3")
	same(t, "a failed poll", b.run(), nil)
	f.fails = false
	same(t, "after it", b.run(), told("e3"))
	f.boot, f.events = "two", []string{"n1"}
	same(t, "a restarted agent", b.run(), told("n1"))
	b.web.answers["http://a1:8090/health"] = scripted{Status: 503}
	f.events = append(f.events, "n2")
	same(t, "down", b.run(), nil)
	b.web.answers["http://a1:8090/health"] = good("{}")
	same(t, "back", b.run(), told("n2"))
	same(t, "quiet", b.run(), nil)
}

func TestHostileEvents(t *testing.T) {
	b := newBench(t, plainSettings, fleetOf("a1", "a2"), `{"agent_events": {"a1": {"boot": "b", "id": 1}, "a2": {"boot": "b", "id": 1}}}`).only("agent_events")
	b.alive("a1", "a2")
	b.web.answers["http://a1:8090/api/events"] = good(`{"events": [5, null, "x", {"kind": {"a": 1}, "message": ["x"]}, {"kind": "\u001b[2J` + strings.Repeat("k", 500) + `", "message": "a\u0000b\n` + strings.Repeat("m", 5000) + `"}], "latest": 9, "boot": "` + strings.Repeat("b", 100000) + `"}`)
	b.web.answers["http://a2:8090/api/events"] = good(`{"events": [{"kind": "restart", "message": "failed"}], "latest": 2, "boot": "b"}`)
	got := b.run()
	if len(got) != 2 || got[1] != "error agent A2: restart - failed" || len(got[0]) > 700 || strings.ContainsAny(got[0], "\x00\n\x1b") {
		t.Fatalf("%.900q", got)
	}
	if len(b.state()) > 400 {
		t.Fatalf("%.500s", b.state())
	}
}

func TestAStopKeepsAgentStates(t *testing.T) {
	state := `{"agents": {"a1": "up"}, "certs": {"a1|le:x": {"not_after": "x", "fired": [14]}}, "crowdsec": {"a1|lapi": {"up": true, "last_id": 4}}, "agent_events": {"a1": {"boot": "b", "id": 3}}}`
	for _, name := range []string{"agents", "certs", "crowdsec_agents", "agent_events"} {
		b := newBench(t, plainSettings, fleetOf("a1", "a2"), state).only(name)
		b.m.Checks[0].Limit = 30 * time.Millisecond
		b.Reach.Getter = getterFunc(func(ctx context.Context, r *reach.Request) (*reach.Response, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		})
		same(t, name, b.run(), nil)
		if got, want := b.state(), strings.TrimSuffix(state, "}")+`, "due": {"`+name+`": 1797700000.123457}}`; got != want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, want)
		}
	}
}

func TestUnknownAgentsAreNotForgottenWhenTheFileIsBroken(t *testing.T) {
	state := `{"agents": {"a1": "up"}, "certs": {"a1|le:x": {"not_after": "x", "fired": [14]}}, "crowdsec": {"a1|lapi": {"up": true, "last_id": 4}}, "agent_events": {"a1": {"boot": "b", "id": 3}}}`
	b := newBench(t, plainSettings, `{"agents": `, state).only("agents", "certs", "crowdsec_agents", "agent_events")
	b.run()
	if got := b.state(); !strings.HasPrefix(got, strings.TrimSuffix(state, "}")) {
		t.Fatalf("%s", got)
	}
}

func attackRow(id int, at time.Time, ip string) string {
	return fmt.Sprintf(`{"id": %d, "scenario": "crowdsecurity/ssh-bf", "events_count": 5, "created_at": "%s", "source": {"ip": "%s", "scope": "Ip"}, "decisions": [{"origin": "crowdsec"}]}`, id, at.UTC().Format(time.RFC3339), ip)
}

func TestAgentAttacksAreToldOnceAlsoAfterAResetDatabase(t *testing.T) {
	b := newBench(t, plainSettings, fleetOf("a1"), "").only("crowdsec_agents")
	b.alive("a1")
	alerts := func(rows ...string) {
		b.web.answers["http://a1:8090/api/crowdsec/alerts"] = good("[" + strings.Join(rows, ",") + "]")
	}
	step := func() { b.now = b.now.Add(5 * time.Minute) }
	old := attackRow(900, b.now.Add(-time.Hour), "192.0.2.1")
	alerts(old)
	same(t, "the first look", b.run(), nil)
	step()
	second := attackRow(901, b.now.Add(-time.Minute), "192.0.2.2")
	alerts(second, old)
	want := func(ip string) []string {
		return []string{"warning crowdsec A1: " + ip + " tripped 1 scenario, 5 events: ssh-bf"}
	}
	same(t, "an attack", b.run(), want("192.0.2.2"))
	step()
	same(t, "again", b.run(), nil)
	step()
	alerts(old)
	same(t, "the newest one was deleted", b.run(), nil)
	step()
	fresh := attackRow(1, b.now.Add(-2*time.Minute), "192.0.2.9")
	alerts(fresh)
	same(t, "after a reset", b.run(), want("192.0.2.9"))
	step()
	same(t, "again", b.run(), nil)
	alerts()
	step()
	same(t, "empty", b.run(), nil)
	alerts(attackRow(2, b.now, "192.0.2.10"), fresh)
	step()
	same(t, "the next one", b.run(), want("192.0.2.10"))
}

func TestHostileAttacks(t *testing.T) {
	b := newBench(t, plainSettings, fleetOf("a1"), `{"crowdsec": {"a1|lapi": {"up": true, "last_id": 1}}}`).only("crowdsec_agents")
	b.alive("a1")
	url := "http://a1:8090/api/crowdsec/alerts"
	b.web.answers[url] = good(`[{"id": 5, "scenario": "` + strings.Repeat("s", 3000) + `\u001b", "source": {"ip": "1.2.3.4\n` + strings.Repeat("i", 3000) + `", "cn": ["x"]}, "events_count": 1e999},
		{"id": 6, "source": "x"}, {"id": 7, "events": "` + strings.Repeat("e", 1<<20) + `", "source": {"ip": "5.6.7.8"}}]`)
	got := b.run()
	if len(got) != 1 || len(got[0]) > 1200 || strings.ContainsAny(got[0], "\n\x1b") || !strings.Contains(got[0], "2 sources") {
		t.Fatalf("%.1500q", got)
	}
	for _, body := range []string{strings.Repeat("[", 3<<20), `[{"id":1}`, `x`, ``} {
		b.web.answers[url] = good(body)
		b.run()
		if !strings.Contains(b.state(), `"up": false, "last_id": 7`) {
			t.Fatalf("%.20q: %s", body, b.state())
		}
	}
	many := strings.Repeat(`{"id":8,"source":{"ip":"9.9.9.9"}},`, 300000)
	b.web.answers[url] = good("[" + many + `{"id":9}]`)
	start := time.Now()
	if got := b.run(); len(got) != 2 || time.Since(start) > 10*time.Second {
		t.Fatalf("%d told in %s", len(got), time.Since(start))
	}
	b.web.answers[url] = good("[" + strings.Repeat(" ", maxAlertAnswer) + "]")
	b.run()
	if !strings.Contains(b.state(), `"up": false`) {
		t.Fatal("no size limit")
	}
}

func TestAttackListsAreCut(t *testing.T) {
	found, ok := readAttacks([]byte("[" + strings.Repeat(`{"id":8},`, maxAlertsRead+500) + `{"id":9}]`))
	if !ok || len(found) != maxAlertsRead {
		t.Fatalf("%d %v", len(found), ok)
	}
	found, ok = readAttacks([]byte(`[{"id": 1, "scenario": "` + strings.Repeat("s", maxAlertField) + `", "source": {"ip": "1.2.3.4"}}]`))
	if text := get(found[0].row, "scenario"); !ok || text != "" {
		t.Fatalf("%.50v", text)
	}
}

const machineSettings = "crowdsec_lapi_url: 'http://lapi:8080'\ncrowdsec_machine_id: tm\ncrowdsec_machine_password: machine-secret\n"

func TestHostAttacksAreToldOnce(t *testing.T) {
	b := newBench(t, machineSettings, "", "").only("crowdsec")
	b.web.answers["http://lapi:8080/v1/watchers/login"] = good(`{"code": 200, "expire": "2030-01-01T00:00:00Z", "token": "machine-token"}`)
	alerts := func(rows ...string) {
		b.web.answers["http://lapi:8080/v1/alerts"] = good("[" + strings.Join(rows, ",") + "]")
	}
	step := func() { b.now = b.now.Add(5 * time.Minute) }
	want := func(ip string) []string {
		return []string{"warning crowdsec " + ip + " tripped 1 scenario, 5 events in the last 10 minutes: ssh-bf"}
	}
	first := attackRow(5, b.now.Add(-time.Minute), "192.0.2.1")
	alerts(first)
	same(t, "first", b.run(), want("192.0.2.1"))
	step()
	same(t, "still in the window", b.run(), nil)
	second := attackRow(6, b.now.Add(-time.Minute), "192.0.2.2")
	alerts(second, first)
	step()
	same(t, "a new one", b.run(), want("192.0.2.2"))
	step()
	alerts(attackRow(1, b.now.Add(-time.Minute), "192.0.2.3"))
	same(t, "after a reset", b.run(), want("192.0.2.3"))
	step()
	same(t, "again", b.run(), nil)
	step()
	b.web.answers["http://lapi:8080/v1/alerts"] = scripted{Status: 500}
	same(t, "LAPI fails", b.run(), nil)
	step()
	alerts(strings.Replace(attackRow(1, b.now, "192.0.2.4"), `"id": 1, `, "", 1))
	same(t, "without an id", b.run(), want("192.0.2.4"))
	if logs := b.logs.String(); strings.Contains(logs, "secret") || strings.Contains(logs, "machine-token") {
		t.Fatalf("%s", logs)
	}
}

func TestTheUpgradeDoesNotTellHostAttacksAgain(t *testing.T) {
	b := newBench(t, machineSettings, "", `{"due": {"crowdsec": 1797699700.0}}`).only("crowdsec")
	b.web.answers["http://lapi:8080/v1/watchers/login"] = good(`{"code": 200, "expire": "2030-01-01T00:00:00Z", "token": "t"}`)
	b.web.answers["http://lapi:8080/v1/alerts"] = good("[" + attackRow(8, time.Unix(1797699800, 0), "192.0.2.8") + "," + attackRow(7, time.Unix(1797699600, 0), "192.0.2.7") + "]")
	same(t, "raised", b.run(), []string{"warning crowdsec 192.0.2.8 tripped 1 scenario, 5 events in the last 10 minutes: ssh-bf"})
}

func TestExpiryTimes(t *testing.T) {
	for text, want := range map[string]int64{"2026-12-19T01:46:40Z": 1797644800, "2026-12-19T01:46:40": 1797644800, "2026-1-2T3:4:5Z": 1767323045} {
		if got, ok := parseExpiry(text); !ok || got != want {
			t.Errorf("%s: %d %v", text, got, ok)
		}
	}
	for _, text := range []string{"", "2026-02-30T00:00:00Z", "2026-13-01T00:00:00Z", "2026-12-19 01:46:40", "2026-12-19T24:00:00Z", "x2026-12-19T01:46:40Z"} {
		if _, ok := parseExpiry(text); ok {
			t.Errorf("%s is read", text)
		}
	}
}
