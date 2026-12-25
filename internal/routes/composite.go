package routes

import (
	"encoding/json"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

var compositeTypes = []string{"weighted", "mirroring", "failover"}

type compChild struct {
	service bool
	name    string
	address string
	scheme  string
	weight  int64
	percent int64
}

func pyIntOr(v any, def int64) int64 {
	switch x := v.(type) {
	case nil, yamlrt.Map, []any:
		return def
	case bool:
		if x {
			return 1
		}
		return 0
	case json.Number:
		s := x.String()
		if strings.ContainsAny(s, ".eE") {
			f, err := strconv.ParseFloat(s, 64)
			if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
				badBody(badNumber)
			}
			t := math.Trunc(f)
			if t >= 9.2e18 || t <= -9.2e18 {
				badBody(badNumber)
			}
			return int64(t)
		}
		n, ok := new(big.Int).SetString(s, 10)
		if !ok || !n.IsInt64() {
			badBody(badNumber)
		}
		return n.Int64()
	case string:
		t := settings.PyStrip(plainDigits(x))
		body := t
		if strings.HasPrefix(body, "+") || strings.HasPrefix(body, "-") {
			body = body[1:]
		}
		if body == "" || body[0] == '_' || body[len(body)-1] == '_' || strings.Contains(body, "__") {
			return def
		}
		digits := strings.ReplaceAll(body, "_", "")
		if !asciiDigits(digits) {
			return def
		}
		sign := ""
		if strings.HasPrefix(t, "-") {
			sign = "-"
		}
		n, ok := new(big.Int).SetString(sign+digits, 10)
		if !ok || !n.IsInt64() {
			badBody(badNumber)
		}
		return n.Int64()
	}
	badBody(badValue)
	return def
}

func jsonTextOr(v any, def string) string {
	if !jsonTruthy(v) {
		return def
	}
	return jsonStr(v)
}

func normaliseChildren(raw any) []compChild {
	if !jsonTruthy(raw) {
		return nil
	}
	var items []any
	switch x := raw.(type) {
	case []any:
		items = x
	case yamlrt.Map, string:
		return nil
	default:
		badBody(badValue)
	}
	var out []compChild
	for _, item := range items {
		m, ok := item.(yamlrt.Map)
		if !ok {
			continue
		}
		b := &backends{m: m}
		kind := settings.PyStrip(jsonTextOr(mapGetAny(b, "kind"), ""))
		if pyurl.PyLower(kind) == "service" {
			name := settings.PyStrip(jsonTextOr(mapGetAny(b, "name"), ""))
			if name == "" {
				continue
			}
			out = append(out, compChild{service: true, name: name,
				weight: pyIntOr(mapGetAny(b, "weight"), 1), percent: pyIntOr(mapGetAny(b, "percent"), 0)})
			continue
		}
		address := settings.PyStrip(jsonTextOr(mapGetAny(b, "address"), ""))
		if address == "" {
			continue
		}
		scheme := settings.PyStrip(jsonTextOr(mapGetAny(b, "scheme"), "http"))
		if scheme == "" {
			scheme = "http"
		}
		out = append(out, compChild{address: address, scheme: scheme,
			weight: pyIntOr(mapGetAny(b, "weight"), 1), percent: pyIntOr(mapGetAny(b, "percent"), 0)})
	}
	return out
}

func (c compChild) url() string {
	if strings.Contains(c.address, "://") {
		return c.address
	}
	return c.scheme + "://" + c.address
}

type compBuild struct {
	block *Dict
	owned *Dict
}

func lbWith(servers []any, extra *Dict) *Dict {
	lb := NewDict()
	lb.Set("servers", servers)
	for _, k := range extra.Keys {
		if v := extra.M[k]; v != nil {
			lb.Set(k, v)
		}
	}
	return lb
}

func buildComposite(routeName, kind string, children []compChild, extra *Dict) *compBuild {
	if len(children) == 0 {
		return nil
	}
	if kind == "failover" && len(children) > 2 {
		children = children[:2]
	}
	if kind == "loadBalancer" {
		var servers []any
		for _, c := range children {
			if !c.service {
				srv := NewDict()
				srv.Set("url", c.url())
				servers = append(servers, srv)
			}
		}
		if len(servers) == 0 {
			return nil
		}
		block := NewDict()
		block.Set("loadBalancer", lbWith(servers, extra))
		return &compBuild{block: block, owned: NewDict()}
	}
	known := false
	for _, t := range compositeTypes {
		if t == kind {
			known = true
		}
	}
	if !known {
		return nil
	}
	owned := NewDict()
	names := make([]string, len(children))
	for i, c := range children {
		if c.service {
			names[i] = c.name
			continue
		}
		name := routeName + "-backend-" + strconv.Itoa(i+1)
		srv := NewDict()
		srv.Set("url", c.url())
		child := NewDict()
		child.Set("loadBalancer", lbWith([]any{srv}, extra))
		owned.Set(name, child)
		names[i] = name
	}
	inner := NewDict()
	switch kind {
	case "weighted":
		list := []any{}
		for i, c := range children {
			e := NewDict()
			e.Set("name", names[i])
			e.Set("weight", c.weight)
			list = append(list, e)
		}
		inner.Set("services", list)
	case "mirroring":
		inner.Set("service", names[0])
		mirrors := []any{}
		for i := 1; i < len(children); i++ {
			e := NewDict()
			e.Set("name", names[i])
			e.Set("percent", children[i].percent)
			mirrors = append(mirrors, e)
		}
		if len(mirrors) > 0 {
			inner.Set("mirrors", mirrors)
		}
	default:
		inner.Set("service", names[0])
		if len(names) > 1 {
			inner.Set("fallback", names[1])
		}
	}
	block := NewDict()
	block.Set(kind, inner)
	return &compBuild{block: block, owned: owned}
}

