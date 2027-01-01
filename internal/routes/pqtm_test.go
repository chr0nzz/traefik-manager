package routes

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

const pqTmText = "http:\n  routers:\n    tm: {rule: r, service: s, tls: {options: tm-compatible}}\n    film: {rule: f, service: s, tls: {options: lax}}\n    door: {rule: d, service: s, tls: {}}\n"

const pqTmOptions = "tls:\n  options:\n    default: {sniStrict: true}\n    lax: {minVersion: VersionTLS12}\n    tm-compatible: {minVersion: VersionTLS12}\n"

func pqLooks(t *testing.T, env *EditEnv, in PQOnlyInput) *PQOnlyPlan {
	t.Helper()
	res, plan, err := PQOnly(env, in)
	if err != nil || res.Status != 200 {
		t.Fatalf("%v %+v", err, res)
	}
	return plan
}

func flat(paths []string) string { return strings.Join(strings.Fields(readAll(paths)), "") }

func pqTmEnv(t *testing.T) (*EditEnv, []string, func(do string, strict bool, more ...string) PQOnlyInput) {
	env, paths := pqTestEnv(t, pqTmText, pqTmOptions)
	in := func(do string, strict bool, shut ...string) PQOnlyInput {
		return pqIn(do, paths, func(in *PQOnlyInput) {
			in.TmAll, in.Hosts, in.Open, in.Strict, in.Shut, in.Ready = []string{"tm@file"}, []string{"tm.invalid"}, []string{"film"}, strict, shut, 1780
		})
	}
	pqRun(t, env, in(PQPrepare, false))
	pqRun(t, env, in(PQStrict, false))
	pqRun(t, env, in(PQConfirm, false))
	return env, paths, in
}

func tmOpen(text string) bool {
	return strings.Contains(text, "service:s,tls:{options:tm-compatible}") || !strings.Contains(text, "VersionTLS13")
}

func TestTraefikManagerBecomesStrictOnlyWithTheCountdown(t *testing.T) {
	env, paths, in := pqTmEnv(t)
	before, ledger := flat(paths), env.Ledger
	look := pqLooks(t, env, in(PQLook, true, "tm"))
	if !look.Moved || look.Now != PQOn || look.State != PQOff || flat(paths) != before {
		t.Fatalf("%+v", look)
	}
	env.Ledger = ledger
	ready := pqRun(t, env, in(PQPrepare, true, "tm"))
	note := NoteOf(env.Ledger, "")
	if now := flat(paths); !tmOpen(now) || strings.Contains(now, "VersionTLS13") || strings.Contains(now, "options:tm-compatible") || !note.Wait || !note.Reopened || !note.Tm || note.Until != 1780 || ready.Print() != look.Print() {
		t.Fatalf("TM moves to the open default: %+v\n%s", note, now)
	}
	if got := pqCode(t, env, in(PQConfirm, true)); got != PQTooLate {
		t.Errorf("there is nothing to confirm yet: %v", got)
	}
	waiting, files := env.Ledger, flat(paths)
	pqRun(t, env, pqIn(PQBack, paths, func(in *PQOnlyInput) { in.Auto = true }))
	if note = NoteOf(env.Ledger, ""); flat(paths) != before || note.Until != 0 || note.Wait || note.Tm || note.Went != WentAuto || pqLooks(t, env, in(PQLook, false)).Now != PQOn {
		t.Errorf("given up in between: %+v\n%s", note, flat(paths))
	}

	env.Ledger = ledger
	pqRun(t, env, in(PQPrepare, true, "tm"))
	if env.Ledger = waiting; flat(paths) != files {
		t.Fatal("not the same")
	}
	on := pqRun(t, env, in(PQStrict, true))
	note = NoteOf(env.Ledger, "")
	if now := flat(paths); tmOpen(now) || note.Until != 1060 || !note.Prove || note.Wait || on.Print() != look.Print() {
		t.Fatalf("strict with a countdown: %+v\n%s", note, now)
	}
	counting := env.Ledger
	pqRun(t, env, pqIn(PQBack, paths, nil))
	if note = NoteOf(env.Ledger, ""); flat(paths) != before || note.Tm || note.Until != 0 || pqLooks(t, env, in(PQLook, false)).Now != PQOn {
		t.Errorf("TM is open, the others are strict as before: %+v\n%s", note, flat(paths))
	}

	env.Ledger = ledger
	pqRun(t, env, in(PQPrepare, true, "tm"))
	pqRun(t, env, in(PQStrict, true))
	env.Ledger = counting
	pqRun(t, env, pqIn(PQConfirm, paths, nil))
	strict := flat(paths)
	if note = NoteOf(env.Ledger, ""); !note.Tm || note.Prove || note.Reopened || note.Until != 0 {
		t.Errorf("confirmed: %+v", note)
	}
	pqRun(t, env, pqIn(PQOff, paths, nil))
	if note = NoteOf(env.Ledger, ""); !note.Tm || !tmOpen(flat(paths)) {
		t.Errorf("turned off, the choice is remembered: %+v\n%s", note, flat(paths))
	}
	pqRun(t, env, in(PQPrepare, true))
	pqRun(t, env, in(PQStrict, true))
	if flat(paths) != strict {
		t.Errorf("on again:\n%s", flat(paths))
	}
	pqRun(t, env, pqIn(PQBack, paths, nil))
	if note = NoteOf(env.Ledger, ""); !note.Tm || !tmOpen(flat(paths)) {
		t.Errorf("%+v", note)
	}
	pqRun(t, env, in(PQPrepare, true))
	pqRun(t, env, in(PQStrict, true))
	pqRun(t, env, pqIn(PQConfirm, paths, nil))
	open := in(PQPrepare, false)
	open.Tm = []string{"tm"}
	if plan := pqRun(t, env, open); plan.Next || flat(paths) != before || NoteOf(env.Ledger, "").Tm {
		t.Errorf("open again needs no countdown: %+v\n%s", plan, flat(paths))
	}
}

