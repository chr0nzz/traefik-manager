package routes

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	sharedMain = "http:\n  routers:\n    tm: {rule: Host(`tm.test`), service: s, tls: {options: tm-compatible}}\n    chat: {rule: Host(`chat.test`), service: s, tls: {options: tm-compatible}}\n    film: {rule: Host(`film.test`), service: s, tls: {options: compatible}}\n    door: {rule: Host(`door.test`), service: s, tls: {}}\ntls:\n  options:\n    tm-compatible: {minVersion: VersionTLS12}\n    default:\n      minVersion: VersionTLS13\n      curvePreferences:\n        - X25519MLKEM768\n"
	sharedMore = "http:\n  routers:\n    news: {rule: Host(`news.test`), service: s, tls: {options: tm-compatible}}\n"
	sharedOwn  = "tls:\n  options:\n    compatible:\n      minVersion: VersionTLS12 # mine\n"
)

func sharedEnv(t *testing.T, own string) (*EditEnv, []string, func(do string, more ...func(in *PQOnlyInput)) PQOnlyInput) {
	t.Helper()
	env, paths := pqTestEnv(t, sharedMain, sharedMore, own)
	made := NewDict()
	made.Set("minVersion", "VersionTLS12")
	env.Ledger = yamlrt.Map{{Key: "pq::default", Value: yamlrt.Map{{Key: "kind", Value: PQOnlyKind}, {Key: "keep", Value: []any{"tm"}}, {Key: "keepPrint", Value: dictPrint(made)}, {Key: "hosts", Value: []any{"tm.test"}},
		{Key: "strict", Value: true}, {Key: "file", Value: "a.yml"}, {Key: "made", Value: true}, {Key: "names", Value: []any{"X25519MLKEM768"}}, {Key: "minVersion", Value: ""}, {Key: "curvePreferences", Value: []any{}}, {Key: "sites", Value: []any{"chat", "film", "news"}}, {Key: "old", Value: yamlrt.Map{}}}}}
	return env, paths, func(do string, more ...func(in *PQOnlyInput)) PQOnlyInput {
		return pqIn(do, paths, func(in *PQOnlyInput) {
			in.TmAll, in.Hosts, in.Open, in.Ready = []string{"tm@file"}, []string{"tm.test"}, []string{"chat", "film", "news"}, 1780
			for _, f := range more {
				f(in)
			}
		})
	}
}

func opened(text string) int { return strings.Count(text, "options:compatible}") }

func TestOneOpenProfile(t *testing.T) {
	env, paths, in := sharedEnv(t, sharedOwn)
	before, ledger := readAll(paths), env.Ledger
	door := func(in *PQOnlyInput) { in.Open = append(slices.Clone(in.Open), "door") }
	_, look, _ := PQOnly(env, in(PQLook, door))
	if !look.Next || !look.Moved || strings.Join(look.Merged, " ") != "chat news tm" || look.Profile != SharedProfile || readAll(paths) != before {
		t.Fatalf("%+v", look)
	}
	plan := pqRun(t, env, in(PQPrepare, door))
	note := NoteOf(env.Ledger, "")
	if now := flat(paths); opened(now) != 5 || strings.Contains(now, "{options:tm-compatible}") || !strings.Contains(now, "tm-compatible:{") || !note.Wait || note.Until != 1780 || !note.Undo || plan.Print() != look.Print() {
		t.Fatalf("%+v\n%s", note, now)
	}
	pqRun(t, env, pqIn(PQBack, paths, func(in *PQOnlyInput) { in.Auto = true }))
	if note = NoteOf(env.Ledger, ""); flat(paths) != strings.Join(strings.Fields(before), "") || note.Wait || note.Undo || note.Until != 0 || strings.Join(note.Sites, " ") != "chat film news" {
		t.Errorf("nobody went on: %+v\n%s", note, readAll(paths))
	}
	env.Ledger = ledger
	pqRun(t, env, in(PQPrepare, door))
	on := pqRun(t, env, in(PQStrict, door))
	if note = NoteOf(env.Ledger, ""); note.Until != 1060 || note.Wait || on.Print() != look.Print() {
		t.Fatalf("the countdown: %+v", note)
	}
	pqRun(t, env, pqIn(PQBack, paths, nil))
	if flat(paths) != strings.Join(strings.Fields(before), "") {
		t.Errorf("no answer: %s", readAll(paths))
	}
	pqRun(t, env, in(PQPrepare, door))
	pqRun(t, env, in(PQStrict, door))
	pqRun(t, env, pqIn(PQConfirm, paths, nil))
	now := readAll(paths)
	if strings.Contains(now, "tm-compatible") || opened(flat(paths)) != 5 || !strings.Contains(now, sharedOwn) || NoteOf(env.Ledger, "").Undo {
		t.Errorf("one profile is left, the one of the user is as it was:\n%s", now)
	}
	if _, plan, _ := PQOnly(env, in(PQLook, door)); plan.Next || len(plan.Changes) > 0 {
		t.Errorf("and then nothing more: %+v", plan)
	}
	pqRun(t, env, pqIn(PQOff, paths, nil))
	pqRun(t, env, pqIn(PQUnkeep, paths, nil))
	if now = readAll(paths); opened(flat(paths)) != 1 || !strings.Contains(now, sharedOwn) || len(env.Ledger) != 0 {
		t.Errorf("the clean-up leaves the profile and the route of the user alone:\n%s", now)
	}
}

