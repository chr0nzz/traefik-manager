package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func useFakeClock(t *testing.T) *fakeClock {
	t.Helper()
	c := &fakeClock{t: time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC)}
	prev := csNow
	csNow = c.now
	t.Cleanup(func() { csNow = prev })
	csCacheReset()
	csAlertCacheReset()
	resetCSCache()
	return c
}

type fakeLapi struct {
	mu      sync.Mutex
	live    map[string]string
	order   []string
	pending []string
	deleted []string
	polls   []string
}

func newFakeLapi() *fakeLapi {
	return &fakeLapi{live: map[string]string{}}
}

func lapiDec(id int, value, origin, duration, typ string) string {
	return fmt.Sprintf(`{"duration":%q,"id":%d,"origin":%q,"scenario":"http:scan","scope":"Ip","type":%q,"uuid":"u%d","value":%q}`,
		duration, id, origin, typ, id, value)
}

func (l *fakeLapi) addRaw(key, raw string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.live[key]; !ok {
		l.order = append(l.order, key)
	}
	l.live[key] = raw
	l.pending = append(l.pending, raw)
}

func (l *fakeLapi) add(id int, value, origin, duration string) {
	l.addRaw(fmt.Sprint(id), lapiDec(id, value, origin, duration, "ban"))
}

func (l *fakeLapi) hardDelete(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.live, key)
}

func (l *fakeLapi) liveValues(t *testing.T) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []string{}
	for _, raw := range l.live {
		var d struct {
			ID    int64  `json:"id"`
			Value string `json:"value"`
		}
		if json.Unmarshal([]byte(raw), &d) == nil && d.ID != 0 {
			out = append(out, d.Value)
		}
	}
	sort.Strings(out)
	return out
}

func (l *fakeLapi) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.polls = append(l.polls, r.URL.String())
		w.Header().Set("Content-Type", "application/json")
		var rows []string
		if r.URL.Query().Get("startup") == "true" {
			for _, k := range l.order {
				if raw, ok := l.live[k]; ok {
					rows = append(rows, raw)
				}
			}
		} else {
			rows = l.pending
		}
		fmt.Fprintf(w, `{"new":[%s],"deleted":[%s]}`, strings.Join(rows, ","), strings.Join(l.deleted, ","))
		l.pending, l.deleted = nil, nil
	}))
	t.Cleanup(srv.Close)
	return srv
}

func rowValues(t *testing.T, rows []json.RawMessage) []string {
	t.Helper()
	out := []string{}
	for _, raw := range rows {
		var d struct {
			Value string `json:"value"`
		}
		if err := json.Unmarshal(raw, &d); err != nil {
			t.Fatalf("bad row %s: %v", raw, err)
		}
		out = append(out, d.Value)
	}
	sort.Strings(out)
	return out
}

func TestAgentCapiRotationIsDroppedAfterTheResyncInterval(t *testing.T) {
	clock := useFakeClock(t)
	lapi := newFakeLapi()
	srv := lapi.server(t)
	a := &App{cfg: &Config{CrowdSecLAPIURL: srv.URL, CrowdSecAPIKey: "k"}, csClient: srv.Client()}

	for i := 1; i <= 50; i++ {
		lapi.add(i, fmt.Sprintf("10.0.0.%d", i), "CAPI", "167h59m59.5s")
	}
	lapi.add(1000, "192.168.1.1", "crowdsec", "400h")
	rows, mode, err := a.csDecisionsStream(context.Background(), false)
	if err != nil || mode != "full" || len(rows) != 51 {
		t.Fatalf("startup: mode=%s rows=%d err=%v", mode, len(rows), err)
	}

	for i := 1; i <= 50; i++ {
		lapi.hardDelete(fmt.Sprint(i))
	}
	for i := 101; i <= 150; i++ {
		lapi.add(i, fmt.Sprintf("10.1.0.%d", i), "CAPI", "167h59m59.5s")
	}
	next := 2000
	for step := 0; step < int(csStreamResync/(10*time.Minute))+2; step++ {
		clock.advance(10 * time.Minute)
		lapi.add(next, fmt.Sprintf("172.16.0.%d", next%250), "crowdsec", "400h")
		next++
		rows, _, err = a.csDecisionsStream(context.Background(), false)
		if err != nil {
			t.Fatalf("step %d: %v", step, err)
		}
	}
	sawFull := false
	for _, p := range lapi.polls[1:] {
		if strings.Contains(p, "startup=true") {
			sawFull = true
		}
	}
	if !sawFull {
		t.Fatal("the hourly full resync never ran")
	}
	got, want := rowValues(t, rows), lapi.liveValues(t)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("cache kept decisions LAPI no longer has: got %d want %d", len(got), len(want))
	}
	csCache.mu.Lock()
	n, e := len(csCache.items), len(csCache.expires)
	csCache.mu.Unlock()
	if n != len(want) || e > n {
		t.Fatalf("cache holds %d items and %d expiries, LAPI has %d", n, e, len(want))
	}
}