func TestEveryInterruptionLeavesTraefikManagerOpen(t *testing.T) {
	for _, do := range []string{PQPrepare, PQStrict, PQBack} {
		for writes := 0; writes < 4; writes++ {
			env, paths, in := pqTmEnv(t)
			before, start := flat(paths), env.Ledger
			if do != PQPrepare {
				pqRun(t, env, in(PQPrepare, true, "tm"))
				start = env.Ledger
			}
			if do == PQBack {
				pqRun(t, env, in(PQStrict, true))
				start = env.Ledger
			}
			input := in(do, true, "tm")
			if do == PQStrict {
				input = in(do, true)
			}
			res, _, err := PQOnly(env, input)
			if err != nil || res.Status != 200 {
				t.Fatalf("%s: %v %v", do, res, err)
			}
			if do == PQPrepare && len(res.writes) != 2 {
				t.Fatalf("%d writes", len(res.writes))
			}
			if writes > len(res.writes) {
				break
			}
			if env.Ledger = start; res.LedgerFirst {
				env.Ledger = res.LedgerAfter
			}
			for i, w := range res.writes {
				if i < writes {
					os.WriteFile(w.path, w.data, 0o644)
				}
				if now := flat(paths); !tmOpen(now) && NoteOf(env.Ledger, "").Until == 0 {
					t.Fatalf("%s, %d writes: closed without a countdown\n%s", do, writes, now)
				}
			}
			pqRun(t, env, pqIn(PQBack, paths, func(in *PQOnlyInput) { in.Auto = true }))
			if note := NoteOf(env.Ledger, ""); flat(paths) != before || note.Until != 0 || note.Wait || note.Tm {
				t.Errorf("%s stopped after %d writes: %+v\n%s", do, writes, note, flat(paths))
			}
		}
	}
}

func TestTraefikManagerOpensWhenItsProfileIsGone(t *testing.T) {
	env, paths, in := pqTmEnv(t)
	pqRun(t, env, in(PQPrepare, true, "tm"))
	pqRun(t, env, in(PQStrict, true))
	os.WriteFile(paths[1], []byte(regexp.MustCompile(`(?m)^ +tm-compatible:.*\n( {6,}.*\n)*`).ReplaceAllString(readAll(paths[1:]), "")[len("b.yml\n"):]), 0o644)
	plan := pqRun(t, env, pqIn(PQBack, paths, nil))
	if now := flat(paths); !plan.Changed || strings.Contains(now, "VersionTLS13") || NoteOf(env.Ledger, "").Went != WentChanged {
		t.Errorf("%+v\n%s", plan, now)
	}
}

func TestNothingToChangeWritesNothing(t *testing.T) {
	env, _, in := pqTmEnv(t)
	res, plan, err := PQOnly(env, in(PQPrepare, false))
	if err != nil || res.Status != 200 || res.Writes() || res.SaveLedger || plan.Next {
		t.Errorf("%+v %+v", res, plan)
	}
}
