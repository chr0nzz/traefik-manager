package notify

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const QueueMax = 500

type category struct {
	key   string
	label *i18n.Spec
}

func categorySpec(label string) *i18n.Spec {
	return &i18n.Spec{ID: label, Ctx: "notification category"}
}

var categories = []category{
	{"config", categorySpec("Config")}, {"backup", categorySpec("Backups")}, {"security", categorySpec("Security")},
	{"traefik", categorySpec("Traefik")}, {"certs", categorySpec("Certificates")}, {"crowdsec", categorySpec("CrowdSec")},
	{"agent", categorySpec("Agents")}, {"update", categorySpec("Updates")},
}

func categoryNamed(key string) (category, bool) {
	for _, c := range categories {
		if c.key == key {
			return c, true
		}
	}
	return category{}, false
}

var severityRank = map[string]int{"info": 0, "success": 0, "warning": 1, "error": 2}

func (s *Store) outgoing() *i18n.Translations {
	if s.Catalogs == nil || s.Settings == nil {
		return i18n.Null
	}
	cur := s.Settings.Load()
	tag, _ := cur.Get("default_language")
	str, _ := tag.(string)
	return s.Catalogs.For(str)
}

func categoryLabel(key string, tr *i18n.Translations) string {
	known, ok := categoryNamed(key)
	if !ok {
		return pyTitle(key)
	}
	return i18n.Render(known.label, tr)
}

func pyTitle(s string) string {
	var b strings.Builder
	prev := false
	for _, r := range s {
		u := string(r)
		if prev {
			b.WriteString(strings.ToLower(u))
		} else {
			b.WriteString(strings.ToTitle(u))
		}
		prev = strings.ToLower(u) != strings.ToUpper(u)
	}
	return b.String()
}

func channelsOf(cur yamlrt.Map) []yamlrt.Map {
	raw, _ := cur.Get("notification_channels")
	list, _ := raw.([]any)
	var out []yamlrt.Map
	for _, c := range list {
		if m, ok := c.(yamlrt.Map); ok {
			out = append(out, m)
		}
	}
	return out
}

func field(c yamlrt.Map, k string, def any) any {
	if v, ok := c.Get(k); ok {
		return v
	}
	return def
}

func wants(c yamlrt.Map, typ, category string) bool {
	if !settings.Truthy(field(c, "enabled", true)) {
		return false
	}
	if cats, _ := field(c, "categories", nil).([]any); len(cats) > 0 {
		found := false
		for _, x := range cats {
			if x == category {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	floor := severityRank[settings.PyStr(field(c, "min_severity", "info"))]
	return severityRank[typ] >= floor
}

func InQuietHours(window string, when time.Time) bool {
	if window == "" || !strings.Contains(window, "-") {
		return false
	}
	startS, endS, _ := strings.Cut(window, "-")
	parse := func(s string) (int, int, bool) {
		parts := strings.Split(settings.PyStrip(s), ":")
		if len(parts) != 2 {
			return 0, 0, false
		}
		h, err1 := pyAtoi(parts[0])
		m, err2 := pyAtoi(parts[1])
		return h, m, err1 && err2
	}
	sh, sm, ok1 := parse(startS)
	eh, em, ok2 := parse(endS)
	if !ok1 || !ok2 {
		return false
	}
	lt := when.Local()
	cur := lt.Hour()*60 + lt.Minute()
	start, end := sh*60+sm, eh*60+em
	if start == end {
		return false
	}
	if start < end {
		return start <= cur && cur < end
	}
	return cur >= start || cur < end
}

func pyAtoi(s string) (int, bool) {
	v, err := settings.PyIntCall(s)
	n, small := v.(int64)
	return int(n), err == nil && small
}

func OneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s)
}

func (s *Store) fire(typ, msg, ts, category string) {
	if s.Settings == nil {
		return
	}
	for _, ch := range channelsOf(s.Settings.Load()) {
		func() {
			defer func() {
				if r := recover(); r != nil {
					s.warnf("Channel delivery raised: %v", r)
				}
			}()
			if !wants(ch, typ, category) {
				return
			}
			quiet := InQuietHours(settings.PyStr(field(ch, "quiet_hours", "")), s.now())
			breaks := settings.Truthy(field(ch, "break_through", false)) && typ == "error"
			id := settings.PyStr(field(ch, "id", ""))
			if quiet && !breaks {
				s.queueAdd(id, typ, msg, ts, category)
				return
			}
			if settings.PyStr(field(ch, "digest", "immediate")) != "immediate" {
				s.queueAdd(id, typ, msg, ts, category)
				return
			}
			s.Deliver(ch, typ, msg, ts, category)
		}()
	}
}

func (s *Store) Deliver(ch yamlrt.Map, typ, msg, ts, category string) bool {
	name := OneLine(settings.PyStr(field(ch, "name", nil)))
	if missing := MissingFields(ch); len(missing) > 0 {
		s.warnf("Channel %s is missing %s", name, strings.Join(missing, ", "))
		return false
	}
	source := ""
	if _, ok := categoryNamed(category); ok {
		source = categoryLabel(category, s.outgoing())
	}
	if source == "" {
		source = DefaultTitle
	}
	if s.Sender == nil {
		return false
	}
	ok, err := s.Sender.Send(ch, typ, source, msg, ts)
	if !ok {
		s.warnf("Channel %s delivery failed: %s", name, OneLine(err))
	}
	return ok
}

func (s *Store) queuePath() string {
	return filepath.Join(filepath.Dir(s.Path), "notification_queue.json")
}

func (s *Store) queueRead() yamlrt.Map {
	b, err := os.ReadFile(s.queuePath())
	if err != nil {
		return yamlrt.Map{}
	}
	v, err := yamlrt.DecodeJSON(b)
	if err != nil {
		return yamlrt.Map{}
	}
	m, ok := settings.FromJSON(v).(yamlrt.Map)
	if !ok {
		return yamlrt.Map{}
	}
	return m
}

func (s *Store) queueWrite(q yamlrt.Map) {
	path := s.queuePath()
	tmp := fmt.Sprintf("%s.tmp.%d", path, os.Getpid())
	err := writeNew(tmp, []byte(PyJSONDump(q)))
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		s.warnf("Failed to write the notification queue")
	}
}

func (s *Store) queueAdd(channelID, typ, msg, ts, category string) {
	if channelID == "" {
		return
	}
	unlock := s.lock()
	defer unlock()
	q := s.queueRead()
	now := float64(s.now().UnixNano()) / 1e9
	held, _ := field(q, channelID, nil).(yamlrt.Map)
	if _, ok := q.Get(channelID); !ok || held == nil {
		held = yamlrt.Map{{Key: "items", Value: []any{}}, {Key: "dropped", Value: int64(0)}, {Key: "started", Value: now}}
	}
	if _, ok := held.Get("started"); !ok {
		held = append(held, yamlrt.Item{Key: "started", Value: now})
	}
	items, _ := field(held, "items", nil).([]any)
	if len(items) >= QueueMax {
		d, _ := asInt(field(held, "dropped", int64(0)))
		held = set(held, "dropped", d+1)
	} else {
		items = append(items, yamlrt.Map{
			{Key: "type", Value: typ}, {Key: "msg", Value: msg}, {Key: "ts", Value: ts},
			{Key: "category", Value: category}, {Key: "at", Value: now},
		})
		held = set(held, "items", items)
	}
	q = set(q, channelID, held)
	s.queueWrite(q)
}
