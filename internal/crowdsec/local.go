package crowdsec

import (
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

const (
	AlertWindow      = "10m"
	pollLimit        = 200
	summaryScenarios = 4
)

func lowered(v any) string { return pyurl.PyLower(settings.PyStrip(text(v))) }

func isLocal(alert any) bool {
	scope := lowered(get(get(alert, "source"), "scope"))
	if scope == "capi" || strings.HasPrefix(scope, "lists:") || scope == "lists" {
		return false
	}
	decisions, _ := get(alert, "decisions").([]any)
	known := false
	for _, d := range decisions {
		switch lowered(get(d, "origin")) {
		case "":
		case "crowdsec":
			return true
		default:
			known = true
		}
	}
	return !known
}

func quoteWindow(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '/' || ch == '_' || ch == '.' || ch == '-' || ch == '~' || ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' {
			b.WriteByte(ch)
			continue
		}
		b.WriteString("%" + strings.ToUpper(strconv.FormatUint(uint64(ch)>>4, 16)+strconv.FormatUint(uint64(ch)&15, 16)))
	}
	return b.String()
}

func (q *Query) LocalAlerts(since string) []any {
	if !q.HasMachine() {
		return nil
	}
	if since == "" {
		since = "15m"
	}
	if since = settings.PyStrip(since); since == "" {
		since = "15m"
	}
	v, _ := q.machine("GET", "/v1/alerts?since="+quoteWindow(since)+"&origin=crowdsec&with_decisions=false&limit="+strconv.Itoa(pollLimit), nil)
	rows, _ := v.([]any)
	var out []any
	for _, a := range rows {
		if isMap(a) && isLocal(a) {
			out = append(out, a)
		}
	}
	return out
}

func plural(one, many string, n int64, params ...i18n.Param) *i18n.Spec {
	return &i18n.Spec{ID: one, Plural: &many, N: n, Params: params}
}

func WindowLabel(since string) any {
	window := pyurl.PyLower(settings.PyStrip(since))
	if window == "" {
		return ""
	}
	_, size := utf8.DecodeLastRuneInString(window)
	unit, number := window[len(window)-size:], window[:len(window)-size]
	for _, r := range number {
		if !unicode.IsDigit(r) {
			return window
		}
	}
	v, ok := wholeNumber(number)
	if !ok {
		return window
	}
	n, small := v.(int64)
	if !small {
		return window
	}
	switch unit {
	case "s":
		return plural("%(num)d second", "%(num)d seconds", n)
	case "m":
		return plural("%(num)d minute", "%(num)d minutes", n)
	case "h":
		return plural("%(num)d hour", "%(num)d hours", n)
	case "d":
		return plural("%(num)d day", "%(num)d days", n)
	}
	return window
}

func scenarioOf(alert any) string {
	s := settings.PyStrip(text(get(alert, "scenario")))
	if s == "" {
		return "unknown"
	}
	return strings.TrimPrefix(s, "crowdsecurity/")
}

func addressOf(alert any) string {
	source := get(alert, "source")
	v := get(source, "ip")
	if !settings.Truthy(v) {
		v = get(source, "value")
	}
	return settings.PyStrip(text(v))
}

func eventsOf(alert any) int64 {
	v := get(alert, "events_count")
	if !settings.Truthy(v) {
		return 0
	}
	n, err := settings.PyIntCall(v)
	if err != nil || settings.IntCmp(n, 0) < 0 {
		return 0
	}
	if small, ok := n.(int64); ok {
		return small
	}
	return math.MaxInt64
}

func add(a, b int64) int64 {
	if s := new(big.Int).Add(big.NewInt(a), big.NewInt(b)); s.IsInt64() {
		return s.Int64()
	}
	return math.MaxInt64
}

func flag(cc string) string {
	r := []rune(cc)
	if len(r) != 2 || !unicode.IsLetter(r[0]) || !unicode.IsLetter(r[1]) {
		return ""
	}
	return string([]rune{0x1F1E6 + r[0] - 65, 0x1F1E6 + r[1] - 65})
}