func TestAgentExpiredDecisionsAreDropped(t *testing.T) {
	clock := useFakeClock(t)
	lapi := newFakeLapi()
	srv := lapi.server(t)
	a := &App{cfg: &Config{CrowdSecLAPIURL: srv.URL, CrowdSecAPIKey: "k"}, csClient: srv.Client()}

	lapi.add(1, "1.1.1.1", "crowdsec", "30s")
	lapi.add(2, "2.2.2.2", "crowdsec", "4h")
	lapi.add(3, "3.3.3.3", "crowdsec", "1m30.5s")
	rows, _, err := a.csDecisionsStream(context.Background(), false)
	if err != nil || len(rows) != 3 {
		t.Fatalf("startup: %d %v", len(rows), err)
	}
	clock.advance(time.Minute)
	rows, mode, err := a.csDecisionsStream(context.Background(), false)
	if err != nil || mode != "delta" {
		t.Fatalf("delta: %s %v", mode, err)
	}
	if got := strings.Join(rowValues(t, rows), ","); got != "2.2.2.2,3.3.3.3" {
		t.Fatalf("expired decision kept on delta: %s", got)
	}

	clock.advance(time.Minute)
	srv.Close()
	rows, mode, err = a.csDecisionsStream(context.Background(), false)
	if err != nil {
		t.Fatalf("a dead LAPI with a ready cache must not error: %v", err)
	}
	if mode != "cache" {
		t.Fatalf("expected cache mode, got %s", mode)
	}
	if got := strings.Join(rowValues(t, rows), ","); got != "2.2.2.2" {
		t.Fatalf("expired decision served from cache: %s", got)
	}
}

func TestAgentMalformedDurationsDoNotCrash(t *testing.T) {
	clock := useFakeClock(t)
	lapi := newFakeLapi()
	srv := lapi.server(t)
	a := &App{cfg: &Config{CrowdSecLAPIURL: srv.URL, CrowdSecAPIKey: "k"}, csClient: srv.Client()}

	odd := []string{`null`, `""`, `"abc"`, `"1h2x"`, `"` + strings.Repeat("9", 200) + `h"`, `"1e5h"`, `12345`,
		`["1h"]`, `{"h":1}`, `"--1h"`, `"-"`, `"h"`, `"1.2.3s"`, `"éh"`, `"` + strings.Repeat("1", 60) + `h"`}
	for i, dur := range odd {
		id := i + 1
		lapi.addRaw(fmt.Sprint(id), fmt.Sprintf(`{"id":%d,"value":"10.9.0.%d","type":"ban","duration":%s}`, id, id, dur))
	}
	lapi.add(99, "10.9.9.99", "crowdsec", "-5m")
	lapi.addRaw("98", `{"id":98,"value":"10.9.9.98"}`)
	lapi.addRaw("noid", `{"value":"no-id"}`)
	lapi.addRaw("str", `"not-a-dict"`)
	lapi.addRaw("badid", `{"id":"x","value":"bad-id"}`)

	rows, mode, err := a.csDecisionsStream(context.Background(), false)
	if err != nil || mode != "full" {
		t.Fatalf("startup: %s %v", mode, err)
	}
	vals := rowValues(t, rows)
	if strings.Contains(strings.Join(vals, ","), "10.9.9.99") {
		t.Fatal("an already negative duration is expired")
	}
	if len(vals) != len(odd)+1 {
		t.Fatalf("expected %d rows kept, got %d: %v", len(odd)+1, len(vals), vals)
	}

	clock.advance(7 * 24 * time.Hour)
	lapi.hardDelete("98")
	for i := range odd {
		lapi.hardDelete(fmt.Sprint(i + 1))
	}
	rows, mode, err = a.csDecisionsStream(context.Background(), false)
	if err != nil || mode != "full" {
		t.Fatalf("resync: %s %v", mode, err)
	}
	if len(rows) != 0 {
		t.Fatalf("expected an empty cache after the full resync, got %d", len(rows))
	}
}

