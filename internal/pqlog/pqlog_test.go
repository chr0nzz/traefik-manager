package pqlog

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func jsonLine(i int, router, entryPoint, curve string) string {
	m := map[string]any{"ClientHost": "203.0.113.9", "RequestMethod": "GET", "RequestPath": "/a\"b\\", "DownstreamStatus": 200, "RouterName": router, "entryPointName": entryPoint,
		"RequestScheme": "https", "TLSVersion": "1.3", "TLSCurve": curve, "request_X": "\"TLSCurve\":\"X25519\"", "StartUTC": time.Unix(1_800_000_000+int64(i), 5).UTC().Format(time.RFC3339Nano), "nested": map[string]any{"TLSCurve": "X25519", "l": []any{1, "]"}}}
	if curve == "" {
		delete(m, "TLSCurve")
	}
	if curve == "plain" {
		delete(m, "TLSCurve")
		delete(m, "TLSVersion")
		m["RequestScheme"] = "http"
	}
	b, _ := json.Marshal(m)
	return string(b)
}

type rig struct {
	t    *testing.T
	path string
	c    *Counter
}

func newRig(t *testing.T, text string) *rig {
	r := &rig{t: t, path: filepath.Join(t.TempDir(), "access.log"), c: New()}
	r.put(text)
	return r
}

