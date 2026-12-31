package readiness

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/tlsnames"
)

const (
	Ready      = "ready"
	NotReady   = "not_ready"
	CannotTell = "cannot_tell"

	FewestDays     = 7
	FewestRequests = 1000
	FewestPerRoute = 20
	OldestDays     = 2

	shownNames = 50
	bothNames  = 5
)

type Router struct {
	Name, Rule, Proto, Provider, Service string
	EntryPoints                          []string
	TLS, Passthrough, Unlogged           bool
	Options                              string
	conflicted                           bool
}

type Profile struct {
	Name, File, MinVersion string
	Curves                 []string
	ClientCerts            bool
}

type Backend struct {
	Name, Kind, File, MinVersion string
	Curves                       []string
}

type Seen struct {
	Router      string `json:"router"`
	EntryPoint  string `json:"entryPoint"`
	PQ          int64  `json:"pq"`
	Classic     int64  `json:"classic"`
	Other       int64  `json:"other"`
	Without     int64  `json:"without"`
	Conflicted  int64  `json:"conflicted"`
	LastClassic string `json:"lastClassic"`
}

func (s Seen) all() int64 { return s.PQ + s.Classic + s.Other + s.Without }

type Count struct {
	Known   bool   `json:"known"`
	Reason  string `json:"reason"`
	Source  string `json:"source"`
	From    string `json:"from"`
	To      string `json:"to"`
	Lines   int64  `json:"lines"`
	Whole   bool   `json:"whole"`
	PQ      int64  `json:"pq"`
	Classic int64  `json:"classic"`
	Other   int64  `json:"other"`
	Without int64  `json:"without"`
	Rest    Seen   `json:"rest"`
	Routers []Seen `json:"routers"`
}

type Input struct {
	Now          time.Time
	Version      string
	Count        *Count
	Routers      []Router
	RoutersKnown bool
	Profiles     []Profile
	Backends     []Backend
	ConfigKnown  bool
	Filtered     bool
	Internals    bool
}

type names struct {
	List []string `json:"list"`
	All  int      `json:"all"`
}

func few(list []string) names {
	slices.Sort(list)
	list = slices.Compact(list)
	return names{List: append([]string{}, list[:min(len(list), shownNames)]...), All: len(list)}
}

type Reason struct {
	Code    string `json:"code"`
	Text    string `json:"text"`
	Routers *names `json:"routers,omitempty"`
	Stops   bool   `json:"stops"`
	spec    *i18n.Spec
}

type profileRow struct {
	Name        string `json:"name"`
	File        string `json:"file"`
	State       string `json:"state"`
	Routes      names  `json:"routes"`
	ClientCerts bool   `json:"clientCerts"`
	Own         bool   `json:"own"`
}

type conflictRow struct {
	Host       string     `json:"host"`
	EntryPoint string     `json:"entryPoint"`
	Routes     []usedWith `json:"routes"`
}

type usedWith struct {
	Router  string `json:"router"`
	Profile string `json:"profile"`
}

type classicRow struct {
	Router      string `json:"router"`
	EntryPoint  string `json:"entryPoint"`
	Classic     int64  `json:"classic"`
	Requests    int64  `json:"requests"`
	LastClassic string `json:"lastClassic"`
}

type backendRow struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	File  string `json:"file"`
	State string `json:"state"`
}

type clientRow struct {
	Name   string `json:"name"`
	Since  string `json:"since"`
	Source string `json:"source"`
}

type Result struct {
	OK       bool          `json:"ok"`
	Result   string        `json:"result"`
	Reasons  []Reason      `json:"reasons"`
	Version  versionRow    `json:"version"`
	Period   periodRow     `json:"period"`
	Profiles []profileRow  `json:"profiles"`
	Conflict []conflictRow `json:"conflicts"`
	Classic  []classicRow  `json:"classic"`
	Quiet    names         `json:"quiet"`
	Hidden   hiddenRow     `json:"hidden"`
	Backends []backendRow  `json:"backends"`
	Clients  clientTable   `json:"clients"`
	Limits   limits        `json:"limits"`
}

type versionRow struct {
	Version  string   `json:"version"`
	Known    bool     `json:"known"`
	Default  bool     `json:"default"`
	Strict   []string `json:"strict"`
	LogsItem bool     `json:"logsCurve"`
}

type periodRow struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Days     int    `json:"days"`
	Requests int64  `json:"requests"`
	PQ       int64  `json:"pq"`
	Classic  int64  `json:"classic"`
	Source   string `json:"source"`
}

