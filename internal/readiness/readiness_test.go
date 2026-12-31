package readiness

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

var now = time.Date(2027, 1, 20, 12, 0, 0, 0, time.UTC)

func days(from, to, each int) (out []Day) {
	for i := from; i <= to; i++ {
		at := now.AddDate(0, 0, -i)
		out = append(out, Day{Day: at.Format(time.DateOnly), First: at.Add(-2 * time.Hour).Format(time.RFC3339), Last: at.Add(-time.Hour).Format(time.RFC3339), PQ: int64(each)})
	}
	return out
}

func good() Input {
	return Input{Now: now, Version: "3.8.3", RoutersKnown: true, ConfigKnown: true, StaticKnown: true,
		Count:    &Count{Known: true, Source: "log", Whole: true, Days: days(0, 9, 500), PQ: 5000, Curves: []Curve{{Name: "X25519MLKEM768", N: 5000, PQ: true}}, Routers: []Seen{{Router: "web@file", EntryPoint: "websecure", PQ: 5000}}},
		Routers:  []Router{{Name: "web@file", Rule: "Host(`w.test`)", Proto: "http", EntryPoints: []string{"websecure"}, TLS: true}, {Name: "plain@file", Rule: "Host(`w.test`)", Proto: "http", EntryPoints: []string{"web"}}, {Name: "dns@file", Proto: "udp"}},
		Profiles: []Profile{{Name: "unused", File: "a.yml", MinVersion: "VersionTLS12"}}}
}

func codes(r *Result) (out []string) {
	for _, x := range r.Reasons {
		out = append(out, x.Code)
	}
	return out
}

func TestOnlyCompleteEvidenceIsReady(t *testing.T) {
	if r := Check(good(), i18n.Null); r.Result != Ready || len(r.Reasons) != 0 {
		t.Fatalf("%s %v", r.Result, r.Reasons)
	}
	for _, tc := range []struct {
		code, result string
		change       func(in *Input)
	}{
		{"count", CannotTell, func(in *Input) { in.Count = nil }},
		{"count_not_json", CannotTell, func(in *Input) { in.Count = &Count{Reason: "not_json"} }},
		{"count_no_requests", CannotTell, func(in *Input) { in.Count = &Count{Reason: "no_requests"} }},
		{"count_no_tls", CannotTell, func(in *Input) { in.Count = &Count{} }},
		{"old_agent", CannotTell, func(in *Input) { in.Count.Source = "lines" }},
		{"short", CannotTell, func(in *Input) { in.Count.Days = days(0, 5, 500) }},
		{"short", CannotTell, func(in *Input) { in.Count.Days = nil }},
		{"stale", CannotTell, func(in *Input) { in.Count.Days = days(2, 9, 500) }},
		{"few", CannotTell, func(in *Input) { in.Count.Days = days(0, 9, 19) }},
		{"without", CannotTell, func(in *Input) { in.Count.Later = 1 }},
		{"other", CannotTell, func(in *Input) { in.Count.Other = 1 }},
		{"behind", CannotTell, func(in *Input) { in.Count.Behind = true }},
		{"broken", CannotTell, func(in *Input) { in.Count.Broken = 1 }},
		{"unclear", CannotTell, func(in *Input) { in.Count.Unclear = 1 }},
		{"no_names", CannotTell, func(in *Input) { in.Count.Routers[0].Router = "" }},
		{"no_routes", CannotTell, func(in *Input) { in.Routers = in.Routers[1:] }},
		{"other", CannotTell, func(in *Input) { in.Count.Curves[0].N = 4999 }},
		{"curve", NotReady, func(in *Input) {
			in.Count.PQ, in.Count.Curves = 5001, append(in.Count.Curves, Curve{Name: "X25519Kyber768Draft00", N: 1, PQ: true})
		}},
		{"quiet", CannotTell, func(in *Input) { in.Count.Routers[0].PQ, in.Count.Broken = 19, 1 }},
		{"quiet", NotReady, func(in *Input) { in.Count.Routers[0].PQ, in.Count.Classic = 19, 1 }},
		{"filtered", CannotTell, func(in *Input) { in.Filtered = true }},
		{"version", CannotTell, func(in *Input) { in.Version = "" }},
		{"routers", CannotTell, func(in *Input) { in.Routers, in.RoutersKnown = nil, false }},
		{"config", CannotTell, func(in *Input) { in.ConfigKnown = false }},
		{"quiet", CannotTell, func(in *Input) { in.Count.Routers[0].PQ = 19 }},
		{"quiet", Unused, func(in *Input) {
			in.Routers = append(in.Routers, Router{Name: "new@docker", Proto: "http", TLS: true, EntryPoints: []string{"websecure"}})
		}},
		{"hidden", CannotTell, func(in *Input) { in.Routers = append(in.Routers, Router{Name: "db@file", Proto: "tcp", TLS: true}) }},
		{"hidden", CannotTell, func(in *Input) {
			in.Routers = append(in.Routers, Router{Name: "x@file", Proto: "http", TLS: true, Unlogged: true})
		}},
		{"hidden", CannotTell, func(in *Input) {
			in.Routers = append(in.Routers, Router{Name: "board@file", Proto: "http", TLS: true, Service: "api@internal"})
		}},
		{"classic", NotReady, func(in *Input) { in.Count.Classic, in.Count.Routers[0].Classic = 1, 1 }},
		{"classic", NotReady, func(in *Input) { in.Count.Classic, in.Count.Source = 1, "lines" }},
		{"traefik_old", NotReady, func(in *Input) { in.Version = "3.4.5" }},
		{"conflict", NotReady, func(in *Input) {
			in.Routers = append(in.Routers, Router{Name: "other@docker", Rule: "PathPrefix(`/x`) && Host(`W.test`)", Proto: "http", EntryPoints: []string{"websecure"}, TLS: true, Options: "strict@file"})
			in.Count.Routers = append(in.Count.Routers, Seen{Router: "other@docker", PQ: 50})
		}},
	} {
		in := good()
		tc.change(&in)
		r := Check(in, i18n.Null)
		if r.Result != tc.result || !slices.Contains(codes(r), tc.code) {
			t.Errorf("%s: %s %v", tc.code, r.Result, codes(r))
		}
		for _, x := range r.Reasons {
			if x.Text == "" || strings.Contains(x.Text, "%(") {
				t.Errorf("%s says %q", x.Code, x.Text)
			}
		}
	}
	in := good()
	in.Routers = append(in.Routers, Router{Name: "vault@file", Proto: "tcp", TLS: true, Passthrough: true})
	if r := Check(in, i18n.Null); r.Result != Ready || !slices.Equal(r.Hidden.Passthrough.List, []string{"vault@file"}) {
		t.Errorf("passthrough changes nothing: %s %+v", r.Result, r.Hidden)
	}
}