func (r *rig) put(text string) {
	r.t.Helper()
	if err := os.WriteFile(r.path, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) add(text string) {
	r.t.Helper()
	f, err := os.OpenFile(r.path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		r.t.Fatal(err)
	}
	f.WriteString(text)
	f.Close()
}

func (r *rig) count(lines int64) *Report {
	r.t.Helper()
	rep, err := r.c.Count(context.Background(), r.path, lines)
	if err != nil {
		r.t.Fatal(err)
	}
	return rep
}

func (r *rig) wants(what string, pq, classic, without int64) *Report {
	r.t.Helper()
	rep := r.count(0)
	if rep.t.pq != pq || rep.t.classic != classic || rep.t.without != without {
		r.t.Errorf("%s: %+v, want %d %d %d", what, rep.t.counts, pq, classic, without)
	}
	return rep
}

const pqCurve = "X25519MLKEM768"

func TestTheNextCallReadsOnlyNewLines(t *testing.T) {
	r := newRig(t, jsonLine(0, "web@file", "websecure", pqCurve)+"\n"+jsonLine(1, "web@file", "websecure", "X25519")+"\n")
	r.wants("first", 1, 1, 0)
	next := jsonLine(2, "web@file", "websecure", pqCurve)
	r.add(next[:len(next)/2])
	r.wants("half a line", 1, 1, 0)
	r.add(next[len(next)/2:] + "\n")
	was := r.c.seen
	rep := r.wants("the other half", 2, 1, 0)
	if r.c.seen != was {
		t.Error("the file was read again")
	}
	if rep.Read != rep.Size || !rep.Whole || rep.Body()["from"] != "2027-01-15T08:00:00Z" || rep.Body()["to"] != "2027-01-15T08:00:02Z" {
		t.Errorf("%+v %v", rep, rep.Body())
	}
}

func TestRotationTruncationAndReplacement(t *testing.T) {
	line := func(i int, curve string) string { return jsonLine(i, "web@file", "websecure", curve) + "\n" }
	r := newRig(t, line(0, pqCurve)+line(1, pqCurve))
	r.wants("first", 2, 0, 0)
	os.Rename(r.path, r.path+".1")
	if _, err := r.c.Count(context.Background(), r.path, 0); !os.IsNotExist(err) {
		t.Errorf("between rename and create: %v", err)
	}
	r.put(line(2, "X25519"))
	r.wants("rotated", 0, 1, 0)
	r.put("")
	if rep := r.count(0).Judge(nil); rep.Reason != NoRequests || rep.Known() {
		t.Errorf("emptied: %+v", rep)
	}
	r.add(line(3, pqCurve))
	r.wants("after emptying", 1, 0, 0)
	r.put(line(4, "X25519") + line(5, "X25519") + line(6, "X25519"))
	r.wants("copied, emptied and longer than before", 0, 3, 0)
	other := r.path + ".new"
	os.WriteFile(other, []byte(line(4, "X25519")+line(5, "X25519")+line(6, "X25519")+line(7, pqCurve)), 0o644)
	os.Rename(other, r.path)
	r.wants("another file with the same start", 1, 3, 0)
	if _, err := r.c.Count(context.Background(), filepath.Dir(r.path), 0); err == nil {
		t.Error("a folder was counted")
	}
}

func TestLongAndBrokenLines(t *testing.T) {
	good := jsonLine(0, "web@file", "websecure", pqCurve) + "\n"
	for _, size := range []int{5000, 8192, 20000, 100000} {
		for _, at := range []string{"start", "middle", "end"} {
			long := `{"RequestPath":"` + strings.Repeat("a", size) + `","TLSCurve":"X25519"}` + "\n"
			text := map[string]string{"start": long + good, "middle": good + long + good, "end": good + long}[at]
			r := newRig(t, text)
			r.c.window = 4096
			want := int64(strings.Count(text, pqCurve))
			rep := r.wants(fmt.Sprintf("%d at the %s", size, at), want, 0, 0)
			if rep.t.broken != 1 || !rep.Whole {
				t.Errorf("%d at the %s: broken %d, whole %v", size, at, rep.t.broken, rep.Whole)
			}
			r.add(long[:len(long)-10])
			r.wants("a long half line", want, 0, 0)
			r.add(long[len(long)-10:] + good)
			if rep = r.wants("after it", want+1, 0, 0); rep.t.broken != 2 {
				t.Errorf("broken %d", rep.t.broken)
			}
		}
	}
	bad := `{"TLSCurve":"X25519","RouterName":` + "\n" + `{"TLSCurve":"X25519"} x` + "\n" + `{"TLSCurve":"X25519"` + "\n" + `{"a":}` + "\n" + `{` + "\n" + `{"a"` + "\n" + `{"a":"b\"}` + "\n" + "\x00\xff\n{\"a\":[{}\n\n   \n"
	if rep := newRig(t, bad+good).wants("broken JSON", 1, 0, 0); rep.t.broken != 9 {
		t.Errorf("broken %d", rep.t.broken)
	}
}

func slowly(lines []string) (n counts, broken, plain int64) {
	for _, l := range lines {
		var m map[string]any
		if json.Unmarshal([]byte(l), &m) != nil {
			broken++
			continue
		}
		c, _ := m["TLSCurve"].(string)
		if c == "" && m["RequestScheme"] == "http" {
			plain++
			continue
		}
		n.add(kindOf(c), c != "")
	}
	return n, broken, plain
}

func TestAnyWindowGivesTheSameCount(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	for round := range 300 {
		var lines []string
		for i := range rnd.IntN(60) {
			curve := []string{pqCurve, "X25519", "", "plain", "CurveID(9999)", "SecP256r1MLKEM768"}[rnd.IntN(6)]
			line := jsonLine(i, fmt.Sprintf("r%d@file", rnd.IntN(5)), "websecure", curve)
			if rnd.IntN(8) == 0 {
				line = line[:rnd.IntN(len(line)-1)+1]
			}
			lines = append(lines, line)
		}
		r := newRig(t, "")
		r.c.window = int64(700 + rnd.IntN(3000))
		for from := 0; from < len(lines); {
			to := from + 1 + rnd.IntN(len(lines)-from)
			r.add(strings.Join(lines[from:to], "\n") + "\n")
			from = to
			want, broken, plain := slowly(lines[:to])
			rep := r.count(0)
			if rep.t.counts != want || rep.t.broken != broken || rep.t.plain != plain || !rep.Whole {
				t.Fatalf("round %d after %d lines: %+v broken %d plain %d, want %+v %d %d", round, to, rep.t.counts, rep.t.broken, rep.t.plain, want, broken, plain)
			}
			last := lines[:to][max(0, to-7):]
			if want, _, _ := slowly(last); r.count(7).t.counts != want {
				t.Fatalf("round %d, last 7 of %d", round, to)
			}
		}
	}
}

func TestLimitsStopAndSaySo(t *testing.T) {
	var b strings.Builder
	for i := range 2000 {
		b.WriteString(jsonLine(i, "web@file", "websecure", pqCurve) + "\n")
	}
	r := newRig(t, b.String())
	r.c.window, r.c.bytes = 4096, 100_000
	rep := r.count(0)
	if rep.Stopped != StoppedBySize || rep.Whole || rep.Read < 90_000 || rep.Read > 110_000 || rep.Body()["to"] != "2027-01-15T08:33:19Z" {
		t.Errorf("%+v", rep.Body())
	}
	was := rep.t.pq
	r.add(jsonLine(2000, "web@file", "websecure", pqCurve) + "\n")
	if rep = r.count(0); rep.t.pq != was+1 || rep.Stopped != StoppedBySize {
		t.Errorf("then %d after %d", rep.t.pq, was)
	}
	r.add(b.String())
	if rep = r.count(0); rep.Read > 110_000 || rep.t.pq > was+5 {
		t.Errorf("more new lines than the limit: %+v", rep.Body())
	}
	r = newRig(t, b.String())
	r.c.window, r.c.time = 4096, 0
	if rep = r.count(0); rep.Stopped != StoppedByTime || rep.t.pq == 0 || rep.t.pq > 20 {
		t.Errorf("time: %+v", rep.Body())
	}
}

func TestTwoCallersGetTheSameCount(t *testing.T) {
	r := newRig(t, strings.Repeat(jsonLine(0, "web@file", "websecure", pqCurve)+"\n", 500))
	var all sync.WaitGroup
	for range 20 {
		all.Go(func() {
			if rep, err := r.c.Count(context.Background(), r.path, 0); err != nil || rep.t.pq != 500 {
				t.Errorf("%v %+v", err, rep)
			}
		})
	}
	all.Wait()
	r.c.turn <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := r.c.Count(ctx, r.path, 0); err != context.DeadlineExceeded {
		t.Errorf("waiting ends with the caller: %v", err)
	}
}

func TestReasons(t *testing.T) {
	clf := `203.0.113.9 - - [15/Jan/2027:08:00:00 +0000] "GET / HTTP/2.0" 200 1 "-" "-" 1 "web@file" "http://a" 1ms` + "\n"
	tls := jsonLine(0, "web@file", "websecure", "") + "\n"
	for _, tc := range []struct{ name, text, version, reason string }{
		{"empty", "", "", NoRequests}, {"common format", clf, "3.8.3", NotJSON}, {"no TLS", jsonLine(0, "web@file", "web", "plain") + "\n", "3.8.3", NoTLS},
		{"old Traefik", tls, "v3.8.2", TooOld}, {"dropped field", tls, "3.8.3", NoField}, {"unknown Traefik", tls, "", NoField}, {"everything dropped", `{"DownstreamStatus":200}` + "\n", "3.8.3", NoField},
		{"other text", "hello\n", "3.8.3", NotJSON}, {"after a change of the format", clf + jsonLine(0, "web@file", "websecure", pqCurve) + "\n", "3.8.3", ""},
		{"after an update", tls + jsonLine(0, "web@file", "websecure", "X25519") + "\n", "3.8.3", ""},
	} {
		rep := newRig(t, tc.text).count(0).Judge(func() string { return tc.version })
		if rep.Reason != tc.reason || rep.Known() != (tc.reason == "") {
			t.Errorf("%s: %q, known %v", tc.name, rep.Reason, rep.Known())
		}
	}
	if _, err := New().Count(context.Background(), filepath.Join(t.TempDir(), "none"), 0); !os.IsNotExist(err) {
		t.Error(err)
	}
	r := newRig(t, tls)
	os.Chmod(r.path, 0)
	if _, err := r.c.Count(context.Background(), r.path, 0); os.Geteuid() != 0 && !os.IsPermission(err) {
		t.Errorf("%v %v", err, fs.ErrPermission)
	}
}

func TestConflictedRoutersCountForTheRealOne(t *testing.T) {
	r := newRig(t, jsonLine(0, "websecure-conflicted-web@file", "websecure", "X25519")+"\n"+jsonLine(1, "web@file", "websecure", pqCurve)+"\n"+jsonLine(2, "websecure-conflicted-web@file", "other", pqCurve)+"\n")
	got := map[string]string{}
	for _, x := range r.count(0).t.shownRows() {
		got[x.entryPoint+" "+x.router] = fmt.Sprint(x.pq, x.classic, x.conflicted)
	}
	if want := map[string]string{"websecure web@file": "1 1 1", "other websecure-conflicted-web@file": "1 0 0"}; !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
}

func TestStrangersCannotGrowTheAnswer(t *testing.T) {
	var b strings.Builder
	for i := range 3 * maxRows {
		b.WriteString(jsonLine(i, fmt.Sprintf("<img src=x>%d\u202e\n@file", i), "websecure", pqCurve) + "\n")
	}
	b.WriteString(jsonLine(0, strings.Repeat("x", 5000), "websecure", "X25519") + "\n")
	for i := range 500 {
		b.WriteString(jsonLine(i, "web@file", "websecure", fmt.Sprintf("NewCurve%d", i)) + "\n")
	}
	body := newRig(t, b.String()).count(0).Body()
	raw, _ := json.Marshal(body)
	rest := body["rest"].(map[string]any)
	if len(body["routers"].([]any)) != maxRows || len(body["curves"].([]any)) != maxCurve || rest["classic"] != int64(1) || rest["pq"].(int64) < maxRows || body["other"] != int64(500) || len(raw) > 300_000 {
		t.Errorf("%d rows, %d curves, rest %v, %d bytes", len(body["routers"].([]any)), len(body["curves"].([]any)), rest, len(raw))
	}
	for _, secret := range []string{"203.0.113.9", "/a", "request_X", "GET"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("%s left the count", secret)
		}
	}
}