type hiddenRow struct {
	TCP         names `json:"tcp"`
	Unlogged    names `json:"unlogged"`
	Passthrough names `json:"passthrough"`
}

type clientTable struct {
	Checked string      `json:"checked"`
	List    []clientRow `json:"list"`
}

type limits struct {
	Days     int `json:"days"`
	Requests int `json:"requests"`
	PerRoute int `json:"perRoute"`
}

func state(minVersion string, curves []string, s tlsnames.Support) string {
	if len(curves) == 0 {
		return "default"
	}
	if len(s.Refused(curves)) > 0 && s.Known && !s.Newer {
		return "refused"
	}
	pq := len(slices.DeleteFunc(slices.Clone(curves), func(c string) bool { return tlsnames.Classic(c) }))
	switch pq {
	case len(curves):
		return "strict"
	case 0:
		return "classic"
	}
	return "preferred"
}

func profileOf(r Router) string {
	name, provider, _ := strings.Cut(cmp.Or(r.Options, "default"), "@")
	if provider == "" || provider == "file" {
		return name
	}
	return r.Options
}

func (in Input) conflicts() []conflictRow {
	type place struct{ entryPoint, host string }
	found, split := map[place][]usedWith{}, map[place]bool{}
	for _, r := range in.Routers {
		if r.Proto != "http" || !r.TLS {
			continue
		}
		for _, ep := range r.EntryPoints {
			for _, host := range hostsOf(r.Rule) {
				at := place{ep, host}
				found[at] = append(found[at], usedWith{r.Name, profileOf(r)})
				split[at] = split[at] || r.conflicted
			}
		}
	}
	out := []conflictRow{}
	for at, used := range found {
		if !split[at] && !slices.ContainsFunc(used, func(u usedWith) bool { return u.Profile != used[0].Profile }) {
			continue
		}
		slices.SortFunc(used, func(a, b usedWith) int { return cmp.Compare(a.Router, b.Router) })
		out = append(out, conflictRow{Host: at.host, EntryPoint: at.entryPoint, Routes: used[:min(len(used), shownNames)]})
	}
	slices.SortFunc(out, func(a, b conflictRow) int {
		return cmp.Or(cmp.Compare(a.Host, b.Host), cmp.Compare(a.EntryPoint, b.EntryPoint))
	})
	return out[:min(len(out), shownNames)]
}