func TestMovingStoppedAnywhereStaysOpen(t *testing.T) {
	for _, do := range []string{PQPrepare, PQStrict, PQBack, PQConfirm} {
		for writes := 0; writes < 4; writes++ {
			env, paths, in := sharedEnv(t, sharedOwn)
			before := flat(paths)
			if do != PQPrepare {
				pqRun(t, env, in(PQPrepare))
			}
			if do == PQBack || do == PQConfirm {
				pqRun(t, env, in(PQStrict))
			}
			start := env.Ledger
			res, _, err := PQOnly(env, in(do))
			if err != nil || res.Status != 200 {
				t.Fatalf("%s: %v %v", do, res, err)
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
				now := flat(paths)
				if strings.Contains(now, "{options:tm-compatible}") && !strings.Contains(now, "tm-compatible:{min") && !strings.Contains(now, "tm-compatible:min") {
					t.Fatalf("%s, %d writes: a route names a profile that is gone\n%s", do, writes, now)
				}
			}
			if NoteOf(env.Ledger, "").Until == 0 {
				continue
			}
			if plan := pqRun(t, env, pqIn(PQBack, paths, func(in *PQOnlyInput) { in.Auto = true })); plan.Changed || flat(paths) != before {
				t.Errorf("%s stopped after %d writes: %v\n%s", do, writes, plan.Changed, readAll(paths))
			}
		}
	}
}

func TestAProfileThatDoesNotFitIsLeftAlone(t *testing.T) {
	for name, own := range map[string]string{
		"client certificate": "{minVersion: VersionTLS12, clientAuth: {clientAuthType: RequireAnyClientCert}}",
		"strict":             "{curvePreferences: [X25519MLKEM768]}",
		"only TLS 1.3":       "{minVersion: VersionTLS13}",
		"weaker":             "{minVersion: VersionTLS10}",
		"other ciphers":      "{minVersion: VersionTLS12, cipherSuites: [TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256]}",
		"no post-quantum":    "{minVersion: VersionTLS12, curvePreferences: [X25519]}",
	} {
		text := "tls: {options: {compatible: " + own + "}}\n"
		env, paths := pqTestEnv(t, "http: {routers: {tm: {rule: r, service: s, tls: {}}}}\n", text)
		plan := pqRun(t, env, pqIn(PQPrepare, paths, func(in *PQOnlyInput) { in.Tm = []string{"tm"} }))
		if now := readAll(paths); plan.Profile != OpenProfile || plan.Instead == nil || !strings.Contains(now, "options: tm-compatible") || !strings.Contains(now, text) {
			t.Errorf("%s: %s", name, now)
		}
		if _, plan, _ = PQOnly(env, pqIn(PQLook, paths, func(in *PQOnlyInput) { in.TmAll = []string{"tm@file"} })); len(plan.Merged) > 0 {
			t.Errorf("%s: moved: %v", name, plan.Merged)
		}
	}
	env, paths := pqTestEnv(t, "http: {routers: {tm: {rule: r, service: s, tls: {}}}}\ntls: {options: {default: {clientAuth: {clientAuthType: RequireAnyClientCert}}}}\n", sharedOwn)
	if plan := pqRun(t, env, pqIn(PQPrepare, paths, func(in *PQOnlyInput) { in.Tm = []string{"tm"} })); plan.Profile != OpenProfile || !strings.Contains(flat(paths), "options:tm-compatible") {
		t.Errorf("without the client certificate that default asks for: %s", readAll(paths))
	}
	env, paths = pqTestEnv(t, "http: {routers: {tm: {rule: r, service: s, tls: {}}, x: {rule: x, service: s, tls: {options: compatible}}}}\n")
	if plan := pqRun(t, env, pqIn(PQPrepare, paths, func(in *PQOnlyInput) { in.Tm = []string{"tm"} })); plan.Profile != OpenProfile || strings.Count(readAll(paths), " compatible:") != 0 {
		t.Errorf("a profile in a file nobody sees is not made twice: %s", readAll(paths))
	}
}