func TestKindsOfCurves(t *testing.T) {
	for name, want := range map[string]kind{"X25519": classic, "CurveP256": classic, "CurveID(4588)": postQuantum, "CurveID(25497)": postQuantum, "CurveID(30)": classic, "CurveID(256)": classic,
		"CurveID(64000)": unknownKind, "CurveID(x)": unknownKind, "X25519MLKEM768": postQuantum, "SomethingNew": unknownKind, "": unknownKind, "MLKEM1024": postQuantum} {
		if got := kindOf(name); got != want {
			t.Errorf("%s: %d", name, got)
		}
	}
}

func BenchmarkCount(b *testing.B) {
	path := filepath.Join(b.TempDir(), "access.log")
	f, _ := os.Create(path)
	for i := range 100_000 {
		f.WriteString(jsonLine(i, fmt.Sprintf("r%d@file", i%200), "websecure", pqCurve) + "\n")
	}
	st, _ := f.Stat()
	f.Close()
	b.SetBytes(st.Size())
	b.ReportAllocs()
	for b.Loop() {
		if _, err := New().Count(context.Background(), path, 0); err != nil {
			b.Fatal(err)
		}
	}
}

func TestTheLastLinesDoNotHoldTheWholeCount(t *testing.T) {
	r := newRig(t, jsonLine(0, "web@file", "websecure", pqCurve)+"\n"+strings.Repeat("x", 400_000)+"\n"+strings.Repeat(jsonLine(1, "web@file", "websecure", "X25519")+"\n", 5))
	r.c.ready()
	r.c.lineTurn <- struct{}{}
	r.wants("while lines are read", 1, 5, 0)
	<-r.c.lineTurn
	r.c.turn <- struct{}{}
	if rep := r.count(3); rep.t.classic != 3 {
		t.Errorf("while the whole log is read: %+v", rep.t.counts)
	}
	<-r.c.turn
	kept := r.c.last
	if r.count(3); r.c.last != kept {
		t.Error("the same lines were read again")
	}
	r.add(jsonLine(2, "web@file", "websecure", pqCurve) + "\n")
	if rep := r.count(3); rep.t.pq != 1 || rep.t.classic != 2 {
		t.Errorf("after a new line: %+v", rep.t.counts)
	}
	r.c.window, r.c.lineBytes = 4096, 100_000
	if rep := r.count(1000); rep.Stopped != StoppedBySize || rep.Read > 120_000 || rep.t.classic != 5 {
		t.Errorf("long lines: %+v", rep.Body())
	}
}

