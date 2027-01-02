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
	Unused     = "unused_routes"
	NotReady   = "not_ready"
	CannotTell = "cannot_tell"

	FewestDays     = 7
	FewestRequests = 200
	FewestPerRoute = 20
	FewestPerDay   = 2
	OldestDays     = 2
	LongestAgo     = 60

	shownNames = 50
	bothNames  = 5
)

type Router struct {
	Name, Rule, Proto, Provider, Service string
	EntryPoints                          []string
	TLS, Passthrough, Unlogged           bool
	Options, Problem                     string
	Conflicted, Down                     bool
	Priority                             int64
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
	Left        Part   `json:"left"`
	Search      int64  `json:"search"`
}

type Part struct {
	PQ      int64 `json:"pq"`
	Classic int64 `json:"classic"`
	Other   int64 `json:"other"`
	Without int64 `json:"without"`
}

func (p Part) all() int64 { return p.PQ + p.Classic + p.Other + p.Without }

func (s Seen) all() int64 { return s.PQ + s.Classic + s.Other + s.Without }

type Day struct {
	Day     string `json:"day"`
	First   string `json:"first"`
	Last    string `json:"last"`
	PQ      int64  `json:"pq"`
	Classic int64  `json:"classic"`
	Other   int64  `json:"other"`
	Left    Part   `json:"left"`
	Search  int64  `json:"search"`
}

type Curve struct {
	Name  string `json:"name"`
	N     int64  `json:"n"`
	Stray int64  `json:"stray"`
	Left  int64  `json:"left"`
	PQ    bool   `json:"pq"`
}

type Count struct {
	Behind  bool    `json:"behind"`
	Rotated bool    `json:"rotated"`
	Start   string  `json:"start"`
	Broken  int64   `json:"broken"`
	Unclear int64   `json:"unclear"`
	Older   int64   `json:"older"`
	Later   int64   `json:"later"`
	Stray   Seen    `json:"stray"`
	Left    Part    `json:"left"`
	Bots    int64   `json:"bots"`
	Home    int64   `json:"strayHome"`
	Search  int64   `json:"search"`
	Days    []Day   `json:"days"`
	Curves  []Curve `json:"curves"`
	Known   bool    `json:"known"`
	Reason  string  `json:"reason"`
	Source  string  `json:"source"`
	Whole   bool    `json:"whole"`
	PQ      int64   `json:"pq"`
	Classic int64   `json:"classic"`
	Other   int64   `json:"other"`
	Routers []Seen  `json:"routers"`
}

type Input struct {
	Now          time.Time
	Version      string
	Count        *Count
	Saved        *Saved
	Routers      []Router
	RoutersKnown bool
	Profiles     []Profile
	Backends     []Backend
	ConfigKnown  bool
	StaticKnown  bool
	Filtered     bool
	Internals    bool
}

type Names struct {
	List []string `json:"list"`
	All  int      `json:"all"`
}

func Few(list []string) Names {
	slices.Sort(list)
	list = slices.Compact(list)
	return Names{List: append([]string{}, list[:min(len(list), shownNames)]...), All: len(list)}
}

type Reason struct {
	Code    string `json:"code"`
	Text    string `json:"text"`
	Routers *Names `json:"routers,omitempty"`
	Stops   bool   `json:"stops"`
	spec    *i18n.Spec
}

type Note struct {
	Code  string `json:"code"`
	Text  string `json:"text"`
	Since string `json:"since,omitempty"`
	spec  *i18n.Spec
}

type ProfileRow struct {
	Name        string `json:"name"`
	File        string `json:"file"`
	State       string `json:"state"`
	Routes      Names  `json:"routes"`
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
	Notes    []Note        `json:"notes"`
	Stray    strayRow      `json:"stray"`
	Version  versionRow    `json:"version"`
	Period   periodRow     `json:"period"`
	Profiles []ProfileRow  `json:"profiles"`
	Conflict []conflictRow `json:"conflicts"`
	Classic  []classicRow  `json:"classic"`
	Quiet    Names         `json:"quiet"`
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
	onDays   int64
	live     string
}

type strayRow struct {
	Requests int64 `json:"requests"`
	Classic  int64 `json:"classic"`
}

