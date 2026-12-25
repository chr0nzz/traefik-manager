package notify

import (
	"context"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	FlushInterval = time.Minute
	queueMaxAge   = 86400
)

var digestSeconds = map[string]float64{"hourly": 3600, "daily": 86400}

type report struct {
	channel yamlrt.Map
	id      string
	typ     string
	text    string
	ts      string
	sent    []yamlrt.Map
	dropped int64
}

func maps(v any) []yamlrt.Map {
	list, _ := v.([]any)
	var out []yamlrt.Map
	for _, item := range list {
		if m, ok := item.(yamlrt.Map); ok {
			out = append(out, m)
		}
	}
	return out
}

func asFloat(v any) (float64, bool) {
	if f, ok := v.(float64); ok {
		return f, true
	}
	n, ok := asInt(v)
	return float64(n), ok
}

func itemEpoch(item yamlrt.Map) (float64, bool) {
	if at, ok := asFloat(get(item, "at")); ok {
		return at, true
	}
	t, ok := parseTS(field(item, "ts", ""))
	return float64(t.Unix()), ok
}

func digestPeriod(ch yamlrt.Map) float64 {
	return digestSeconds[strings.ToLower(settings.PyStrip(settings.PyStr(field(ch, "digest", "immediate"))))]
}

func freshItems(ch yamlrt.Map, items []yamlrt.Map, now float64) []yamlrt.Map {
	cutoff := now - max(queueMaxAge, 2*digestPeriod(ch))
	var out []yamlrt.Map
	for _, item := range items {
		if at, ok := itemEpoch(item); ok && at >= cutoff {
			out = append(out, item)
		}
	}
	return out
}

func digestDue(ch, held yamlrt.Map, now float64) bool {
	period := digestPeriod(ch)
	started, ok := asFloat(get(held, "started"))
	return period == 0 || !ok || now-started >= period
}

func textOf(item yamlrt.Map, k string) string { return settings.PyStr(field(item, k, "")) }

func BuildReport(items []yamlrt.Map, dropped int64, tr *i18n.Translations) string {
	if len(items) == 0 {
		return ""
	}
	groups := map[string][]yamlrt.Map{}
	var seen []string
	for _, item := range items {
		cat := settings.PyStr(orEmpty(get(item, "category")))
		if groups[cat] == nil {
			seen = append(seen, cat)
		}
		groups[cat] = append(groups[cat], item)
	}
	var order []string
	for _, known := range categories {
		if groups[known.key] != nil {
			order = append(order, known.key)
		}
	}
	for _, cat := range seen {
		if _, known := categoryNamed(cat); !known {
			order = append(order, cat)
		}
	}
	lines := []string{i18n.Render(&i18n.Spec{ID: "Summary %(start)s to %(end)s", Params: []i18n.Param{
		{Key: "start", Value: textOf(items[0], "ts")}, {Key: "end", Value: textOf(items[len(items)-1], "ts")}}}, tr)}
	events := "%(label)s: %(num)d events, latest %(message)s"
	for _, cat := range order {
		rows := groups[cat]
		params := []i18n.Param{{Key: "label", Value: categoryLabel(cat, tr)}, {Key: "message", Value: textOf(rows[len(rows)-1], "msg")}}
		if len(rows) == 1 {
			lines = append(lines, i18n.Render(&i18n.Spec{ID: "%(label)s: %(message)s", Params: params}, tr))
			continue
		}
		lines = append(lines, i18n.Render(&i18n.Spec{ID: "%(label)s: %(num)d event, latest %(message)s", Plural: &events, N: int64(len(rows)), Params: params}, tr))
	}
	if dropped > 0 {
		more := "and %(num)d more"
		lines = append(lines, i18n.Render(&i18n.Spec{ID: more, Plural: &more, N: dropped}, tr))
	}
	return strings.Join(lines, "\n")
}

func (s *Store) FlushQueue(ctx context.Context, only string, force bool) int {
	if s.Settings == nil || !s.flushing.TryLock() {
		return 0
	}
	defer s.flushing.Unlock()
	cur, unreadable := s.Settings.LoadState()
	if cur == nil || unreadable != "" {
		return 0
	}
	sent := 0
	for _, r := range s.dueReports(channelsOf(cur), only, force) {
		if ctx.Err() != nil {
			break
		}
		if s.Deliver(r.channel, r.typ, r.text, r.ts, "") {
			s.settle(r)
			sent++
		}
	}
	return sent
}

func (s *Store) dueReports(channels []yamlrt.Map, only string, force bool) []report {
	byID := map[string]yamlrt.Map{}
	for _, ch := range channels {
		byID[settings.PyStr(field(ch, "id", ""))] = ch
	}
	tr := s.outgoing()
	now := float64(s.now().UnixNano()) / 1e9
	unlock := s.lock()
	defer unlock()
	queue := s.queueRead()
	keep := yamlrt.Map{}
	changed := false
	var due []report
	for _, it := range queue {
		if only != "" && it.Key != only {
			keep = append(keep, it)
			continue
		}
		ch := byID[it.Key]
		if ch == nil || !settings.Truthy(field(ch, "enabled", true)) {
			changed = true
			continue
		}
		held, _ := it.Value.(yamlrt.Map)
		if !force && (InQuietHours(settings.PyStr(field(ch, "quiet_hours", "")), s.now()) || !digestDue(ch, held, now)) {
			keep = append(keep, it)
			continue
		}
		all := maps(get(held, "items"))
		items := freshItems(ch, all, now)
		if len(items) == 0 {
			changed = true
			continue
		}
		if len(items) != len(all) {
			held = set(held, "items", anyList(items))
			changed = true
		}
		keep = append(keep, yamlrt.Item{Key: it.Key, Value: held})
		dropped, _ := asInt(get(held, "dropped"))
		worst := items[0]
		for _, item := range items {
			if severityRank[textOf(item, "type")] > severityRank[textOf(worst, "type")] {
				worst = item
			}
		}
		due = append(due, report{channel: ch, id: it.Key, typ: settings.PyStr(field(worst, "type", "info")), text: BuildReport(items, dropped, tr),
			ts: textOf(items[len(items)-1], "ts"), sent: items, dropped: dropped})
	}
	if changed {
		s.queueWrite(keep)
	}
	return due
}

func anyList(items []yamlrt.Map) []any {
	out := make([]any, len(items))
	for i, item := range items {
		out[i] = item
	}
	return out
}

func (s *Store) settle(r report) {
	unlock := s.lock()
	defer unlock()
	queue := s.queueRead()
	held, ok := get(queue, r.id).(yamlrt.Map)
	if !ok {
		return
	}
	var left []yamlrt.Map
	next := 0
	for _, item := range maps(get(held, "items")) {
		if next < len(r.sent) && PyJSONDump(item) == PyJSONDump(r.sent[next]) {
			next++
			continue
		}
		left = append(left, item)
	}
	if len(left) == 0 {
		out := yamlrt.Map{}
		for _, it := range queue {
			if it.Key != r.id {
				out = append(out, it)
			}
		}
		s.queueWrite(out)
		return
	}
	dropped, _ := asInt(get(held, "dropped"))
	held = set(held, "items", anyList(left))
	held = set(held, "dropped", max(0, dropped-r.dropped))
	if at, ok := itemEpoch(left[0]); ok {
		held = set(held, "started", at)
	}
	s.queueWrite(set(queue, r.id, held))
}