func TestTheTimeLimitHoldsInsideALongLine(t *testing.T) {
	good := jsonLine(0, "web@file", "websecure", pqCurve) + "\n"
	r := newRig(t, good)
	r.c.window = 1024
	r.wants("first", 1, 0, 0)
	r.add(strings.Repeat("x", 300_000))
	r.c.time = 0
	was := r.c.seen.end
	r.count(0)
	if read := r.c.seen.end - was; read > 4096 || !r.c.seen.skipping {
		t.Errorf("%d bytes read past the limit", read)
	}
	r.c.time = time.Minute
	r.add("\n" + good)
	r.wants("then it goes on", 2, 0, 0)
	r = newRig(t, good+strings.Repeat("x", 300_000))
	r.c.window, r.c.time = 1024, 0
	if rep := r.count(0); rep.Stopped != StoppedByTime {
		t.Errorf("from the end: %+v", rep.Body())
	}
}

func TestAskedLines(t *testing.T) {
	for raw, want := range map[string]int64{"5": 5, " 7 ": 7, "+5": 5, "50000": 50000, "50001": 50000, "99999999999999999999": 50000, "0": 0, "-1": 0, "x": 0, "": 0, "1.5": 0, "-99999999999999999999": 0} {
		if got, ok := AskedLines(raw, 50000); got != want || ok != (want > 0) {
			t.Errorf("%q: %d %v", raw, got, ok)
		}
	}
}