type hiddenRow struct {
	TCP         Names `json:"tcp"`
	Unlogged    Names `json:"unlogged"`
	Passthrough Names `json:"passthrough"`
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

func ProfileOf(r Router) string {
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
			for _, host := range HostsOf(r.Rule) {
				at := place{ep, host}
				found[at] = append(found[at], usedWith{r.Name, ProfileOf(r)})
				split[at] = split[at] || r.Conflicted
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

func (in Input) profiles(s tlsnames.Support) []ProfileRow {
	used := map[string][]string{}
	for _, r := range in.Routers {
		if r.TLS && !r.Passthrough && r.Proto != "udp" {
			used[ProfileOf(r)] = append(used[ProfileOf(r)], r.Name)
		}
	}
	out, own := []ProfileRow{}, map[string]bool{}
	for _, p := range in.Profiles {
		if own[p.Name] {
			continue
		}
		own[p.Name] = true
		out = append(out, ProfileRow{Name: p.Name, File: p.File, State: state(p.MinVersion, p.Curves, s), Routes: Few(used[p.Name]), ClientCerts: p.ClientCerts, Own: true})
	}
	for name, routes := range used {
		if !own[name] {
			row := ProfileRow{Name: name, State: "unknown", Routes: Few(routes)}
			if name == "default" && in.ConfigKnown {
				row.State = "default"
			}
			out = append(out, row)
		}
	}
	slices.SortFunc(out, func(a, b ProfileRow) int {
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

func RealNames(routers []Router) []Router {
	out := slices.Clone(routers)
	for i, r := range out {
		if len(r.EntryPoints) == 1 {
			out[i].Name, out[i].Conflicted = strings.CutPrefix(r.Name, r.EntryPoints[0]+"-conflicted-")
		}
	}
	return out
}

func (in Input) traffic(past savedDays) (classic []classicRow, quiet Names, hidden hiddenRow) {
	open := in.openRoutes()
	seen, renamed, taken := map[string]int64{}, map[[2]string]int64{}, map[string]bool{}
	for _, r := range in.Routers {
		taken[r.Name] = true
	}
	classic = []classicRow{}
	if live := in.Count; live != nil || len(past.routes) > 0 {
		var rows []Seen
		if live != nil {
			rows = live.Routers
		}
		for _, s := range past.routers(rows) {
			seen[s.Router] += s.all()
			if s.Conflicted > 0 {
				renamed[[2]string{s.EntryPoint, s.Router}] += s.Conflicted
			}
			if s.Classic > 0 && s.Router != "" && !open[s.Router] {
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
		if len(r.EntryPoints) == 1 {
			if real, is := strings.CutPrefix(r.Name, r.EntryPoints[0]+"-"); is && !taken[real] {
				n += renamed[[2]string{r.EntryPoints[0], real}]
			}
		}
		switch {
		case !r.TLS || r.Proto == "udp":
		case r.Passthrough:
			passed = append(passed, r.Name)
		case r.Proto == "tcp":
			tcp = append(tcp, r.Name)
		case r.Unlogged, strings.HasSuffix(r.Service, "@internal") && !in.Internals && n == 0:
			unlogged = append(unlogged, r.Name)
		case n < FewestPerRoute && !open[r.Name]:
			silent = append(silent, r.Name)
		}
	}
	return classic, Few(silent), hiddenRow{TCP: Few(tcp), Unlogged: Few(unlogged), Passthrough: Few(passed)}
}

func (in Input) openRoutes() map[string]bool {
	out := map[string]bool{}
	for _, r := range in.Routers {
		if r.TLS && !r.Conflicted && ProfileOf(r) != "default" {
			out[r.Name] = true
		}
	}
	return out
}

func param(k string, v any) i18n.Param { return i18n.Param{Key: k, Value: v} }

func (n Names) shown() string {
	list := n.List[:min(len(n.List), bothNames)]
	if n.All > len(list) {
		return strings.Join(list, ", ") + " (+" + strconv.Itoa(n.All-len(list)) + ")"
	}
	return strings.Join(list, ", ")
}

func (in Input) reasons(s tlsnames.Support, r *Result, past savedDays) (out []Reason) {
	stop := func(code string, spec *i18n.Spec, routers *Names) {
		out = append(out, Reason{Code: code, spec: spec, Routers: routers, Stops: true})
	}
	doubt := func(code string, spec *i18n.Spec, routers *Names) {
		out = append(out, Reason{Code: code, spec: spec, Routers: routers})
	}
	c := in.Count
	if s.Known && len(s.Strict()) == 0 {
		stop("traefik_old", &i18n.Spec{ID: "Traefik %(version)s cannot require post-quantum encryption. Update to 3.7.23, 3.8.3 or newer", Params: []i18n.Param{param("version", r.Version.Version)}}, nil)
	}
	if r.Period.Classic > 0 {
		var routers []string
		for _, x := range r.Classic {
			routers = append(routers, x.Router)
		}
		list := Few(routers)
		many := "%(num)d requests came without post-quantum encryption. Those clients would be refused"
		stop("classic", &i18n.Spec{ID: "%(num)d request came without post-quantum encryption. That client would be refused", Plural: &many, N: r.Period.Classic}, &list)
	}
	refused, unnamed, which := in.refusedCurves(s)
	if refused > 0 {
		many := "%(num)d requests used %(names)s, which this Traefik refuses when it only takes post-quantum encryption"
		stop("curve", &i18n.Spec{ID: "%(num)d request used %(names)s, which this Traefik refuses when it only takes post-quantum encryption", Plural: &many, N: refused, Params: []i18n.Param{param("names", which.shown())}}, nil)
	}
	if len(r.Conflict) > 0 {
		var hosts []string
		for _, x := range r.Conflict {
			hosts = append(hosts, x.Host)
		}
		stop("conflict", &i18n.Spec{ID: "Routes on one host use different TLS profiles, so Traefik uses the profile default for all of them: %(hosts)s. Give them the same profile first",
			Params: []i18n.Param{param("hosts", Few(hosts).shown())}}, nil)
	}
	if !s.Known {
		doubt("version", text("The version of Traefik is not known"), nil)
	}
	if !in.RoutersKnown {
		doubt("routers", text("Traefik did not say which routes it serves"), nil)
	}
	if in.RoutersKnown && !slices.ContainsFunc(in.Routers, func(x Router) bool { return x.TLS && !x.Passthrough && x.Proto != "udp" }) {
		doubt("no_routes", text("Traefik serves no route with TLS"), nil)
	}
	if !in.ConfigKnown {
		doubt("config", text("The config files cannot be read"), nil)
	}
	if c == nil {
		return append(out, Reason{Code: "count", spec: text("The access log could not be counted")})
	}
	if !c.Known && !(past.beside && (c.Reason == "no_requests" || c.Reason == "no_tls")) {
		return append(out, Reason{Code: "count_" + cmp.Or(c.Reason, "no_tls"), spec: whyNot(c.Reason)})
	}
	if c.Source == "lines" {
		doubt("old_agent", text("This agent is older and only sends the last lines of its log"), nil)
	}
	if in.Filtered {
		doubt("filtered", text("The static config filters the access log, so some requests are missing"), nil)
	}
	if c.Behind {
		doubt("behind", text("The access log is still being read. Check again in a moment"), nil)
	}
	if c.Broken > 0 {
		many := "%(num)d lines of the access log cannot be read"
		doubt("broken", &i18n.Spec{ID: "%(num)d line of the access log cannot be read", Plural: &many, N: c.Broken}, nil)
	}
	if c.Unclear > 0 {
		many := "%(num)d lines of the access log do not say whether the request was encrypted"
		doubt("unclear", &i18n.Spec{ID: "%(num)d line of the access log does not say whether the request was encrypted", Plural: &many, N: c.Unclear}, nil)
	}
	if len(past.routes) == 0 && !slices.ContainsFunc(c.Routers, func(x Seen) bool { return x.Router != "" }) {
		doubt("no_names", text("The access log does not contain the names of the routes"), nil)
	}
	few := r.Period.Days < FewestDays
	switch {
	case in.Saved != nil && in.Saved.Filling && !in.Saved.Old:
		doubt("filling", text("The saved days are still being counted. Check again in a moment"), nil)
	case few && in.Saved != nil && in.Saved.Old:
		doubt("no_days", text("This agent cannot count the days. Update the agent, then Traefik Manager counts them by itself"), nil)
	case few:
		doubt("short", &i18n.Spec{ID: "Traefik Manager has counted %(n)s of %(days)s days with encrypted requests. It goes on counting by itself", Params: []i18n.Param{param("n", int64(r.Period.Days)), param("days", int64(FewestDays))}}, nil)
	}
	if to, err := time.Parse(time.RFC3339, r.Period.To); err != nil || in.Now.Sub(to) > OldestDays*24*time.Hour {
		doubt("stale", text("The last encrypted request in the access log is more than two days old"), nil)
	}
	if r.Period.onDays < FewestRequests {
		doubt("few", &i18n.Spec{ID: "There are fewer than %(requests)s encrypted requests, too few to judge", Params: []i18n.Param{param("requests", int64(FewestRequests))}}, nil)
	}
	if c.Later > 0 {
		many := "%(num)d requests have no key exchange in the log"
		doubt("without", &i18n.Spec{ID: "%(num)d request has no key exchange in the log", Plural: &many, N: c.Later}, nil)
	}
	if strange := c.Other - c.Stray.Other + unnamed + past.other(); strange > 0 {
		many := "%(num)d requests used a key exchange Traefik Manager does not know"
		doubt("other", &i18n.Spec{ID: "%(num)d request used a key exchange Traefik Manager does not know", Plural: &many, N: strange}, nil)
	}
	if r.Quiet.All > 0 {
		doubt("quiet", text("Nobody, or hardly anybody, used these routes yet"), &r.Quiet)
	}
	unseen := append(slices.Clone(r.Hidden.TCP.List), r.Hidden.Unlogged.List...)
	if all := r.Hidden.TCP.All + r.Hidden.Unlogged.All; all > 0 {
		many := "%(num)d routes are never in the access log, but would change too"
		list := Few(unseen)
		list.All = all
		doubt("hidden", &i18n.Spec{ID: "%(num)d route is never in the access log, but would change too", Plural: &many, N: int64(all)}, &list)
	}
	return out
}

func (in Input) mostUnused(quiet Names) bool {
	encrypted := 0
	for _, r := range in.Routers {
		if r.TLS && !r.Passthrough && r.Proto == "http" {
			encrypted++
		}
	}
	return quiet.All*2 > encrypted
}

func (in Input) unusedEntryPoints() Names {
	seen, used := map[[2]string]bool{}, map[string]int64{}
	for _, s := range in.Count.Routers {
		if s.all() > 0 {
			seen[[2]string{s.Router, s.EntryPoint}] = true
			used[s.Router] += s.all()
		}
	}
	var out []string
	for _, r := range in.Routers {
		if !r.TLS || r.Passthrough || r.Proto != "http" || r.Unlogged || used[r.Name] < FewestPerRoute ||
			!slices.ContainsFunc(r.EntryPoints, func(ep string) bool { return seen[[2]string{r.Name, ep}] }) {
			continue
		}
		for _, ep := range r.EntryPoints {
			if !seen[[2]string{r.Name, ep}] {
				out = append(out, r.Name+" ("+ep+")")
			}
		}
	}
	return Few(out)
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

func (in Input) refusedCurves(s tlsnames.Support) (refused, unnamed int64, which Names) {
	c := in.Count
	if c == nil {
		return 0, 0, Names{}
	}
	unnamed = c.PQ - c.Stray.PQ
	var list []string
	for _, x := range c.Curves {
		n := x.N - x.Stray
		if !x.PQ || n <= 0 {
			continue
		}
		unnamed -= n
		if s.Known && len(s.Strict()) > 0 && !s.StrictTakes(x.Name) {
			refused, list = refused+n, append(list, x.Name)
		}
	}
	return refused, max(0, unnamed), Few(list)
}

func (in Input) period(past savedDays) (p periodRow) {
	c := in.Count
	if c == nil {
		if len(past.days) == 0 {
			return p
		}
		c = &Count{}
	}
	p.PQ, p.Classic, p.Source = c.PQ-c.Stray.PQ, c.Classic-c.Stray.Classic, c.Source
	open := in.openRoutes()
	for _, s := range c.Routers {
		if open[s.Router] {
			p.Classic -= s.Classic
		}
	}
	for name, more := range past.routes {
		if p.PQ += more.PQ; !open[name] {
			p.Classic += more.Classic
		}
	}
	p.Requests = p.PQ + p.Classic + c.Other - c.Stray.Other + past.other()
	counted, today := map[string]bool{}, in.Now.UTC().Format(time.DateOnly)
	oldest := in.Now.UTC().AddDate(0, 0, -LongestAgo).Format(time.DateOnly)
	for _, d := range c.Days {
		first, err1 := time.Parse(time.RFC3339, d.First)
		_, err2 := time.Parse(time.RFC3339, d.Last)
		n := d.PQ + d.Classic + d.Other
		if err1 != nil || err2 != nil || first.After(in.Now) || n < FewestPerDay || counted[d.Day] || d.Day != first.UTC().Format(time.DateOnly) || d.Day > today || d.Day < oldest {
			continue
		}
		counted[d.Day], p.onDays = true, p.onDays+max(n, past.days[d.Day])
		if p.From == "" || d.First < p.From {
			p.From = d.First
		}
		p.To = max(p.To, d.Last)
	}
	p.live = p.From
	for day, n := range past.days {
		if counted[day] || n < FewestPerDay {
			continue
		}
		counted[day], p.onDays = true, p.onDays+n
		if p.From == "" || day < p.From {
			p.From = day
		}
		end := day + "T23:59:59Z"
		if now := in.Now.UTC().Format(time.RFC3339); end > now {
			end = now
		}
		p.To = max(p.To, end)
	}
	p.Days = len(counted)
	return p
}

func (in Input) notes(r *Result, past savedDays) (out []Note) {
	note := func(code string, spec *i18n.Spec, since string) {
		out = append(out, Note{Code: code, spec: spec, Since: since})
	}
	if !in.StaticKnown {
		note("static", text("Traefik Manager does not know the static config of this server. A filter there can keep requests out of the access log"), "")
	}
	strict := 0
	for _, p := range r.Profiles {
		if p.State == "strict" {
			strict += p.Routes.All
		}
	}
	if strict > 0 {
		many := "%(num)d routes already take only post-quantum encryption. Clients refused there are not in the log"
		note("strict", &i18n.Spec{ID: "%(num)d route already takes only post-quantum encryption. Clients refused there are not in the log", Plural: &many, N: int64(strict)}, "")
	}
	c := in.Count
	if c == nil || !c.Known && !past.beside {
		return out
	}
	out = append(out, in.leftOut(past)...)
	if past.beside && slices.ContainsFunc(tlsnames.Hybrids(), func(name string) bool { return !r.takes(name) }) {
		note("curve_names", text("The saved days do not say which post-quantum key exchange was used. One that this Traefik refuses is only seen in the current log"), r.Period.live)
	}
	if !c.Known {
		return out
	}
	if rest := in.unusedEntryPoints(); rest.All > 0 {
		note("entrypoints", &i18n.Spec{ID: "Nobody used these routes on a further entry point yet: %(names)s", Params: []i18n.Param{param("names", rest.shown())}}, "")
	}
	if !c.Whole && c.Source != "lines" && !(past.beside && r.Period.Days >= FewestDays) {
		note("part", text("The access log is too large, only its newest part was read. Requests in the older part may have come without post-quantum encryption"), r.Period.live)
	}
	if c.Older > 0 {
		many := "%(num)d older lines have no key exchange, from before Traefik wrote it. Only the time after them is judged"
		note("older", &i18n.Spec{ID: "%(num)d older line has no key exchange, from before Traefik wrote it. Only the time after it is judged", Plural: &many, N: c.Older}, r.Period.live)
	}
	return out
}

func (r *Result) takes(name string) bool {
	return !r.Version.Known || len(r.Version.Strict) == 0 || slices.ContainsFunc(r.Version.Strict, func(c string) bool { return strings.EqualFold(c, name) })
}

func Check(in Input, t *i18n.Translations) *Result {
	in.Routers, in.Count = RealNames(in.Routers), in.Count.judged()
	s := tlsnames.SupportOf(in.Version)
	r := &Result{OK: true, Version: versionRow{Version: strings.TrimPrefix(in.Version, "v"), Known: s.Known, Default: s.Default, Strict: append([]string{}, s.Strict()...), LogsItem: s.LogsCurve},
		Profiles: in.profiles(s), Conflict: in.conflicts(), Backends: []backendRow{}, Reasons: []Reason{},
		Limits: limits{FewestDays, FewestRequests, FewestPerRoute}, Clients: clientTable{Checked: ClientsChecked}}
	past := in.saved()
	r.Period = in.period(past)
	if c := in.Count; c != nil {
		r.Stray = strayRow{c.Stray.all(), c.Stray.Classic}
	}
	r.Classic, r.Quiet, r.Hidden = in.traffic(past)
	for _, b := range in.Backends {
		r.Backends = append(r.Backends, backendRow{b.Name, b.Kind, b.File, state(b.MinVersion, b.Curves, s)})
	}
	r.Backends = r.Backends[:min(len(r.Backends), shownNames)]
	for _, c := range clients {
		r.Clients.List = append(r.Clients.List, clientRow{c.name(t), i18n.Render(c.Since, t), c.source(t)})
	}
	r.Reasons = append(r.Reasons, in.reasons(s, r, past)...)
	r.Result = Ready
	for i, reason := range r.Reasons {
		r.Reasons[i].Text = i18n.Render(reason.spec, t)
		switch {
		case reason.Stops:
			r.Result = NotReady
		case r.Result != NotReady && (reason.Code != "quiet" || in.mostUnused(r.Quiet)):
			r.Result = CannotTell
		case r.Result == Ready:
			r.Result = Unused
		}
	}
	r.Notes = append([]Note{}, in.notes(r, past)...)
	for i, n := range r.Notes {
		r.Notes[i].Text = i18n.Render(n.spec, t)
	}
	r.Classic = r.Classic[:min(len(r.Classic), shownNames)]
	return r
}