func originDetail(alert any) string {
	source := get(alert, "source")
	var bits []string
	if cn := settings.PyStrip(text(get(source, "cn"))); cn != "" {
		if f := flag(strings.ToUpper(cn)); f != "" {
			cn = f
		}
		bits = append(bits, cn)
	}
	name, num := settings.PyStrip(text(get(source, "as_name"))), settings.PyStrip(text(get(source, "as_number")))
	switch {
	case name != "" && num != "":
		bits = append(bits, "AS"+num+" "+name)
	case name != "":
		bits = append(bits, name)
	case num != "":
		bits = append(bits, "AS"+num)
	}
	return strings.Join(bits, ", ")
}

type sourceCount struct {
	events    int64
	scenarios map[string]int64
}

func sortedKeys[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func scenarioList(m map[string]int64) any {
	names := sortedKeys(m)
	shown := names[:min(len(names), summaryScenarios)]
	joined := strings.Join(shown, ", ")
	if rest := len(names) - len(shown); rest > 0 {
		return plural("%(names)s and %(num)d more", "%(names)s and %(num)d more", int64(rest), i18n.Param{Key: "names", Value: joined})
	}
	return joined
}

func Summarise(alerts []any, window any) *i18n.Spec {
	sources, scenarios, detail := map[string]*sourceCount{}, map[string]int64{}, map[string]string{}
	for _, a := range alerts {
		scenario, ip, events := scenarioOf(a), addressOf(a), eventsOf(a)
		scenarios[scenario] = add(scenarios[scenario], events)
		if ip == "" {
			continue
		}
		s := sources[ip]
		if s == nil {
			s = &sourceCount{scenarios: map[string]int64{}}
			sources[ip] = s
		}
		s.events = add(s.events, events)
		s.scenarios[scenario] = add(s.scenarios[scenario], events)
		if detail[ip] == "" {
			detail[ip] = originDetail(a)
		}
	}
	if len(sources) == 0 {
		return nil
	}
	total, worst := int64(0), ""
	for _, ip := range sortedKeys(sources) {
		total = add(total, sources[ip].events)
		if worst == "" || sources[ip].events > sources[worst].events {
			worst = ip
		}
	}
	source := worst
	if where := detail[worst]; where != "" {
		source += " (" + where + ")"
	}
	p := func(k string, v any) i18n.Param { return i18n.Param{Key: k, Value: v} }
	scenarioCount := plural("%(num)d scenario", "%(num)d scenarios", int64(len(scenarios)))
	eventCount := plural("%(num)d event", "%(num)d events", total)
	names := scenarioList(scenarios)
	labelled := window != nil && window != ""
	if len(sources) == 1 {
		params := []i18n.Param{p("source", source), p("scenarios", scenarioCount), p("events", eventCount)}
		if labelled {
			return &i18n.Spec{ID: "%(source)s tripped %(scenarios)s, %(events)s in the last %(window)s: %(list)s",
				Params: append(params, p("window", window), p("list", names))}
		}
		return &i18n.Spec{ID: "%(source)s tripped %(scenarios)s, %(events)s: %(list)s", Params: append(params, p("list", names))}
	}
	ranked := sortedKeys(sources[worst].scenarios)
	top := ranked[0]
	for _, name := range ranked {
		if sources[worst].scenarios[name] > sources[worst].scenarios[top] {
			top = name
		}
	}
	params := []i18n.Param{p("sources", plural("%(num)d source", "%(num)d sources", int64(len(sources)))), p("scenarios", scenarioCount), p("events", eventCount)}
	rest := []i18n.Param{p("source", source), p("scenario", top), p("source_events", plural("%(num)d event", "%(num)d events", sources[worst].events)), p("list", names)}
	if labelled {
		return &i18n.Spec{ID: "%(sources)s tripped %(scenarios)s, %(events)s in the last %(window)s. " +
			"Worst: %(source)s, %(scenario)s, %(source_events)s. Scenarios: %(list)s", Params: append(append(params, p("window", window)), rest...)}
	}
	return &i18n.Spec{ID: "%(sources)s tripped %(scenarios)s, %(events)s. " +
		"Worst: %(source)s, %(scenario)s, %(source_events)s. Scenarios: %(list)s", Params: append(params, rest...)}
}