var authoredKeys = []string{"services", "service", "mirrors", "fallback", "servers"}

func mergeComposite(section *Dict, parent string, b *compBuild, more ...string) {
	existing, ok := section.GetOr(parent, nil).(*Dict)
	if ok {
		for _, stale := range append(append([]string{}, compositeTypes...), "loadBalancer", "highestRandomWeight") {
			if existing.Has(stale) && !b.block.Has(stale) {
				del(existing, stale)
			}
		}
		for _, k := range b.block.Keys {
			value := b.block.M[k]
			cur, curDict := existing.GetOr(k, nil).(*Dict)
			vd, valDict := value.(*Dict)
			if curDict && valDict {
				for _, inner := range append(append([]string{}, authoredKeys...), more...) {
					if v, has := vd.Get(inner); has {
						put(cur, inner, v)
					} else if cur.Has(inner) {
						del(cur, inner)
					}
				}
			} else {
				put(existing, k, value)
			}
		}
	} else {
		put(section, parent, shallowCopy(b.block))
	}
	for _, name := range b.owned.Keys {
		childBlock := b.owned.M[name].(*Dict)
		if child, ok := section.GetOr(name, nil).(*Dict); ok {
			if clb, ok := child.GetOr("loadBalancer", nil).(*Dict); ok {
				put(clb, "servers", childBlock.M["loadBalancer"].(*Dict).M["servers"])
				continue
			}
		}
		put(section, name, childBlock)
	}
}

func placedShared(section *Dict, b *compBuild, extra *Dict) bool {
	shared := false
	for _, k := range extra.Keys {
		if _, ok := extra.M[k].(*Dict); ok {
			shared = true
		}
	}
	if !shared {
		return false
	}
	placed := 0
	for _, name := range b.owned.Keys {
		if child, ok := section.GetOr(name, nil).(*Dict); ok {
			if _, ok := child.GetOr("loadBalancer", nil).(*Dict); ok {
				continue
			}
		}
		placed++
	}
	return placed > 1
}

func (l *ledgerMap) ownsChild(name, agentID string, parents []string) bool {
	v, _ := l.m.Get(svcLedgerKey(name, agentID))
	row, ok := v.(yamlrt.Map)
	if !ok {
		return false
	}
	if child, _ := row.Get("child"); child != true {
		return false
	}
	parent, _ := row.Get("parent")
	for _, p := range parents {
		if parent == p {
			return true
		}
	}
	return false
}

func (s *saveRun) dropChildren(section *Dict, prefix string, keep *Dict, parents ...string) {
	for _, name := range append([]string{}, section.Keys...) {
		if !strings.HasPrefix(name, prefix+childMark) || keep != nil && keep.Has(name) || !s.ledger.ownsChild(name, s.rawAgentID, parents) {
			continue
		}
		del(section, name)
		s.ledger.pop(svcLedgerKey(name, s.rawAgentID))
		s.ledgerChg = true
	}
}

func compositeLedger(parent string, b *compBuild, configFile, agentID string) []yamlrt.Item {
	children := []any{}
	for _, c := range childNames(b.block) {
		children = append(children, c)
	}
	out := []yamlrt.Item{{Key: svcLedgerKey(parent, agentID), Value: yamlrt.Map{
		{Key: "kind", Value: "composite-service"}, {Key: "type", Value: compositeType(b.block)},
		{Key: "children", Value: children}, {Key: "file", Value: configFile}}}}
	for _, name := range b.owned.Keys {
		out = append(out, yamlrt.Item{Key: svcLedgerKey(name, agentID), Value: yamlrt.Map{
			{Key: "kind", Value: "composite-service"}, {Key: "type", Value: "loadBalancer"},
			{Key: "child", Value: true}, {Key: "parent", Value: parent}, {Key: "file", Value: configFile}}})
	}
	return out
}

func findCycle(section *Dict, name string, children []compChild) string {
	bare := beforeAt(name)
	for _, c := range children {
		if !c.service {
			continue
		}
		start := beforeAt(c.name)
		if start == bare {
			return start
		}
		seen := map[string]bool{}
		stack := []string{start}
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if seen[cur] {
				continue
			}
			seen[cur] = true
			var def any
			if section != nil {
				def = section.GetOr(cur, nil)
			}
			for _, nxt := range childNames(def) {
				nxt = beforeAt(nxt)
				if nxt == bare {
					return start
				}
				stack = append(stack, nxt)
			}
		}
	}
	return ""
}