func (in Input) profiles(s tlsnames.Support) []profileRow {
	used := map[string][]string{}
	for _, r := range in.Routers {
		if r.TLS && !r.Passthrough && r.Proto != "udp" {
			used[profileOf(r)] = append(used[profileOf(r)], r.Name)
		}
	}
	out, own := []profileRow{}, map[string]bool{}
	for _, p := range in.Profiles {
		if own[p.Name] {
			continue
		}
		own[p.Name] = true
		out = append(out, profileRow{Name: p.Name, File: p.File, State: state(p.MinVersion, p.Curves, s), Routes: few(used[p.Name]), ClientCerts: p.ClientCerts, Own: true})
	}
	for name, routes := range used {
		if !own[name] {
			row := profileRow{Name: name, State: "unknown", Routes: few(routes)}
			if name == "default" && in.ConfigKnown {
				row.State = "default"
			}
			out = append(out, row)
		}
	}
	slices.SortFunc(out, func(a, b profileRow) int {
		return cmp.Or(cmp.Compare(b2i(b.Name == "default"), b2i(a.Name == "default")), cmp.Compare(a.Name, b.Name))
	})
	return out[:min(len(out), 200)]
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func baseName(r Router) string {
	if len(r.EntryPoints) == 1 {
		return strings.TrimPrefix(r.Name, r.EntryPoints[0]+"-")
	}
	return r.Name
}

func realNames(routers []Router) []Router {
	out := slices.Clone(routers)
	for i, r := range out {
		if len(r.EntryPoints) == 1 {
			out[i].Name, out[i].conflicted = strings.CutPrefix(r.Name, r.EntryPoints[0]+"-conflicted-")
		}
	}
	return out
}

func (in Input) traffic() (classic []classicRow, quiet names, hidden hiddenRow) {
	seen := map[string]int64{}
	classic = []classicRow{}
	if in.Count != nil {
		for _, s := range in.Count.Routers {
			seen[s.Router] += s.all()
			if s.Classic > 0 {
				classic = append(classic, classicRow{Router: s.Router, EntryPoint: s.EntryPoint, Classic: s.Classic, Requests: s.all(), LastClassic: s.LastClassic})
			}
		}
	}
	slices.SortFunc(classic, func(a, b classicRow) int {
		return cmp.Or(cmp.Compare(b.Classic, a.Classic), cmp.Compare(a.Router, b.Router), cmp.Compare(a.EntryPoint, b.EntryPoint))
	})
	var silent, tcp, unlogged, passed []string
	for _, r := range in.Routers {
		n := seen[r.Name]
		if real := baseName(r); real != r.Name {
			n += seen[real]
		}
		switch {
		case !r.TLS || r.Proto == "udp":
		case r.Passthrough:
			passed = append(passed, r.Name)
		case r.Proto == "tcp":
			tcp = append(tcp, r.Name)
		case r.Unlogged, strings.HasSuffix(r.Service, "@internal") && !in.Internals && n == 0:
			unlogged = append(unlogged, r.Name)
		case n < FewestPerRoute:
			silent = append(silent, r.Name)
		}
	}
	return classic, few(silent), hiddenRow{TCP: few(tcp), Unlogged: few(unlogged), Passthrough: few(passed)}
}

func param(k string, v any) i18n.Param { return i18n.Param{Key: k, Value: v} }

func (n names) shown() string {
	list := n.List[:min(len(n.List), bothNames)]
	if n.All > len(list) {
		return strings.Join(list, ", ") + " (+" + strconv.Itoa(n.All-len(list)) + ")"
	}
	return strings.Join(list, ", ")
}

func (in Input) reasons(s tlsnames.Support, r *Result) (out []Reason) {
	stop := func(code string, spec *i18n.Spec, routers *names) {
		out = append(out, Reason{Code: code, spec: spec, Routers: routers, Stops: true})
	}
	doubt := func(code string, spec *i18n.Spec, routers *names) {
		out = append(out, Reason{Code: code, spec: spec, Routers: routers})
	}
	c := in.Count
	if s.Known && len(s.Strict()) == 0 {
		stop("traefik_old", &i18n.Spec{ID: "Traefik %(version)s cannot require post-quantum encryption. Update to 3.7.23, 3.8.3 or newer", Params: []i18n.Param{param("version", r.Version.Version)}}, nil)
	}
	if len(r.Classic) > 0 || c != nil && c.Classic > 0 {
		var routers []string
		for _, x := range r.Classic {
			routers = append(routers, x.Router)
		}
		list := few(routers)
		n := c.Classic
		many := "%(num)d requests came without post-quantum encryption. Those clients would be refused"
		stop("classic", &i18n.Spec{ID: "%(num)d request came without post-quantum encryption. That client would be refused", Plural: &many, N: n}, &list)
	}
	if len(r.Conflict) > 0 {
		var hosts []string
		for _, x := range r.Conflict {
			hosts = append(hosts, x.Host)
		}
		stop("conflict", &i18n.Spec{ID: "Routes on one host use different TLS profiles, so Traefik uses the profile default for all of them: %(hosts)s. Give them the same profile first",
			Params: []i18n.Param{param("hosts", few(hosts).shown())}}, nil)
	}
	if !s.Known {
		doubt("version", text("The version of Traefik is not known"), nil)
	}
	if !in.RoutersKnown {
		doubt("routers", text("Traefik did not say which routes it serves"), nil)
	}
	if !in.ConfigKnown {
		doubt("config", text("The config files cannot be read"), nil)
	}
	if c == nil {
		return append(out, Reason{Code: "count", spec: text("The access log could not be counted")})
	}
	if !c.Known {
		return append(out, Reason{Code: "count_" + cmp.Or(c.Reason, "no_tls"), spec: whyNot(c.Reason)})
	}
	if c.Source == "lines" {
		doubt("old_agent", text("This agent is older and only sends the last lines of its log"), nil)
	}
	if in.Filtered {
		doubt("filtered", text("The static config filters the access log, so some requests are missing"), nil)
	}
	if r.Period.Days < FewestDays {
		doubt("short", &i18n.Spec{ID: "The access log covers less than %(days)s days. Devices that connect rarely are not in it yet", Params: []i18n.Param{param("days", int64(FewestDays))}}, nil)
	}
	if to, err := time.Parse(time.RFC3339, c.To); err != nil || in.Now.Sub(to) > OldestDays*24*time.Hour {
		doubt("stale", text("The last request in the access log is more than two days old"), nil)
	}
	if r.Period.Requests < FewestRequests {
		doubt("few", &i18n.Spec{ID: "There are fewer than %(requests)s requests, too few to judge", Params: []i18n.Param{param("requests", int64(FewestRequests))}}, nil)
	}
	if c.Without > 0 {
		many := "%(num)d requests have no key exchange in the log"
		doubt("without", &i18n.Spec{ID: "%(num)d request has no key exchange in the log", Plural: &many, N: c.Without}, nil)
	}
	if c.Other > 0 {
		many := "%(num)d requests used a key exchange Traefik Manager does not know"
		doubt("other", &i18n.Spec{ID: "%(num)d request used a key exchange Traefik Manager does not know", Plural: &many, N: c.Other}, nil)
	}
	if r.Quiet.All > 0 {
		many := "%(num)d routes had almost no requests, so nobody knows who uses them"
		doubt("quiet", &i18n.Spec{ID: "%(num)d route had almost no requests, so nobody knows who uses it", Plural: &many, N: int64(r.Quiet.All)}, &r.Quiet)
	}
	unseen := append(slices.Clone(r.Hidden.TCP.List), r.Hidden.Unlogged.List...)
	if all := r.Hidden.TCP.All + r.Hidden.Unlogged.All; all > 0 {
		many := "%(num)d routes are never in the access log, but would change too"
		list := few(unseen)
		list.All = all
		doubt("hidden", &i18n.Spec{ID: "%(num)d route is never in the access log, but would change too", Plural: &many, N: int64(all)}, &list)
	}
	return out
}

func whyNot(reason string) *i18n.Spec {
	switch reason {
	case "no_path":
		return text("No access log was found, so nobody knows which clients connect")
	case "unreadable":
		return text("The access log cannot be read, so nobody knows which clients connect")
	case "not_json":
		return text("The access log is not JSON. Only then does Traefik write the key exchange")
	case "too_old":
		return text("This Traefik does not write the key exchange to the access log. Traefik 3.7.23, 3.8.3 and newer do")
	case "no_field":
		return text("The access log does not contain the key exchange")
	case "no_requests":
		return text("There is no request in the access log yet")
	}
	return text("There is no encrypted request in the access log yet")
}

func days(from, to string) int {
	a, err1 := time.Parse(time.RFC3339, from)
	b, err2 := time.Parse(time.RFC3339, to)
	if err1 != nil || err2 != nil || b.Before(a) {
		return 0
	}
	return int(b.Sub(a) / (24 * time.Hour))
}

func Check(in Input, t *i18n.Translations) *Result {
	in.Routers = realNames(in.Routers)
	s := tlsnames.SupportOf(in.Version)
	r := &Result{OK: true, Version: versionRow{Version: strings.TrimPrefix(in.Version, "v"), Known: s.Known, Default: s.Default, Strict: append([]string{}, s.Strict()...), LogsItem: s.LogsCurve},
		Profiles: in.profiles(s), Conflict: in.conflicts(), Backends: []backendRow{}, Reasons: []Reason{},
		Limits: limits{FewestDays, FewestRequests, FewestPerRoute}, Clients: clientTable{Checked: ClientsChecked}}
	if c := in.Count; c != nil {
		r.Period = periodRow{From: c.From, To: c.To, Days: days(c.From, c.To), Requests: c.PQ + c.Classic + c.Other + c.Without, PQ: c.PQ, Classic: c.Classic, Source: c.Source}
	}
	r.Classic, r.Quiet, r.Hidden = in.traffic()
	for _, b := range in.Backends {
		r.Backends = append(r.Backends, backendRow{b.Name, b.Kind, b.File, state(b.MinVersion, b.Curves, s)})
	}
	r.Backends = r.Backends[:min(len(r.Backends), shownNames)]
	for _, c := range clients {
		r.Clients.List = append(r.Clients.List, clientRow{c.name(t), i18n.Render(c.Since, t), c.Source})
	}
	r.Reasons = append(r.Reasons, in.reasons(s, r)...)
	r.Result = Ready
	for i, reason := range r.Reasons {
		r.Reasons[i].Text = i18n.Render(reason.spec, t)
		if reason.Stops {
			r.Result = NotReady
		} else if r.Result == Ready {
			r.Result = CannotTell
		}
	}
	r.Classic = r.Classic[:min(len(r.Classic), shownNames)]
	return r
}