func TestALabelKeepsTheOldProfile(t *testing.T) {
	env, paths, in := sharedEnv(t, sharedOwn)
	before := readAll(paths)
	label := func(in *PQOnlyInput) { in.Others = []string{OpenProfile} }
	if _, plan, _ := PQOnly(env, in(PQLook, label)); len(plan.Merged) > 0 || plan.Next {
		t.Errorf("a host would use two profiles: %+v", plan)
	}
	if pqRun(t, env, in(PQPrepare, label)); readAll(paths) != before {
		t.Errorf("%s", readAll(paths))
	}
	pqRun(t, env, in(PQPrepare))
	pqRun(t, env, in(PQStrict))
	pqRun(t, env, pqIn(PQConfirm, paths, label))
	if now := readAll(paths); !strings.Contains(now, "tm-compatible:") {
		t.Errorf("a label that came meanwhile still needs it: %s", now)
	}
}

func TestTheProfileInUseIsGuarded(t *testing.T) {
	env, paths, in := sharedEnv(t, sharedOwn)
	pqRun(t, env, in(PQPrepare))
	pqRun(t, env, in(PQStrict))
	pqRun(t, env, pqIn(PQConfirm, paths, nil))
	texts := func(own string) (out [][2]string) {
		for i, name := range []string{"a.yml", "b.yml", "c.yml"} {
			raw, _ := os.ReadFile(paths[i])
			if i == 2 && own != "" {
				raw = []byte(own)
			}
			out = append(out, [2]string{name, string(raw)})
		}
		return out
	}
	for name, tc := range map[string]struct {
		own, route string
		refused    bool
	}{
		"strict":               {"tls: {options: {compatible: {curvePreferences: [X25519MLKEM768]}}}\n", "", true},
		"only TLS 1.3":         {"tls: {options: {compatible: {minVersion: VersionTLS13}}}\n", "", true},
		"a client certificate": {"tls: {options: {compatible: {clientAuth: {clientAuthType: RequireAnyClientCert}}}}\n", "", true},
		"gone":                 {"http: {}\n", "", true},
		"renamed":              {"tls: {options: {mine: {minVersion: VersionTLS12}}}\n", "options: mine", true},
		"a comment":            {sharedOwn + "# more\n", "", false},
		"another field":        {"tls: {options: {compatible: {minVersion: VersionTLS12, sniStrict: true}}}\n", "", false},
	} {
		for _, hosts := range [][]string{{"tm.test"}, {"elsewhere.test"}} {
			after := texts(tc.own)
			if tc.route != "" {
				for i := range after {
					after[i][1] = strings.ReplaceAll(after[i][1], "options: compatible", tc.route)
				}
			}
			live := WayLive{Points: []EntryPoint{{Name: "s"}}, Sites: NoteOf(env.Ledger, "").Sites}
			if hosts[0] == "tm.test" {
				live.Kept, live.Sites = []string{"tm"}, nil
			}
			g := GuardWay(t.Context(), i18n.Null, texts(""), after, live, hosts, true)
			if got := g != nil && g.Refused != nil; got != tc.refused {
				t.Errorf("%s, %s: refused %v", name, hosts[0], got)
			}
		}
	}
}

func TestTheFileForDefaultStaysTheSame(t *testing.T) {
	env, paths := pqTestEnv(t, pqRouteFile2, pqRouteFile)
	choice := func(in *PQOnlyInput) { in.TmAll, in.Open = []string{"tm@file"}, []string{"tm2"} }
	look := pqRun(t, env, pqIn(PQPrepare, paths, func(in *PQOnlyInput) { choice(in); in.Tm = []string{"tm"} }))
	on := pqRun(t, env, pqIn(PQStrict, paths, choice))
	if look.Print() != on.Print() || look.File != "b.yml" || on.File != "b.yml" {
		t.Errorf("%s, then %s", look.File, on.File)
	}
}
