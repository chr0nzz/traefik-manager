package readiness

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pqlog"
)

const hybrid = `"TLSVersion":"1.3","TLSCipher":"TLS_AES_128_GCM_SHA256","TLSCurve":"X25519MLKEM768"`

func logged(at time.Time, router, tls string, more ...string) string {
	if router != "" {
		router = `"RouterName":"` + router + `",`
	}
	scheme := `"RequestScheme":"https",`
	if tls == "" {
		scheme = `"RequestScheme":"http",`
	} else {
		tls += ","
	}
	return `{` + router + scheme + tls + `"entryPointName":"websecure",` + strings.Join(more, "") + `"DownstreamStatus":200,"StartUTC":"` + at.UTC().Format(time.RFC3339Nano) + `"}`
}

func common(at time.Time) string {
	return `10.0.0.1 - - [` + at.Format("02/Jan/2006:15:04:05 -0700") + `] "GET / HTTP/1.1" 200 5 "-" "-" 1 "web@file" "http://10.0.0.2" 1ms`
}

type lines []string

func (l lines) on(from, to, each int, line func(at time.Time) string) lines {
	for ago := from; ago >= to; ago-- {
		for n := range each {
			l = append(l, line(now.AddDate(0, 0, -ago).Add(time.Duration(n-each)*time.Second)))
		}
	}
	return l
}

