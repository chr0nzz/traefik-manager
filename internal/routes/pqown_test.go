package routes

import (
	"slices"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/readiness"
)

func TestATmCompatibleOfTheUserIsNotTouched(t *testing.T) {
	const routers = "http:\n  routers:\n    bank: {rule: Host(`bank.test`), service: s, tls: {options: tm-compatible}}\n    door: {rule: Host(`door.test`), service: s, tls: {}}\n"
	for name, tc := range map[string]struct {
		profile, base string
		ours, close   bool
	}{
		"a client certificate": {"{minVersion: VersionTLS12, clientAuth: {clientAuthType: RequireAndVerifyClientCert}}", "{}", false, false},
		"only TLS 1.3":         {"{minVersion: VersionTLS13}", "{}", false, true},
		"older TLS":            {"{minVersion: VersionTLS10}", "{}", false, true},
		"like default":         {"{minVersion: VersionTLS12}", "{}", true, true},
		"default asks for 1.3": {"{minVersion: VersionTLS13}", "{minVersion: VersionTLS13}", true, true},
		"1.2, default 1.3":     {"{minVersion: VersionTLS12}", "{minVersion: VersionTLS13}", false, true},
	} {
		text := routers + "tls:\n  options:\n    tm-compatible: " + tc.profile + "\n    default: " + tc.base + "\n"
		env, paths := pqTestEnv(t, text)
		plan := pqRun(t, env, pqIn(PQPrepare, paths, func(in *PQOnlyInput) { in.Open = []string{"door"} }))
		now := readAll(paths)
		if moved := slices.Contains(plan.Merged, "bank"); moved != tc.ours || strings.Contains(now, "bank: {rule: Host(`bank.test`), service: s, tls: {options: tm-compatible}}") == tc.ours {
			t.Errorf("%s: moved %v\n%s", name, moved, now)
		}
		if !strings.Contains(strings.Join(strings.Fields(now), ""), "options:compatible}") || !strings.Contains(now, "tm-compatible: "+tc.profile) {
			t.Errorf("%s: another site still gets its profile\n%s", name, now)
		}
		files := WayTexts(t.Context(), [][2]string{{"a.yml", text}})
		live := WayLive{Points: []EntryPoint{{Name: "s"}}, Routers: []readiness.Router{{Name: "bank@file", Rule: "Host(`bank.test`)", Proto: "http", TLS: true, Options: "tm-compatible@file", EntryPoints: []string{"s"}}, {Name: "door@file", Rule: "Host(`door.test`)", Proto: "http", TLS: true, EntryPoints: []string{"s"}}}}
		way, before := NewWay(files, live, nil), DefaultBefore(files, env.Ledger, "")
		way.Choose(before, nil, "")
		for _, s := range way.Sites(nil, before) {
			if s.ID == "bank@file" && s.CanClose != tc.close {
				t.Errorf("%s: can be taken out: %v", name, s.CanClose)
			}
		}
		if tc.close {
			env, paths = pqTestEnv(t, text)
			out := func(in *PQOnlyInput) { in.Close = []string{"bank"} }
			pqRun(t, env, pqIn(PQStrict, paths, out))
			pqRun(t, env, pqIn(PQConfirm, paths, nil))
			pqRun(t, env, pqIn(PQPrepare, paths, func(in *PQOnlyInput) { in.Open = []string{"bank"} }))
			if back := strings.Contains(readAll(paths), "options: tm-compatible"); back == tc.ours {
				t.Errorf("%s: put back with its own profile: %v\n%s", name, back, readAll(paths))
			}
		}
		env, paths = pqTestEnv(t, text)
		if pqRun(t, env, pqIn(PQUnkeep, paths, func(in *PQOnlyInput) { in.Force = true })); strings.Contains(readAll(paths), "options: tm-compatible") == tc.ours {
			t.Errorf("%s: the clean-up\n%s", name, readAll(paths))
		}
	}
	env, paths := pqTestEnv(t, routers+"tls:\n  options:\n    tm-compatible: {clientAuth: {clientAuthType: RequireAnyClientCert}}\n    compatible: {minVersion: VersionTLS13}\n")
	if got := pqCode(t, env, pqIn(PQPrepare, paths, func(in *PQOnlyInput) { in.Open = []string{"door"} })); got != PQOwnRoute {
		t.Errorf("both names are taken: %v\n%s", got, readAll(paths))
	}
}

func TestNeverWeakerThanDefaultWas(t *testing.T) {
	for base, want := range map[string]string{"{minVersion: VersionTLS13}": OpenProfile, "{minVersion: VersionTLS12}": SharedProfile, "{}": SharedProfile} {
		env, paths := pqTestEnv(t, "http: {routers: {door: {rule: r, service: s, tls: {}}}}\ntls: {options: {compatible: {minVersion: VersionTLS12}, default: "+base+"}}\n")
		plan := pqRun(t, env, pqIn(PQPrepare, paths, func(in *PQOnlyInput) { in.Open = []string{"door"} }))
		if plan.Profile != want || (plan.Instead != nil) != (want == OpenProfile) || want == OpenProfile && !strings.Contains(flat(paths), "tm-compatible:minVersion:VersionTLS13") && !strings.Contains(flat(paths), "tm-compatible:{minVersion:VersionTLS13}") {
			t.Errorf("default %s: %s\n%s", base, plan.Profile, readAll(paths))
		}
	}
}

func TestTraefikManagerStaysOpenAndItIsSaid(t *testing.T) {
	env, paths, in := pqTmEnv(t)
	pqRun(t, env, in(PQPrepare, true, "tm"))
	pqRun(t, env, in(PQStrict, true))
	pqRun(t, env, pqIn(PQConfirm, paths, nil))
	step := func(do string) PQOnlyInput {
		out := in(do, false)
		out.Open, out.Close = nil, []string{"film"}
		if do == PQPrepare {
			out.Tm = []string{"tm"}
		}
		return out
	}
	pqRun(t, env, step(PQPrepare))
	pqRun(t, env, step(PQStrict))
	kept := env.Ledger
	plan := pqRun(t, env, pqIn(PQBack, paths, nil))
	if !plan.TmOpen || !NoteOf(env.Ledger, "").TmOpen {
		t.Errorf("%+v", plan)
	}
	env.Ledger = kept
	pqRun(t, env, pqIn(PQConfirm, paths, nil))
	if NoteOf(env.Ledger, "").TmOpen {
		t.Error("confirmed: nothing to say")
	}
}
