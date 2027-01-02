package monitor

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	agentsEvery   = 2 * time.Minute
	eventsEvery   = 2 * time.Minute
	eventsShown   = 10
	maxEvents     = 4 << 20
	maxEventText  = 500
	maxEventKind  = 64
	maxBootLength = 200
)

func (c *Checks) checkAgents(ctx context.Context, s *State) ([]Alert, error) {
	servers, known := c.servers()
	if !known {
		return nil, nil
	}
	draft := s.Draft("agents")
	found := each(c, ctx, servers, agentWorkers, func(ctx context.Context, a *server) string {
		switch c.reachable(ctx, a) {
		case no:
			return "down"
		case yes:
			switch c.keyAccepted(ctx, a) {
			case yes:
				return "up"
			case no:
				return "badkey"
			case refused:
				return "weak"
			}
		}
		return ""
	})
	state := yamlrt.Map{}
	var out []Alert
	for i, a := range servers {
		status := found[i]
		if status == "" {
			continue
		}
		before, _ := draft.Get(a.id)
		if up, isBool := before.(bool); isBool {
			before = map[bool]string{true: "up", false: "down"}[up]
		}
		state = put(state, a.id, status)
		switch {
		case before == status:
		case status == "badkey":
			out = append(out, alert("error", "agent", "", say("Agent %(name)s rejected the API key - rotate it in Settings or fix TMA_API_KEY on the agent", p("name", a.name))))
		case status == "weak":
			out = append(out, alert("error", "agent", "", say("The address of agent %(name)s no longer offers post-quantum encryption, so its key is not sent", p("name", a.name))))
		case status == "down":
			out = append(out, alert("error", "agent", "", say("Agent %(name)s is unreachable", p("name", a.name))))
		case before != nil:
			out = append(out, alert("success", "agent", "", say("Agent %(name)s is back online", p("name", a.name))))
		}
	}
	ids := agentIDs(servers)
	for _, it := range draft.items() {
		if _, done := state.Get(it.Key); !done && ids[it.Key] {
			state = append(state, it)
		}
	}
	draft.Replace(state)
	s.Commit(draft)
	return out, nil
}

var eventLabels = map[string]string{"git": "git backup", "restart": "restart", "backup": "backup", "storage": "storage"}

func eventLabel(kind string) any {
	if label := eventLabels[kind]; label != "" {
		return &i18n.Spec{ID: label, Ctx: "agent event"}
	}
	if kind = tidy(kind, maxEventKind); kind != "" {
		return kind
	}
	return &i18n.Spec{ID: "agent", Ctx: "agent event"}
}

func whole(v any) int64 {
	if !settings.Truthy(v) {
		return 0
	}
	n, err := settings.PyIntCall(v)
	if err != nil {
		return 0
	}
	small, _ := n.(int64)
	return max(0, small)
}

func bootOf(v any) string {
	text, isText := v.(string)
	if !isText && settings.Truthy(v) {
		text = settings.PyStr(v)
	}
	if len(text) > maxBootLength {
		return ""
	}
	return text
}

func cursor(stored any) (boot string, id int64) {
	if m, isMap := stored.(yamlrt.Map); isMap {
		return bootOf(get(m, "boot")), whole(get(m, "id"))
	}
	return "", whole(stored)
}

func cursorValue(boot string, id int64) yamlrt.Map {
	out := yamlrt.Map{{Key: "boot", Value: nil}, {Key: "id", Value: id}}
	if boot != "" {
		out[0].Value = boot
	}
	return out
}

func percent(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		ch := text[i]
		if ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || strings.IndexByte("_.-~", ch) >= 0 {
			b.WriteByte(ch)
			continue
		}
		b.WriteString("%" + strings.ToUpper(strconv.FormatInt(int64(ch>>4), 16)+strconv.FormatInt(int64(ch&15), 16)))
	}
	return b.String()
}

type polled struct {
	next   any
	events []any
}

func (c *Checks) events(ctx context.Context, a *server, path string) (yamlrt.Map, bool) {
	resp, err := c.ask(ctx, a, path, maxEvents)
	if err != nil || resp.Status != http.StatusOK {
		return nil, false
	}
	v, err := decodeAnswer(resp.Body)
	m, isMap := v.(yamlrt.Map)
	return m, err == nil && isMap
}

func (c *Checks) pollEvents(ctx context.Context, a *server, stored any) polled {
	keep := polled{next: stored}
	if !c.usable(ctx, a) {
		if stored == nil && (a.up == no || a.keyOK == no) {
			keep.next = int64(0)
		}
		return keep
	}
	boot, since := cursor(stored)
	path := "/api/events?since=" + strconv.FormatInt(since, 10)
	if boot != "" {
		path += "&boot=" + percent(boot)
	}
	data, ok := c.events(ctx, a, path)
	if !ok {
		if ctx.Err() == nil {
			keep.next = cursorValue(boot, since)
		}
		return keep
	}
	events, _ := get(data, "events").([]any)
	latest, replied := whole(get(data, "latest")), bootOf(get(data, "boot"))
	out := polled{next: cursorValue(replied, latest)}
	if stored == nil {
		return out
	}
	if (replied == "" || boot == "") && latest < since {
		events = nil
		if latest > 0 {
			again, ok := c.events(ctx, a, "/api/events?since=0")
			if !ok {
				out.next = cursorValue(replied, 0)
				return out
			}
			events, _ = get(again, "events").([]any)
			if b := bootOf(get(again, "boot")); b != "" {
				replied = b
			}
			out.next = cursorValue(replied, whole(get(again, "latest")))
		}
	}
	out.events = events
	return out
}

func (c *Checks) checkAgentEvents(ctx context.Context, s *State) ([]Alert, error) {
	servers, known := c.servers()
	if !known {
		return nil, nil
	}
	draft := s.Draft("agent_events")
	before := map[string]any{}
	for _, it := range draft.items() {
		before[it.Key] = it.Value
	}
	found := make([]*polled, len(servers))
	for i, r := range each(c, ctx, servers, agentWorkers, func(ctx context.Context, a *server) *polled {
		r := c.pollEvents(ctx, a, before[a.id])
		return &r
	}) {
		found[i] = r
	}
	state := yamlrt.Map{}
	var out []Alert
	for i, a := range servers {
		r := found[i]
		if r == nil {
			r = &polled{next: before[a.id]}
		}
		if r.next != nil {
			state = put(state, a.id, r.next)
		}
		for _, item := range r.events[max(0, len(r.events)-eventsShown):] {
			text := textOf(get(item, "message"), maxEventText)
			if text == "" {
				continue
			}
			kind := ""
			if v := get(item, "kind"); settings.Truthy(v) {
				kind = settings.PyStr(v)
			}
			out = append(out, alert("error", "agent", "", say("%(agent)s: %(label)s - %(message)s", p("agent", a.name), p("label", eventLabel(kind)), p("message", text))))
		}
		if more := len(r.events) - eventsShown; more > 0 {
			many := "%(agent)s: %(num)d more failures not shown, check the agent log"
			out = append(out, alert("error", "agent", "", &i18n.Spec{ID: "%(agent)s: %(num)d more failure not shown, check the agent log",
				Plural: &many, N: int64(more), Params: []i18n.Param{p("agent", a.name)}}))
		}
	}
	draft.Replace(state)
	s.Commit(draft)
	return out, nil
}