func TestProfilesNameTheirRoutes(t *testing.T) {
	in := good()
	in.Version = "3.7.16"
	in.Profiles = []Profile{{Name: "strict", File: "a.yml", MinVersion: "VersionTLS13", Curves: []string{"X25519MLKEM768"}}, {Name: "mixed", Curves: []string{"X25519MLKEM768", "X25519"}}, {Name: "old", Curves: []string{"X25519"}, ClientCerts: true}, {Name: "wrong", Curves: []string{"MLKEM1024"}}}
	in.Routers = []Router{{Name: "a@file", Proto: "http", TLS: true, Options: "strict@file"}, {Name: "b@docker", Proto: "http", TLS: true, Options: "strict@file"}, {Name: "c@docker", Proto: "tcp", TLS: true}, {Name: "d@k8s", Proto: "http", TLS: true, Options: "own@kubernetescrd"}, {Name: "e@file", Proto: "http"}, {Name: "f@file", Proto: "tcp", TLS: true, Passthrough: true}}
	got := map[string]string{}
	for i, p := range Check(in, i18n.Null).Profiles {
		got[p.Name] = fmt.Sprintf("%s%v%v", p.State, p.Routes.List, p.ClientCerts)
		if i == 0 && p.Name != "default" {
			t.Errorf("default comes first, not %s", p.Name)
		}
	}
	want := map[string]string{"default": "default[c@docker]false", "strict": "strict[a@file b@docker]false", "mixed": "preferred[]false", "old": "classic[]true", "wrong": "refused[]false", "own@kubernetescrd": "unknown[d@k8s]false"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
}

func TestClassicRoutersComeWithTheirNumbers(t *testing.T) {
	in := good()
	in.Count.Classic = 7
	in.Count.Routers = []Seen{{Router: "web@file", EntryPoint: "websecure", PQ: 90, Classic: 2, LastClassic: "2027-01-19T00:00:00Z"}, {Router: "tv@docker", EntryPoint: "websecure", Classic: 5}, {Router: "ok@file", PQ: 50}}
	r := Check(in, i18n.Null)
	if len(r.Classic) != 2 || r.Classic[0].Router != "tv@docker" || r.Classic[1] != (classicRow{"web@file", "websecure", 2, 92, "2027-01-19T00:00:00Z"}) || r.Reasons[0].Text != "7 requests came without post-quantum encryption. Those clients would be refused" {
		t.Errorf("%+v %+v", r.Classic, r.Reasons)
	}
	in.Routers[0].Name = "websecure-web@file"
	in.Count.Classic = 0
	for name, tc := range map[string]struct {
		seen  Seen
		other string
		quiet int
	}{
		"renamed for a conflict": {Seen{Router: "web@file", EntryPoint: "websecure", PQ: 500, Conflicted: 500}, "", 0},
		"no conflict in the log": {Seen{Router: "web@file", EntryPoint: "websecure", PQ: 500}, "", 1},
		"another route has it":   {Seen{Router: "web@file", EntryPoint: "websecure", PQ: 500, Conflicted: 500}, "web@file", 1},
		"another entry point":    {Seen{Router: "web@file", EntryPoint: "internal", PQ: 500, Conflicted: 500}, "", 1},
	} {
		own := in
		own.Routers = slices.Clone(in.Routers)
		if own.Count.Routers = []Seen{tc.seen}; tc.other != "" {
			own.Routers = append(own.Routers, Router{Name: tc.other, Proto: "http", EntryPoints: []string{"websecure"}, TLS: true})
		}
		if r := Check(own, i18n.Null); r.Quiet.All != tc.quiet || tc.quiet == 1 && r.Quiet.List[0] != "websecure-web@file" {
			t.Errorf("%s: %+v", name, r.Quiet)
		}
	}
}

func TestRoutersTraefikRenamedForAConflict(t *testing.T) {
	in := good()
	in.Routers = []Router{{Name: "websecure-conflicted-a@file", Rule: "Host(`w.test`)", Proto: "http", EntryPoints: []string{"websecure"}, TLS: true, Options: "default"}, {Name: "websecure-conflicted-b@file", Rule: "Host(`w.test`)", Proto: "http", EntryPoints: []string{"websecure"}, TLS: true, Options: "default"}}
	in.Count.Routers = []Seen{{Router: "a@file", PQ: 50}, {Router: "b@file", PQ: 1}}
	r := Check(in, i18n.Null)
	if r.Result != NotReady || len(r.Conflict) != 1 || r.Conflict[0].Routes[0].Router != "a@file" || !slices.Equal(r.Quiet.List, []string{"b@file"}) || !r.Reasons[0].Stops || r.Reasons[1].Stops {
		t.Errorf("%s %+v %+v %+v", r.Result, r.Conflict, r.Quiet, r.Reasons)
	}
}

func TestHostsOfRules(t *testing.T) {
	for rule, want := range map[string][]string{
		"Host(`a.test`)": {"a.test"}, "Host(`A.test`) || Host(`b.test`)": {"a.test", "b.test"}, "Host(`a.test`, `b.test`)": {"a.test", "b.test"}, `Host("a.test") && Path("/x")`: {"a.test"},
		"!Host(`a.test`) && Host(`b.test`)": {"b.test"}, "HostRegexp(`.*`)": nil, "HostSNI(`a`)": nil, "PathPrefix(`/a`)": nil, "": nil, "Host(`": nil,
	} {
		if got := HostsOf(rule); !slices.Equal(got, want) {
			t.Errorf("%s: %v", rule, got)
		}
	}
}

func TestTheAnswerStaysSmallAndEscapes(t *testing.T) {
	in := good()
	for i := range 3000 {
		name := fmt.Sprintf("<img src=x>%d@docker", i)
		in.Routers = append(in.Routers, Router{Name: name, Rule: "Host(`same.test`)", Proto: "http", EntryPoints: []string{"websecure"}, TLS: true, Options: fmt.Sprintf("p%d@file", i)})
		in.Count.Routers = append(in.Count.Routers, Seen{Router: name, Classic: 1})
		in.Backends = append(in.Backends, Backend{Name: name})
	}
	raw, err := json.Marshal(Check(in, i18n.Null))
	if err != nil || len(raw) > 200_000 || strings.Contains(string(raw), "<img") {
		t.Errorf("%d bytes, %v", len(raw), err)
	}
}

func TestTheClientTableHasDatesAndSources(t *testing.T) {
	if _, err := time.Parse("2006-01-02", ClientsChecked); err != nil {
		t.Error(err)
	}
	names := map[string]bool{}
	for _, c := range clients {
		if name := c.name(i18n.Null); name == "" || c.Since.ID == "" || names[name] || c.Source == "" && !strings.HasPrefix(c.Since.ID, "Not known") {
			t.Errorf("%+v", c)
		}
		names[c.name(i18n.Null)] = true
	}
}

func TestMostRoutesUnusedIsNoResult(t *testing.T) {
	for _, tc := range []struct {
		used, unused int
		want         string
	}{{2, 0, Ready}, {2, 1, Unused}, {1, 1, Unused}, {1, 2, CannotTell}, {0, 1, CannotTell}, {3, 4, CannotTell}, {4, 4, Unused}} {
		in := good()
		in.Routers, in.Count.Routers = nil, []Seen{{Router: "gone@file", PQ: 1}}
		for i := range tc.used + tc.unused {
			name := fmt.Sprintf("r%d@file", i)
			in.Routers = append(in.Routers, Router{Name: name, Proto: "http", EntryPoints: []string{"websecure"}, TLS: true})
			if i < tc.used {
				in.Count.Routers = append(in.Count.Routers, Seen{Router: name, EntryPoint: "websecure", PQ: 50})
			}
		}
		if r := Check(in, i18n.Null); r.Result != tc.want {
			t.Errorf("%d used, %d unused: %s", tc.used, tc.unused, r.Result)
		}
	}
}

func TestARotatedLogIsSaid(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(c *Count)
		want   string
	}{
		"rotated yesterday":      {func(c *Count) { c.Rotated, c.Start = true, "2027-01-19T00:00:00Z" }, "rotated"},
		"new log":                {func(c *Count) { c.Start = "2027-01-19T00:00:00Z" }, "short"},
		"long log, little HTTPS": {func(c *Count) { c.Rotated, c.Start = true, "2027-01-01T00:00:00Z" }, "short"},
		"large log, part read":   {func(c *Count) { c.Rotated, c.Whole, c.Start = true, false, "2027-01-19T00:00:00Z" }, "short"},
		"no date":                {func(c *Count) { c.Rotated = true }, "short"},
	} {
		in := good()
		in.Count.Days = days(0, 1, 500)
		tc.change(in.Count)
		if r := Check(in, i18n.Null); r.Result != CannotTell || codes(r)[0] != tc.want {
			t.Errorf("%s: %v", name, codes(r))
		}
	}
	in := good()
	in.Count.Rotated, in.Count.Start = true, "2027-01-19T00:00:00Z"
	if r := Check(in, i18n.Null); r.Result != Ready {
		t.Error("rotation alone changes the result")
	}
}

