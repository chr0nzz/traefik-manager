package routes

import (
	"os"
	"slices"
	"strings"
	"testing"
)

const giveText = "http:\n  routers:\n    door: {rule: d, service: s, tls: {}}\n    bank: {rule: b, service: s, tls: {options: PROFILE}}\n    film: {rule: f, service: s, tls: {}}\ntls:\n  options:\n    default: {}\n    PROFILE: {minVersion: VersionTLS13}\n"

func giveOn(t *testing.T, profile string) (*EditEnv, []string, string) {
	t.Helper()
	text := strings.ReplaceAll(giveText, "PROFILE", profile)
	env, paths := pqTestEnv(t, text)
	close := func(in *PQOnlyInput) { in.Close = []string{"bank"} }
	pqRun(t, env, pqIn(PQStrict, paths, close))
	if now := readAll(paths); strings.Contains(now, "options: "+profile) {
		t.Fatalf("still on its profile\n%s", now)
	}
	return env, paths, text
}

func TestOffGivesTheProfileOfTheUserBack(t *testing.T) {
	for _, profile := range []string{"modern", "tm-compatible", "compatible"} {
		for _, confirmed := range []bool{true, false} {
			env, paths, text := giveOn(t, profile)
			if confirmed {
				pqRun(t, env, pqIn(PQConfirm, paths, nil))
			}
			plan := pqRun(t, env, pqIn(PQOff, paths, nil))
			now := readAll(paths)
			if len(plan.Lost) > 0 || !strings.Contains(now, "bank: {rule: b, service: s, tls: {options: "+profile+"}}") || strings.Contains(now, "X25519") {
				t.Errorf("%s, confirmed %v: %v\n%s", profile, confirmed, plan.Lost, now)
			}
			if got := NoteOf(env.Ledger, "").Returned; !slices.Equal(got, []string{"bank"}) {
				t.Errorf("%s: the choice is remembered: %v", profile, got)
			}
			pqRun(t, env, pqIn(PQUnkeep, paths, func(in *PQOnlyInput) { in.Force = true }))
			if disk(t, paths[0]) != text {
				t.Errorf("%s: after the clean-up\n%s", profile, readAll(paths))
			}
		}
	}
}

func TestOffSaysWhichProfileIsGoneOrWeaker(t *testing.T) {
	for name, tc := range map[string]struct {
		from, to string
		lost     bool
	}{
		"gone":               {"    modern: {minVersion: VersionTLS13}\n", "", true},
		"older versions":     {"modern: {minVersion: VersionTLS13}", "modern: {minVersion: VersionTLS12}", true},
		"no version at all":  {"modern: {minVersion: VersionTLS13}", "modern: {}", true},
		"the same":           {"", "", false},
		"one setting more":   {"modern: {minVersion: VersionTLS13}", "modern: {minVersion: VersionTLS13, sniStrict: true}", false},
		"now asks who it is": {"modern: {minVersion: VersionTLS13}", "modern: {minVersion: VersionTLS13, clientAuth: {clientAuthType: RequireAnyClientCert}}", false},
	} {
		for _, old := range []bool{false, true} {
			env, paths, _ := giveOn(t, "modern")
			pqRun(t, env, pqIn(PQConfirm, paths, nil))
			rewrite(t, paths[0], tc.from, tc.to)
			if old {
				env.Ledger = setItem(env.Ledger, pqLedgerKey(""), rowWithout(pqRow(env.Ledger, ""), "own"))
			}
			plan := pqRun(t, env, pqIn(PQOff, paths, nil))
			lost := tc.lost && !(old && name != "gone")
			if slices.Equal(plan.Lost, []string{"bank (modern)"}) != lost || strings.Contains(readAll(paths), "tls: {options: modern}") == lost {
				t.Errorf("%s, old note %v: %v\n%s", name, old, plan.Lost, readAll(paths))
			}
		}
	}
}

func TestOffLeavesARouteAloneThatTheUserChanged(t *testing.T) {
	env, paths, _ := giveOn(t, "modern")
	pqRun(t, env, pqIn(PQConfirm, paths, nil))
	rewrite(t, paths[0], "bank: {rule: b, service: s, tls: {}}", "bank: {rule: b, service: s, tls: {options: other}}")
	if plan := pqRun(t, env, pqIn(PQOff, paths, nil)); len(plan.Lost) > 0 || !strings.Contains(readAll(paths), "options: other") {
		t.Errorf("%v\n%s", plan.Lost, readAll(paths))
	}
}

func TestCleaningUpGivesBackWhatAnEarlierVersionLeft(t *testing.T) {
	env, paths, text := giveOn(t, "modern")
	pqRun(t, env, pqIn(PQConfirm, paths, nil))
	note := rowWithout(pqRow(env.Ledger, ""), append([]string{"own"}, rowStrict...)...)
	rewrite(t, paths[0], disk(t, paths[0]), strings.Replace(text, "{options: modern}", "{}", 1))
	env.Ledger = setItem(env.Ledger, pqLedgerKey(""), note)
	pqRun(t, env, pqIn(PQUnkeep, paths, func(in *PQOnlyInput) { in.Force = true }))
	if disk(t, paths[0]) != text {
		t.Errorf("%s", readAll(paths))
	}
}

func TestTraefikManagerGetsItsOwnProfileBack(t *testing.T) {
	start := "http:\n  routers:\n    tm: {rule: r, service: s, tls: {options: modern}}\n    door: {rule: d, service: s, tls: {}}\ntls:\n  options:\n    default: {}\n    modern: {minVersion: VersionTLS13}\n"
	env, paths := pqTestEnv(t, start)
	in := func(do string) PQOnlyInput {
		return pqIn(do, paths, func(in *PQOnlyInput) {
			in.TmAll, in.Hosts, in.Strict, in.Shut, in.Ready = []string{"tm@file"}, []string{"tm.invalid"}, true, []string{"tm"}, 1780
		})
	}
	pqRun(t, env, in(PQPrepare))
	pqRun(t, env, in(PQStrict))
	pqRun(t, env, pqIn(PQConfirm, paths, nil))
	if strings.Contains(readAll(paths), "options: modern") {
		t.Fatalf("TM is not strict\n%s", readAll(paths))
	}
	pqRun(t, env, pqIn(PQOff, paths, nil))
	if disk(t, paths[0]) != start {
		t.Errorf("%s", readAll(paths))
	}
}

func rewrite(t *testing.T, path, from, to string) {
	t.Helper()
	text := disk(t, path)
	if !strings.Contains(text, from) {
		t.Fatalf("no %q in\n%s", from, text)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(text, from, to, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func disk(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