func TestAgentValueDeletesMatchValueAndType(t *testing.T) {
	clock := useFakeClock(t)
	lapi := newFakeLapi()
	srv := lapi.server(t)
	a := &App{cfg: &Config{CrowdSecLAPIURL: srv.URL, CrowdSecAPIKey: "k"}, csClient: srv.Client()}

	lapi.addRaw("1", lapiDec(1, "1.1.1.1", "CAPI", "4h", "ban"))
	lapi.addRaw("2", lapiDec(2, "1.1.1.1", "CAPI", "4h", "captcha"))
	lapi.addRaw("3", lapiDec(3, "2.2.2.2", "CAPI", "4h", "ban"))
	lapi.addRaw("4", lapiDec(4, "2.2.2.2", "cscli", "4h", "ban"))
	lapi.addRaw("5", lapiDec(5, "3.3.3.3", "CAPI", "4h", "ban"))
	if _, _, err := a.csDecisionsStream(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	clock.advance(10 * time.Second)
	lapi.mu.Lock()
	lapi.deleted = []string{`{"value":"1.1.1.1","type":"ban"}`, `{"value":"2.2.2.2","type":"ban"}`,
		`{"value":"2.2.2.2","type":"ban"}`, `{"value":["x"],"type":"ban"}`, `{"value":""}`}
	lapi.mu.Unlock()
	rows, _, err := a.csDecisionsStream(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	ids := []int64{}
	for _, r := range rows {
		ids = append(ids, decID(r))
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if fmt.Sprint(ids) != "[2 5]" {
		t.Fatalf("value deletes removed the wrong rows: %v", ids)
	}
}

func TestAgentFullSyncTimeSurvivesDeltas(t *testing.T) {
	clock := useFakeClock(t)
	lapi := newFakeLapi()
	srv := lapi.server(t)
	a := &App{cfg: &Config{CrowdSecLAPIURL: srv.URL, CrowdSecAPIKey: "k"}, csClient: srv.Client()}
	lapi.add(1, "1.1.1.1", "CAPI", "100h")
	start := clock.now()
	if _, _, err := a.csDecisionsStream(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	clock.advance(2 * time.Minute)
	lapi.add(2, "2.2.2.2", "CAPI", "100h")
	if _, mode, err := a.csDecisionsStream(context.Background(), false); err != nil || mode != "delta" {
		t.Fatalf("delta: %s %v", mode, err)
	}
	csCache.mu.Lock()
	defer csCache.mu.Unlock()
	if !csCache.fullSync.Equal(start) || !csCache.sync.Equal(clock.now()) {
		t.Fatalf("fullSync=%v sync=%v", csCache.fullSync, csCache.sync)
	}
}

func TestAgentAlertsResyncHourlyEvenWhileDeltasChangeIt(t *testing.T) {
	clock := useFakeClock(t)
	var mu sync.Mutex
	live := map[int]bool{1: true, 2: true}
	next := 3
	calls := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, r.URL.String())
		w.Header().Set("Content-Type", "application/json")
		rows := []string{}
		if r.URL.Query().Get("since") == "" {
			for id := range live {
				rows = append(rows, fmt.Sprintf(`{"id":%d,"source":{"ip":"1.1.1.%d"}}`, id, id%250))
			}
		} else {
			live[next] = true
			rows = append(rows, fmt.Sprintf(`{"id":%d,"source":{"ip":"1.1.1.%d"}}`, next, next%250))
			next++
		}
		fmt.Fprintf(w, "[%s]", strings.Join(rows, ","))
	}))
	defer srv.Close()
	a := &App{cfg: &Config{CrowdSecLAPIURL: srv.URL, CrowdSecAPIKey: "k"}, csClient: srv.Client()}

	if _, mode, _, err := a.csAlerts(context.Background(), 100, false); err != nil || mode != "full" {
		t.Fatalf("first: %s %v", mode, err)
	}
	mu.Lock()
	delete(live, 1)
	mu.Unlock()
	var rows []json.RawMessage
	for step := 0; step < int(csStreamResync/(10*time.Minute))+2; step++ {
		clock.advance(10 * time.Minute)
		var err error
		rows, _, _, err = a.csAlerts(context.Background(), 100, false)
		if err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	sawFull := false
	for _, c := range calls[1:] {
		if !strings.Contains(c, "since=") {
			sawFull = true
		}
	}
	if !sawFull {
		t.Fatal("the alerts cache never resynced")
	}
	if len(rows) != len(live) {
		t.Fatalf("alerts cache holds %d rows, LAPI has %d", len(rows), len(live))
	}
	for _, r := range rows {
		if decID(r) == 1 {
			t.Fatal("an alert LAPI dropped is still cached")
		}
	}
}

func TestAgentGoDurationsMatchTheHost(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	cases := map[string]time.Duration{
		"71h43m40s":   71*time.Hour + 43*time.Minute + 40*time.Second,
		"71h43m40.5s": 71*time.Hour + 43*time.Minute + 40500*time.Millisecond,
		"-1h2m3s":     -(time.Hour + 2*time.Minute + 3*time.Second),
		"500ms":       500 * time.Millisecond,
		"1.5h":        90 * time.Minute,
		"0":           0,
		"2µs":         2 * time.Microsecond,
		".5m":         30 * time.Second,
	}
	for in, want := range cases {
		exp, ok := csDecisionExpiry(csDecisionMeta{duration: in, hasDur: true}, now)
		if !ok || exp.Sub(now) != want {
			t.Fatalf("%q: got %v ok=%v want %v", in, exp.Sub(now), ok, want)
		}
	}
	for _, in := range []string{"", "abc", "1", "1x", "1h 2m", "1hh", "--1s", "1e3s", "NaNs", "infh"} {
		if _, ok := csDecisionExpiry(csDecisionMeta{duration: in, hasDur: true}, now); ok {
			t.Fatalf("%q should not parse", in)
		}
	}
}

func TestAgentValueDeleteKeepsDecisionsAddedInTheSamePayload(t *testing.T) {
	useFakeClock(t)
	csCacheApply(csStreamPayload{New: []json.RawMessage{json.RawMessage(lapiDec(1, "1.1.1.1", "CAPI", "4h", "ban"))}}, csNow())
	csCacheApply(csStreamPayload{
		New:     []json.RawMessage{json.RawMessage(lapiDec(2, "1.1.1.1", "CAPI", "4h", "ban"))},
		Deleted: []json.RawMessage{json.RawMessage(`{"value":"1.1.1.1","type":"ban"}`)},
	}, csNow())
	if _, ok := csCache.items[1]; ok {
		t.Fatal("the older decision should be removed by value")
	}
	if _, ok := csCache.items[2]; !ok {
		t.Fatal("a decision added in the same payload was removed by a value delete")
	}
}

func TestAgentUnreadableDeleteIDDoesNotFallBackToValue(t *testing.T) {
	useFakeClock(t)
	csCacheApply(csStreamPayload{New: []json.RawMessage{
		json.RawMessage(lapiDec(1, "1.1.1.1", "CAPI", "4h", "ban")),
		json.RawMessage(lapiDec(2, "1.1.1.1", "CAPI", "4h", "ban")),
	}}, csNow())
	csCacheApply(csStreamPayload{Deleted: []json.RawMessage{
		json.RawMessage(`{"id":"77","value":"1.1.1.1","type":"ban"}`),
		json.RawMessage(`{"id":0,"value":"1.1.1.1","type":"ban"}`),
		json.RawMessage(`{"id":-3,"value":"1.1.1.1","type":"ban"}`),
		json.RawMessage(`{"id":1.5,"value":"1.1.1.1","type":"ban"}`),
	}}, csNow())
	if len(csCache.items) != 2 {
		t.Fatalf("an unreadable id wiped decisions by value: %d left", len(csCache.items))
	}
	csCacheApply(csStreamPayload{Deleted: []json.RawMessage{json.RawMessage(`{"id":null,"value":"1.1.1.1","type":"ban"}`)}}, csNow())
	if len(csCache.items) != 0 {
		t.Fatalf("a null id should fall back to a value delete: %d left", len(csCache.items))
	}
}

func TestAgentExpiryCountsFromWhenTheLapiAnswered(t *testing.T) {
	clock := useFakeClock(t)
	var slow sync.Mutex
	delay := 20 * time.Second
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slow.Lock()
		d := delay
		delay = 0
		slow.Unlock()
		clock.advance(d)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("startup") == "true" {
			fmt.Fprintf(w, `{"new":[%s],"deleted":[]}`, lapiDec(1, "1.1.1.1", "crowdsec", "30s", "ban"))
			return
		}
		fmt.Fprint(w, `{"new":[],"deleted":[]}`)
	}))
	t.Cleanup(srv.Close)
	a := &App{cfg: &Config{CrowdSecLAPIURL: srv.URL, CrowdSecAPIKey: "k"}, csClient: srv.Client()}
	if rows, _, err := a.csDecisionsStream(context.Background(), false); err != nil || len(rows) != 1 {
		t.Fatalf("startup: %d %v", len(rows), err)
	}
	clock.advance(15 * time.Second)
	if rows, _, err := a.csDecisionsStream(context.Background(), false); err != nil || len(rows) != 1 {
		t.Fatalf("decision expired early: %d %v", len(rows), err)
	}
	clock.advance(20 * time.Second)
	if rows, _, err := a.csDecisionsStream(context.Background(), false); err != nil || len(rows) != 0 {
		t.Fatalf("decision kept past expiry: %d %v", len(rows), err)
	}
}
