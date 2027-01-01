package routes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func pqTestEnv(t *testing.T, texts ...string) (*EditEnv, []string) {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for i, text := range texts {
		path := filepath.Join(dir, string(rune('a'+i))+".yml")
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	return &EditEnv{Raw: &RawEnv{Paths: paths, BackupDir: filepath.Join(dir, "backups"), Budget: NewBudget()}, Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}, paths
}

func readAll(paths []string) string {
	var b strings.Builder
	for _, p := range paths {
		raw, _ := os.ReadFile(p)
		b.WriteString(filepath.Base(p) + "\n" + string(raw))
	}
	return b.String()
}

const (
	pqDefaultFile = "tls: {options: {default: {sniStrict: true}}}\nhttp: {routers: {c: {rule: r, service: s, tls: {}}}}\n"
	pqRouteFile   = "http: {routers: {tm: {rule: r, service: s, tls: {}}}}\n"
	pqRouteFile2  = "http: {routers: {tm2: {rule: r, service: s, tls: {}}}}\n"
)

func pqRun(t *testing.T, env *EditEnv, in PQOnlyInput) *PQOnlyPlan {
	t.Helper()
	res, plan, err := PQOnly(env, in)
	if err != nil || res.Status != 200 {
		t.Fatalf("%s: %v %+v", in.Do, err, res)
	}
	if err := res.Apply(); err != nil {
		t.Fatal(err)
	}
	if res.SaveLedger {
		env.Ledger = res.LedgerAfter
	}
	return plan
}

var pq768 = []string{"X25519MLKEM768"}

func pqIn(do string, paths []string, more func(in *PQOnlyInput)) PQOnlyInput {
	in := PQOnlyInput{Do: do, Names: pq768, Read: paths, Now: 1000, Until: 1060}
	if more != nil {
		more(&in)
	}
	return in
}

func pqCode(t *testing.T, env *EditEnv, in PQOnlyInput) any {
	t.Helper()
	res, _, err := PQOnly(env, in)
	if err != nil {
		return err.Error()
	}
	if res.Status == 200 {
		return nil
	}
	if res.Writes() {
		t.Errorf("%s was refused and carries writes", in.Do)
	}
	return res.Body["code"]
}

func TestEveryStepAndBack(t *testing.T) {
	env, paths := pqTestEnv(t, pqDefaultFile, pqRouteFile, pqRouteFile2)
	before := readAll(paths)
	choice := func(in *PQOnlyInput) {
		in.Tm, in.TmAll, in.Hosts, in.Open = []string{"tm"}, []string{"tm@file"}, []string{"tm.invalid"}, []string{"tm2"}
	}
	if got := pqCode(t, env, pqIn(PQStrict, paths, choice)); got != PQNotPrepared {
		t.Fatalf("strict before the sites are ready: %v", got)
	}
	_, look, _ := PQOnly(env, pqIn(PQLook, paths, choice))
	if readAll(paths) != before || !look.Next || len(look.Changes) != 3 {
		t.Fatalf("looking: %+v", look)
	}
	res, _, _ := PQOnly(env, pqIn(PQPrepare, paths, choice))
	if len(res.writes) != 2 || res.writes[0].path != paths[1] || !strings.Contains(string(res.writes[0].data), "compatible:") {
		t.Fatalf("the profile comes first, in the file of the route of TM: %+v", res)
	}
	ready := pqRun(t, env, pqIn(PQPrepare, paths, choice))
	prepared := readAll(paths)
	if ready.Print() != look.Print() || strings.Count(prepared, "options: compatible") != 2 || strings.Contains(prepared, "VersionTLS13") || !NoteOf(env.Ledger, "").Wait {
		t.Fatalf("%s", prepared)
	}
	half := env.Ledger
	pqRun(t, env, pqIn(PQOff, paths, nil))
	if left := NoteOf(env.Ledger, ""); left.Wait || strings.Join(left.Sites, " ") != "tm2" || readAll(paths) != prepared {
		t.Errorf("left off in the middle: %+v", left)
	}
	env.Ledger = half
	on := pqRun(t, env, pqIn(PQStrict, paths, choice))
	note, strict := NoteOf(env.Ledger, ""), readAll(paths)
	if on.Print() != look.Print() || !strings.Contains(strict, "VersionTLS13") || note.Until != 1060 || note.Wait || Waiting(env.Ledger)[""] != 1060 {
		t.Fatalf("%+v\n%s", note, strict)
	}
	for _, do := range []string{PQPrepare, PQStrict, PQLook} {
		if got := pqCode(t, env, pqIn(do, paths, choice)); got != PQWaiting {
			t.Errorf("%s while the last one waits: %v", do, got)
		}
	}
	waiting := env.Ledger
	pqRun(t, env, pqIn(PQBack, paths, func(in *PQOnlyInput) { in.Auto = true }))
	if note = NoteOf(env.Ledger, ""); readAll(paths) != prepared || note.Until != 0 || note.Went != WentAuto {
		t.Errorf("went back: %+v\n%s", note, readAll(paths))
	}
	pqRun(t, env, pqIn(PQStrict, paths, choice))
	if got := pqCode(t, env, pqIn(PQConfirm, paths, func(in *PQOnlyInput) { in.Now = 1060 })); got != PQTooLate {
		t.Errorf("too late: %v", got)
	}
	pqRun(t, env, pqIn(PQMore, paths, func(in *PQOnlyInput) { in.Until = 1300 }))
	pqRun(t, env, pqIn(PQMore, paths, func(in *PQOnlyInput) { in.Until = 9999 }))
	if note = NoteOf(env.Ledger, ""); note.Until != 1300 || !note.More {
		t.Errorf("more time once: %+v", note)
	}
	pqRun(t, env, pqIn(PQConfirm, paths, nil))
	if note = NoteOf(env.Ledger, ""); note.Until != 0 || readAll(paths) != strict || strings.Join(note.Sites, " ") != "tm2" || strings.Join(WayRoutes(env.Ledger, ""), " ") != "tm" {
		t.Errorf("confirmed: %+v", note)
	}
	for _, do := range []string{PQBack, PQConfirm, PQMore} {
		if got := pqCode(t, env, pqIn(do, paths, nil)); got != PQTooLate || readAll(paths) != strict {
			t.Errorf("%s after somebody else confirmed: %v", do, got)
		}
	}
	env.Ledger = waiting
	pqRun(t, env, pqIn(PQOff, paths, nil))
	if note = NoteOf(env.Ledger, ""); readAll(paths) != prepared || note.Until != 0 || strings.Join(note.Sites, " ") != "tm2" {
		t.Errorf("turned off: %+v\n%s", note, readAll(paths))
	}
	pqRun(t, env, pqIn(PQUnkeep, paths, nil))
	if now := readAll(paths); strings.Join(strings.Fields(now), "") != strings.Join(strings.Fields(before), "") || len(env.Ledger) != 0 {
		t.Errorf("cleaned up: %v\n%s", env.Ledger, now)
	}
}

func TestAProfileOfTheUserComesBack(t *testing.T) {
	const text = "http: {routers: {tm: {rule: r, service: s, tls: {options: compatible}}, film: {rule: f, service: s, tls: {options: lax, certResolver: le}}}}\n" +
		"tls: {options: {default: {minVersion: VersionTLS13, curvePreferences: [X25519MLKEM768]}, lax: {minVersion: VersionTLS12}, compatible: {minVersion: VersionTLS12}}}\n"
	env, paths := pqTestEnv(t, text)
	out := func(in *PQOnlyInput) { in.TmAll, in.Close = []string{"tm@file"}, []string{"film"} }
	back := func(in *PQOnlyInput) { in.TmAll, in.Open = []string{"tm@file"}, []string{"film"} }
	plan := pqRun(t, env, pqIn(PQStrict, paths, out))
	if now := readAll(paths); plan.State != PQForeign || strings.Contains(now, "options: lax") || !strings.Contains(now, "certResolver: le") || !strings.Contains(now, "lax: {minVersion") {
		t.Fatalf("%s\n%s", plan.State, now)
	}
	pqRun(t, env, pqIn(PQBack, paths, nil))
	if now := readAll(paths); !strings.Contains(now, "options: lax") {
		t.Fatalf("back: %s", now)
	}
	pqRun(t, env, pqIn(PQStrict, paths, out))
	pqRun(t, env, pqIn(PQConfirm, paths, nil))
	plan = pqRun(t, env, pqIn(PQPrepare, paths, back))
	if now := readAll(paths); plan.Next || !strings.Contains(now, "options: lax") || NoteOf(env.Ledger, "").Wait {
		t.Errorf("open again needs no countdown and gets its own profile: %+v\n%s", plan, now)
	}
	pqRun(t, env, pqIn(PQStrict, paths, out))
	pqRun(t, env, pqIn(PQConfirm, paths, nil))
	os.WriteFile(paths[0], []byte(strings.Replace(readAll(paths)[len("a.yml\n"):], "lax: {minVersion: VersionTLS12}, ", "", 1)), 0o644)
	pqRun(t, env, pqIn(PQPrepare, paths, back))
	if now := readAll(paths); strings.Count(now, "options: compatible") != 2 {
		t.Errorf("the old profile is gone: %s", now)
	}
}

func TestGoingBackLeavesWhatSomebodyChanged(t *testing.T) {
	for name, tc := range map[string]struct {
		edit    func(s string) string
		changed bool
		want    string
	}{
		"something else":      {func(s string) string { return s + "# later\n" }, false, "# later"},
		"the profile by hand": {func(s string) string { return strings.Replace(s, "VersionTLS13", "VersionTLS12", 1) }, true, "MLKEM768"},
		"already taken back": {func(s string) string {
			return strings.NewReplacer("minVersion: VersionTLS13", "", "curvePreferences:", "", "- X25519MLKEM768", "").Replace(s)
		}, false, "sniStrict"},
		"the site by hand": {func(s string) string {
			return strings.Replace(s, "film: {rule: f, service: s, tls: {}}", "film: {rule: f, service: s, tls: {options: lax}}", 1)
		}, true, "options: lax"},
		"the site was deleted": {func(s string) string { return strings.Replace(s, ", film: {rule: f, service: s, tls: {}}", "", 1) }, true, "tm:"},
	} {
		env, paths := pqTestEnv(t, "http: {routers: {tm: {rule: r, service: s, tls: {options: compatible}}, film: {rule: f, service: s, tls: {options: compatible}}}}\ntls:\n  options:\n    lax: {}\n    compatible: {minVersion: VersionTLS12}\n    default:\n      sniStrict: true\n")
		pqRun(t, env, pqIn(PQStrict, paths, func(in *PQOnlyInput) { in.Close = []string{"film"} }))
		raw, _ := os.ReadFile(paths[0])
		edited := tc.edit(string(raw))
		if edited == string(raw) {
			t.Fatalf("%s changes nothing:\n%s", name, raw)
		}
		os.WriteFile(paths[0], []byte(edited), 0o644)
		plan := pqRun(t, env, pqIn(PQBack, paths, func(in *PQOnlyInput) { in.Auto = true }))
		note, now := NoteOf(env.Ledger, ""), readAll(paths)
		if plan.Changed != tc.changed || (note.Went == WentChanged) != tc.changed || note.Until != 0 || !strings.Contains(now, tc.want) || !tc.changed && strings.Contains(now, "VersionTLS13") {
			t.Errorf("%s: %+v %+v\n%s", name, plan.Changed, note, now)
		}
	}
}

func TestStoppedInTheMiddle(t *testing.T) {
	choice := func(in *PQOnlyInput) { in.Tm, in.Open = []string{"tm"}, []string{"c", "tm2"} }
	env, paths := pqTestEnv(t, pqDefaultFile, pqRouteFile, pqRouteFile2)
	before := readAll(paths)
	for i := range 3 {
		res, _, _ := PQOnly(env, pqIn(PQPrepare, paths, choice))
		held := res.writes[i].path
		os.Rename(held, held+".old")
		os.Mkdir(held, 0o755)
		if err := res.Apply(); err == nil {
			t.Errorf("write %d did not fail", i)
		}
		os.Remove(held)
		os.Rename(held+".old", held)
		if now := readAll(paths); now != before {
			t.Errorf("write %d failed and left\n%s", i, now)
		}
	}
	res, _, _ := PQOnly(env, pqIn(PQPrepare, paths, choice))
	env.Ledger = res.LedgerAfter
	os.WriteFile(res.writes[0].path, res.writes[0].data, 0o644)
	if text := readAll(paths); strings.Count(text, "compatible:") != 1 || !NoteOf(env.Ledger, "").Wait {
		t.Fatalf("%s", text)
	}
	pqRun(t, env, pqIn(PQPrepare, paths, choice))
	if text := readAll(paths); strings.Count(text, "options: compatible") != 3 || strings.Count(text, "compatible:") != 1 {
		t.Errorf("a second try finishes it:\n%s", text)
	}
	prepared := readAll(paths)
	res, _, _ = PQOnly(env, pqIn(PQStrict, paths, func(in *PQOnlyInput) { in.Tm, in.Open, in.Close = []string{"tm"}, []string{"c"}, []string{"tm2"} }))
	if !res.LedgerFirst || len(res.writes) != 2 {
		t.Fatalf("the deadline is noted before the files: %+v", res)
	}
	for written := 0; written <= 2; written++ {
		env.Ledger = res.LedgerAfter
		for _, w := range res.writes[:written] {
			os.WriteFile(w.path, w.data, 0o644)
		}
		if plan := pqRun(t, env, pqIn(PQBack, paths, nil)); plan.Changed || readAll(paths) != prepared && strings.Join(strings.Fields(readAll(paths)), "") != strings.Join(strings.Fields(prepared), "") {
			t.Errorf("stopped after %d files: %v\n%s", written, plan.Changed, readAll(paths))
		}
	}
}

func TestOnlyFilesTraefikReads(t *testing.T) {
	env, paths := pqTestEnv(t, pqDefaultFile, pqRouteFile, "tls: {options: {compatible: {}}}\n")
	choice := func(in *PQOnlyInput) { in.Tm = []string{"tm"} }
	for name, read := range map[string][]string{"none": nil, "not the one with default": paths[1:]} {
		if got := pqCode(t, env, pqIn(PQPrepare, read, choice)); got != PQNoFile {
			t.Errorf("%s: %v", name, got)
		}
	}
	beside := pqRun(t, env, pqIn(PQPrepare, paths[:2], choice))
	if text := readAll(paths); beside.Profile != OpenProfile || beside.Instead == nil || !strings.Contains(text, "options: tm-compatible") || !strings.Contains(text, "options: {compatible: {}}") {
		t.Errorf("a profile Traefik may not read is left alone: %s", text)
	}
	env, paths = pqTestEnv(t, pqRouteFile, pqRouteFile2)
	plan := pqRun(t, env, pqIn(PQPrepare, paths[1:], func(in *PQOnlyInput) { in.Open = []string{"tm2"} }))
	if text := readAll(paths); plan.File != "b.yml" || !strings.Contains(text[strings.Index(text, "b.yml"):], "compatible:") {
		t.Errorf("%s: %s", plan.File, text)
	}
}

func TestKeysInAnotherCase(t *testing.T) {
	env, paths := pqTestEnv(t, "tls:\n  options:\n    default:\n      minversion: VersionTLS12\n      CurvePreferences: [X25519]\n")
	pqRun(t, env, pqIn(PQStrict, paths, nil))
	if text := readAll(paths); !strings.Contains(text, "minversion: VersionTLS13") || strings.Contains(text, "minVersion") || strings.Contains(text, "curvePreferences") || strings.Contains(text, "- X25519\n") {
		t.Fatalf("%s", text)
	}
	pqRun(t, env, pqIn(PQOff, paths, nil))
	if text := readAll(paths); !strings.Contains(text, "minversion: VersionTLS12") || !strings.Contains(text, "X25519") || strings.Contains(text, "MLKEM") {
		t.Errorf("%s", text)
	}
	for _, text := range []string{"tls: {options: {default: {minversion: a, minVersion: b}}}\n", "TLS: {options: {default: {}}}\n", "tls: {Options: {default: {}}}\n"} {
		env, paths := pqTestEnv(t, text)
		if got := pqCode(t, env, pqIn(PQStrict, paths, nil)); got == nil || readAll(paths) != "a.yml\n"+text {
			t.Errorf("%s: %v", text, got)
		}
	}
}

func TestWithoutTheNote(t *testing.T) {
	env, paths := pqTestEnv(t, "tls: {options: {default: {sniStrict: true, minVersion: VersionTLS13, curvePreferences: [X25519MLKEM768]}}}\n", "http: {routers: {tm: {rule: r, service: s, tls: {options: tm-compatible}}}}\ntls: {options: {tm-compatible: {sniStrict: true}}}\n")
	for _, do := range []string{PQOff, PQUnkeep} {
		if got := pqCode(t, env, pqIn(do, paths, nil)); got != PQNeedsForm {
			t.Errorf("%s does not ask: %v", do, got)
		}
		pqRun(t, env, pqIn(do, paths, func(in *PQOnlyInput) { in.Force = true }))
	}
	if text := readAll(paths); strings.Contains(text, "VersionTLS13") || strings.Contains(text, "tm-compatible") || !strings.Contains(text, "sniStrict: true") {
		t.Errorf("something stays: %s", text)
	}
}

func TestTheOpenProfileMadeLateIsStillOpen(t *testing.T) {
	env, paths := pqTestEnv(t, "tls: {options: {default: {minVersion: VersionTLS12, clientAuth: {clientAuthType: RequireAnyClientCert}}}}\n", pqRouteFile)
	pqRun(t, env, pqIn(PQStrict, paths, nil))
	pqRun(t, env, pqIn(PQConfirm, paths, nil))
	pqRun(t, env, pqIn(PQPrepare, paths, func(in *PQOnlyInput) { in.Open = []string{"tm"} }))
	text := readAll(paths)
	open := text[strings.Index(text, "compatible:"):]
	if strings.Contains(open, "MLKEM") || !strings.Contains(open, "VersionTLS12") || !strings.Contains(open, "RequireAnyClientCert") {
		t.Errorf("%s", text)
	}
}

func TestARefusedChangeCarriesNoWrites(t *testing.T) {
	for _, text := range []string{"tls:\n  options:\n    default: &o {minVersion: VersionTLS12}\n    x: *o\n", "tls: {options: {default: x}}\n"} {
		env, paths := pqTestEnv(t, text, pqRouteFile)
		if got := pqCode(t, env, pqIn(PQStrict, paths, nil)); got == nil || !strings.Contains(readAll(paths), text) {
			t.Errorf("%s: %v", text, got)
		}
	}
}

func TestOldNotesAreUnderstood(t *testing.T) {
	const strict = "http: {routers: {tm: {rule: r, service: s, tls: {options: compatible}}}}\ntls: {options: {compatible: {minVersion: VersionTLS12}, default: {minVersion: VersionTLS13, curvePreferences: [X25519MLKEM768], sniStrict: true}}}\n"
	base := yamlrt.Map{{Key: "kind", Value: PQOnlyKind}, {Key: "file", Value: "a.yml"}, {Key: "made", Value: false}, {Key: "names", Value: []any{"X25519MLKEM768"}}, {Key: "minVersion", Value: ""}, {Key: "curvePreferences", Value: []any{}}, {Key: "keep", Value: []any{"tm"}}, {Key: "keepPrint", Value: "x"}}
	for name, row := range map[string]yamlrt.Map{
		"9b60a46": base,
		"c92f1dc": append(append(yamlrt.Map{}, base...), yamlrt.Item{Key: "strict", Value: true}),
		"fdc6f18": append(append(yamlrt.Map{}, base...), yamlrt.Item{Key: "strict", Value: true}, yamlrt.Item{Key: "hosts", Value: []any{"tm.invalid"}}),
	} {
		env, paths := pqTestEnv(t, strict)
		env.Ledger = yamlrt.Map{{Key: "pq::default", Value: row}}
		res, plan, err := PQOnly(env, pqIn(PQLook, paths, func(in *PQOnlyInput) { in.TmAll = []string{"tm@file"} }))
		if err != nil || res.Status != 200 || plan.State != PQOn || plan.Next || len(plan.Changes) > 0 || NoteOf(env.Ledger, "").Until != 0 {
			t.Errorf("%s: %v %+v", name, err, plan)
		}
		pqRun(t, env, pqIn(PQOff, paths, nil))
		if text := readAll(paths); strings.Contains(text, "VersionTLS13") || !strings.Contains(text, "options: compatible") {
			t.Errorf("%s, turned off: %s", name, text)
		}
	}
}

func TestCommentsStay(t *testing.T) {
	env, paths := pqTestEnv(t, "tls:\n  options:\n    default:\n      sniStrict: true  # one\n", "http:\n  routers:\n    tm:\n      rule: r  # two\n      service: s\n      tls: {}  # three\n")
	before := readAll(paths)
	pqRun(t, env, pqIn(PQPrepare, paths, func(in *PQOnlyInput) { in.Tm = []string{"tm"} }))
	if text := readAll(paths); !strings.Contains(text, "# two") || !strings.Contains(text, "# three") {
		t.Errorf("%s", text)
	}
	pqRun(t, env, pqIn(PQStrict, paths, nil))
	pqRun(t, env, pqIn(PQOff, paths, nil))
	pqRun(t, env, pqIn(PQUnkeep, paths, nil))
	if text := readAll(paths); strings.Join(strings.Fields(text), " ") != strings.Join(strings.Fields(before), " ") {
		t.Errorf("%s", text)
	}
}

func TestOnlyTheAllowedKeysMayChange(t *testing.T) {
	parse := func(text string) *Dict {
		p, err := ParseText("a.yml", text)
		if err != nil || p.Broken() {
			t.Fatal(text, err)
		}
		return p.Display
	}
	const base = "http: {routers: {a: {rule: r, tls: {certResolver: x}}}}\ntls: {options: {default: {sniStrict: true}, o: {minVersion: V}}}\n"
	for text, want := range map[string]bool{
		base: true,
		"http: {routers: {a: {rule: r, tls: {certResolver: x, options: tm-compatible}}}}\ntls: {options: {default: {sniStrict: true, minVersion: a, curvePreferences: [b]}, o: {minVersion: V}, tm-compatible: {}}}\n": true,
		strings.Replace(base, "sniStrict: true", "sniStrict: false", 1):      false,
		strings.Replace(base, "sniStrict: true", "", 1):                      false,
		strings.Replace(base, "o: {minVersion: V}", "o: {minVersion: W}", 1): false,
		strings.Replace(base, "certResolver: x", "certResolver: y", 1):       false,
		strings.Replace(base, "rule: r", "rule: q", 1):                       false,
		base + "tcp: {routers: {x: {rule: r}}}\n":                            false,
	} {
		if got := pqSame(parse(base), parse(text), nil); got != want {
			t.Errorf("%v: %s", got, text)
		}
	}
}

func TestTheDiffShowsParentsOnly(t *testing.T) {
	var b strings.Builder
	for _, l := range LineDiff("http:\n  secret: abc\n  x: 1\ntls:\n  options:\n    a: 1\n    b: 2\n", "http:\n  secret: abc\n  x: 1\ntls:\n  options:\n    a: 1\n    b: 3\n    c: 4\n", 50) {
		b.WriteString(l.Kind + l.Text + "\n")
	}
	if b.String() != " tls:\n   options:\ngap\n-    b: 2\n+    b: 3\n+    c: 4\n" {
		t.Errorf("%s", b.String())
	}
	if got := LineDiff("", "a: 1\n", 50); len(got) != 1 || got[0].Kind != "+" {
		t.Errorf("%v", got)
	}
	if got := LineDiff("", strings.Repeat("a: 1\n", 900), 50); len(got) != 51 || got[50].Kind != "gap" {
		t.Errorf("%d", len(got))
	}
}