func (l lines) judge(t *testing.T, change func(in *Input)) *Result {
	t.Helper()
	path := filepath.Join(t.TempDir(), "access.log")
	if err := os.WriteFile(path, []byte(strings.Join(l, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(pqlog.New().Answer(context.Background(), path, 0, func() string { return "3.8.3" }))
	in := good()
	in.Count = &Count{}
	if err != nil || json.Unmarshal(raw, in.Count) != nil {
		t.Fatal(err, string(raw))
	}
	if change != nil {
		change(&in)
	}
	return Check(in, i18n.Null)
}

func TestVerdictsFromRealLogLines(t *testing.T) {
	pq := func(at time.Time) string { return logged(at, "web@file", hybrid) }
	plain := func(at time.Time) string { return logged(at, "web@file", "") }
	noCurve := func(at time.Time) string { return logged(at, "web@file", `"TLSVersion":"1.3"`) }
	bot := func(at time.Time) string {
		return strings.Replace(logged(at, "", `"TLSVersion":"1.2","TLSCurve":"X25519"`), "200", "404", 1)
	}
	with := func(curve string) func(time.Time) string {
		return func(at time.Time) string {
			return logged(at, "web@file", strings.Replace(hybrid, "X25519MLKEM768", curve, 1))
		}
	}
	one := func(at time.Time, router, tls string) lines { return lines{logged(at, router, tls)} }
	week := lines{}.on(8, 0, 40, pq)
	yesterday := now.AddDate(0, 0, -1)
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name, verdict string
		codes         string
		notes         string
		log           lines
		change        func(in *Input)
	}{
		{"nine full days", Ready, "", "", week, nil},
		{"seven days and 200 requests, the least there is", Ready, "", "", lines{}.on(6, 0, 29, pq), nil},
		{"seven days, 196 requests", CannotTell, "few", "", lines{}.on(6, 0, 28, pq), nil},
		{"six days", CannotTell, "short", "", lines{}.on(5, 0, 100, pq), nil},
		{"seven days with gaps", Ready, "", "", lines{}.on(50, 45, 40, pq).on(0, 0, 40, pq), nil},
		{"first and last line far apart, two days of traffic", CannotTell, "short", "", lines{}.on(30, 30, 300, pq).on(0, 0, 300, pq), nil},
		{"seven days longer ago than two months", CannotTell, "short stale few", "", lines{}.on(90, 70, 40, pq), nil},
		{"JSON since yesterday, common format before", CannotTell, "short", "older", lines{}.on(30, 2, 40, common).on(1, 0, 200, pq), nil},
		{"HTTPS since yesterday, HTTP before", CannotTell, "short", "", lines{}.on(30, 2, 40, plain).on(1, 0, 200, pq), nil},
		{"HTTPS stopped ten days ago, HTTP goes on", CannotTell, "stale", "", lines{}.on(20, 10, 40, pq).on(9, 0, 40, plain), nil},
		{"six days and one line with a date long ago", CannotTell, "short", "", append(one(old, "web@file", hybrid), lines{}.on(5, 0, 100, pq)...), nil},
		{"six days and one line with a date last week", CannotTell, "short", "", append(lines{}.on(5, 0, 100, pq), one(now.AddDate(0, 0, -7), "web@file", hybrid)...), nil},
		{"six days and ten lines from 1970", CannotTell, "short", "", append(lines{}.on(5, 0, 100, pq), slices.Repeat(one(time.Unix(9, 0), "web@file", hybrid), 10)...), nil},
		{"nine days and one line with a date long ago", Ready, "", "", append(one(old, "web@file", hybrid), week...), nil},
		{"nine days and one line from next year", Ready, "", "", append(slices.Clone(week), one(now.AddDate(1, 0, 0), "web@file", hybrid)...), nil},
		{"six days and a day in the future", CannotTell, "short", "", lines{}.on(5, 0, 100, pq).on(-3, -3, 100, pq), nil},
		{"stopped ten days ago, one line dated today", CannotTell, "stale", "", append(lines{}.on(20, 10, 40, pq), one(now, "web@file", hybrid)...), nil},
		{"stopped ten days ago, lines from the future", CannotTell, "stale", "", lines{}.on(20, 10, 40, pq).on(-3, -3, 100, pq), nil},
		{"stopped ten days ago, lines from later today", CannotTell, "stale", "", append(lines{}.on(20, 10, 40, pq), slices.Repeat(one(now.Add(3*time.Hour), "web@file", hybrid), 5)...), nil},
		{"no dates at all", CannotTell, "short stale few", "", slices.Repeat(lines{`{"RouterName":"web@file",` + hybrid + `}`}, 500), nil},
		{"one broken line", CannotTell, "broken", "", append(slices.Clone(week), `{"RouterName":"web@f`), nil},
		{"one broken line at the start", CannotTell, "broken", "", append(lines{"\x00\x00\x00"}, week...), nil},
		{"one line without curve, version and scheme", CannotTell, "unclear", "", append(slices.Clone(week), `{"RouterName":"web@file","StartUTC":"2027-01-19T10:00:00Z"}`), nil},
		{"one line without a curve, later", CannotTell, "without", "", append(slices.Clone(week), noCurve(now)), nil},
		{"one line without a curve in between", CannotTell, "without", "", slices.Insert(slices.Clone(week), 100, noCurve(yesterday)), nil},
		{"back to the common format this morning", CannotTell, "without", "", append(slices.Clone(week), common(now)), nil},
		{"Traefik updated nine days ago", Ready, "", "older", append(lines{}.on(40, 9, 40, noCurve), week...), nil},
		{"Traefik updated yesterday", CannotTell, "short", "older", lines{}.on(40, 2, 40, noCurve).on(1, 0, 200, pq), nil},
		{"Traefik updated and set back", CannotTell, "without", "", lines{}.on(8, 1, 40, pq).on(0, 0, 5, noCurve).on(0, 0, 40, pq), nil},
		{"one classic request", NotReady, "classic", "", append(slices.Clone(week), one(yesterday, "web@file", `"TLSVersion":"1.3","TLSCurve":"X25519"`)...), nil},
		{"one classic request with a wrong date", NotReady, "classic", "", append(slices.Clone(week), one(old, "web@file", `"TLSVersion":"1.3","TLSCurve":"X25519"`)...), nil},
		{"one RSA request, which has no curve", NotReady, "classic", "", append(one(now.AddDate(0, 0, -8), "web@file", `"TLSVersion":"1.2","TLSCipher":"TLS_RSA_WITH_AES_128_CBC_SHA"`), week...), nil},
		{"one classic request to a route that is gone", NotReady, "classic", "", append(slices.Clone(week), one(yesterday, "tv@docker", `"TLSVersion":"1.2","TLSCurve":"CurveP256"`)...), nil},
		{"an address like the old test of the way", NotReady, "classic", "", append(slices.Clone(week), strings.Replace(logged(yesterday, "web@file", `"TLSVersion":"1.3","TLSCurve":"X25519"`), "{", `{"RequestPath":"/api/post-quantum-only?way=1",`, 1)), nil},
		{"classic requests to no route", Ready, "", "no_route", slices.Clone(week).on(5, 0, 30, bot), nil},
		{"only requests to no route", CannotTell, "no_names short stale few quiet", "no_route", lines{}.on(8, 0, 50, bot), nil},
		{"classic request without a route name that was answered", NotReady, "classic", "", append(slices.Clone(week), one(yesterday, "", `"TLSVersion":"1.3","TLSCurve":"X25519"`)...), nil},
		{"the log leaves the names of the routes out", CannotTell, "no_names quiet", "", lines{}.on(8, 0, 40, func(at time.Time) string { return logged(at, "", hybrid) }), nil},
		{"an unknown curve", CannotTell, "other", "", append(slices.Clone(week), with("Future9000")(now)), nil},
		{"a client with only MLKEM1024, strict takes it", Ready, "", "", append(slices.Clone(week), with("MLKEM1024")(now)), nil},
		{"MLKEM1024 as a number", Ready, "", "", append(slices.Clone(week), with("CurveID(514)")(now)), nil},
		{"MLKEM1024 on a Traefik that does not take it", NotReady, "curve", "", append(slices.Clone(week), with("MLKEM1024")(now)), func(in *Input) { in.Version = "3.8.0" }},
		{"a client with the draft of ML-KEM", NotReady, "curve", "", append(slices.Clone(week), with("X25519Kyber768Draft00")(now)), nil},
		{"more names than the counter keeps", NotReady, "curve other", "", append(slices.Clone(week), strings.Split(strings.Repeat("x", 40), "")...).names(with), nil},
		{"a route with 19 requests", Unused, "quiet", "", append(slices.Clone(week), slices.Repeat(one(yesterday, "new@file", hybrid), 19)...), addRoute("new@file")},
		{"a route with 20 requests", Ready, "", "", append(slices.Clone(week), slices.Repeat(one(yesterday, "new@file", hybrid), 20)...), addRoute("new@file")},
		{"requests of b do not count for websecure-b", Unused, "quiet", "", week, addRoute("websecure-web@file")},
		{"static config not known", Ready, "", "static", week, func(in *Input) { in.StaticKnown = false }},
		{"filters in the static config", CannotTell, "filtered", "", week, func(in *Input) { in.Filtered = true }},
		{"a route is post-quantum only already", Ready, "", "strict", week, func(in *Input) {
			in.Profiles = []Profile{{Name: "default", Curves: []string{"X25519MLKEM768"}}}
		}},
	} {
		r := tc.log.judge(t, tc.change)
		notes := []string{}
		for _, n := range r.Notes {
			if notes = append(notes, n.Code); n.Text == "" || strings.Contains(n.Text, "%(") {
				t.Errorf("%s: note %+v", tc.name, n)
			}
		}
		if got := strings.Join(codes(r), " "); r.Result != tc.verdict || got != tc.codes || strings.Join(notes, " ") != tc.notes {
			t.Errorf("%s: %s, reasons %q, notes %q, %+v", tc.name, r.Result, got, notes, r.Period)
		}
	}
}

func (l lines) names(with func(string) func(time.Time) string) lines {
	for i, x := range l {
		if x == "x" {
			l[i] = with(fmt.Sprintf("MLKEM%d", i))(now)
		}
	}
	return l
}

func addRoute(name string) func(in *Input) {
	return func(in *Input) {
		in.Routers = append(in.Routers, Router{Name: name, Proto: "http", EntryPoints: []string{"websecure"}, TLS: true})
	}
}

func TestAnUnreadPartIsSaid(t *testing.T) {
	in := good()
	in.Count.Whole = false
	r := Check(in, i18n.Null)
	if r.Result != Ready || len(r.Notes) != 1 || r.Notes[0].Code != "part" || r.Notes[0].Since != r.Period.From || r.Period.From == "" {
		t.Errorf("%s %+v %+v", r.Result, r.Notes, r.Period)
	}
	in.Count.Days = days(0, 2, 500)
	if r := Check(in, i18n.Null); r.Result != CannotTell {
		t.Error("the unread part counts as days")
	}
	in = good()
	in.Count.Source = "lines"
	in.Count.Whole = false
	if r := Check(in, i18n.Null); len(r.Notes) != 0 || !slices.Equal(codes(r), []string{"old_agent"}) {
		t.Errorf("an older agent says it once: %+v %v", r.Notes, codes(r))
	}
}

func TestAnAgentWithoutTheNewNumbersIsNeverReady(t *testing.T) {
	in := good()
	in.Count = &Count{}
	if err := json.Unmarshal([]byte(`{"known":true,"source":"log","whole":true,"from":"2027-01-01T00:00:00Z","to":"2027-01-20T11:00:00Z","pq":5000,"routers":[{"router":"web@file","pq":5000}]}`), in.Count); err != nil {
		t.Fatal(err)
	}
	if r := Check(in, i18n.Null); r.Result != CannotTell {
		t.Errorf("%s %v", r.Result, codes(r))
	}
}

func TestRequestsToNoRouteAreShownOnTheirOwn(t *testing.T) {
	in := good()
	in.Count.Stray = Seen{Classic: 30, PQ: 4}
	in.Count.Classic, in.Count.PQ = 30, 5004
	in.Count.Curves[0].N, in.Count.Curves[0].Stray = 5004, 4
	in.Count.Routers = append(in.Count.Routers, Seen{EntryPoint: "websecure", Classic: 30, PQ: 4})
	r := Check(in, i18n.Null)
	if r.Result != Ready || r.Stray != (strayRow{34, 30}) || r.Period.Requests != 5000 || r.Period.Classic != 0 || len(r.Classic) != 0 {
		t.Errorf("%s %+v %+v %+v", r.Result, r.Stray, r.Period, r.Classic)
	}
}