func TestTheOrderOfTheLinesSurvivesTheWindows(t *testing.T) {
	line := map[byte]string{
		'c': `{"RouterName":"a@file","RequestScheme":"https","TLSVersion":"1.3","TLSCurve":"X25519MLKEM768","StartUTC":"2027-01-15T08:00:00Z"}`,
		'w': `{"RouterName":"a@file","RequestScheme":"https","TLSVersion":"1.3","StartUTC":"2027-01-15T08:00:00Z"}`,
		'f': `1.2.3.4 - - [15/Jan/2027:08:00:00 +0000] "GET / HTTP/1.1" 200 1 "-" "-" 1 "a@file" "-" 1ms`,
		'p': `{"RouterName":"a@file","RequestScheme":"http","StartUTC":"2027-01-15T08:00:00Z"}`,
		's': `{"RequestScheme":"https","TLSVersion":"1.3","DownstreamStatus":404,"StartUTC":"2027-01-15T08:00:00Z"}`,
	}
	rnd := rand.New(rand.NewPCG(7, 7))
	for range 300 {
		order := ""
		for range 1 + rnd.IntN(30) {
			order += string("cwfps"[rnd.IntN(5)])
		}
		older, later, seen := int64(0), int64(0), false
		var text strings.Builder
		all := NewLines()
		for _, k := range []byte(order) {
			text.WriteString(line[k] + "\n")
			all.Add([]byte(line[k]))
			switch {
			case k == 'c':
				seen = true
			case (k == 'w' || k == 'f') && seen:
				later++
			case k == 'w' || k == 'f':
				older++
			}
		}
		path := filepath.Join(t.TempDir(), "access.log")
		if err := os.WriteFile(path, []byte(text.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		c := New()
		c.window = 300
		rep, err := c.Count(context.Background(), path, 0)
		if err != nil {
			t.Fatal(err)
		}
		for name, b := range map[string]map[string]any{"windows": rep.Body(), "lines": all.Report().Body()} {
			if b["older"] != older || b["later"] != later || b["known"] != seen {
				t.Fatalf("%s %s: %v older, %v later, want %d and %d", name, order, b["older"], b["later"], older, later)
			}
		}
	}
}

func TestTheDaysStayFew(t *testing.T) {
	c := newTally()
	for i := range 5000 {
		at := time.Unix(int64(i)*aDay+5, 0).UTC().Format(time.RFC3339)
		for range 2 {
			c.line([]byte(`{"RouterName":"a","TLSCurve":"X25519","StartUTC":"` + at + `"}`))
		}
	}
	c.line([]byte(`{"RouterName":"a","TLSCurve":"X25519","StartUTC":"1970-01-02T00:00:00Z"}`))
	shown := c.shownDays()
	last := shown[len(shown)-1].(map[string]any)
	if len(c.days) != maxDays || len(shown) != shownDays || last["day"] != "1983-09-09" || last["classic"] != int64(2) || c.classic != 10001 {
		t.Errorf("%d days, %d shown, %v, %d", len(c.days), len(shown), last, c.classic)
	}
}

func TestRotatedFilesNextToTheLog(t *testing.T) {
	for name, want := range map[string]bool{"access.log.1": true, "access.log.2.gz": true, "access.log-20270101": true, "access.log-2027-01-01.gz": true, "access.log.bak": false, "access.log.": false, "access.logs1": false, "traefik.log.1": false, "other": false} {
		dir := t.TempDir()
		for _, n := range []string{"access.log", name} {
			if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got := New().Answer(context.Background(), filepath.Join(dir, "access.log"), 0, func() string { return "" })["rotated"]; got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