func TestAFurtherEntryPointNobodyUsedIsNamed(t *testing.T) {
	in := good()
	in.Routers[0].EntryPoints = []string{"websecure", "internal"}
	r := Check(in, i18n.Null)
	if r.Result != Ready || len(r.Notes) != 1 || r.Notes[0].Code != "entrypoints" || !strings.Contains(r.Notes[0].Text, "web@file (internal)") {
		t.Errorf("%s %+v", r.Result, r.Notes)
	}
	in.Count.Routers = append(in.Count.Routers, Seen{Router: "web@file", EntryPoint: "internal", PQ: 1})
	if r := Check(in, i18n.Null); len(r.Notes) != 0 {
		t.Errorf("%+v", r.Notes)
	}
}

func TestTheRouteKeptOpenDoesNotDecide(t *testing.T) {
	in := good()
	in.Open = "tm-compatible"
	in.Routers = append(in.Routers, Router{Name: "tm@file", Proto: "http", EntryPoints: []string{"websecure"}, TLS: true, Options: "tm-compatible@file"})
	in.Count.Classic = 4
	in.Count.Routers = append(in.Count.Routers, Seen{Router: "tm@file", EntryPoint: "websecure", Classic: 4})
	if r := Check(in, i18n.Null); r.Result != Ready || len(r.Classic) != 0 || r.Period.Classic != 0 {
		t.Errorf("%s %v %+v", r.Result, codes(r), r.Classic)
	}
	in.Count.Classic++
	in.Count.Routers[0].Classic = 1
	if r := Check(in, i18n.Null); r.Result != NotReady || r.Period.Classic != 1 || len(r.Classic) != 1 {
		t.Errorf("%s %+v", r.Result, r.Period)
	}
	in.Routers[len(in.Routers)-1].Options = "other@file"
	if r := Check(in, i18n.Null); r.Period.Classic != 5 {
		t.Errorf("only the profile made for it: %+v", r.Period)
	}
}
