package routes

import (
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func (p *Parsed) Broken() bool { return p.ReadError || p.Error != nil || len(p.Dropped) > 0 }

func HasServiceRows(ledger yamlrt.Map) bool {
	return slices.ContainsFunc(ledger, func(it yamlrt.Item) bool { return strings.Contains(it.Key, "svc::") })
}

func StaleServiceRows(ledger, disabled yamlrt.Map, files []*Parsed) (stale []string, err error) {
	defer guard(&err, nil)
	live, any := map[string]bool{}, false
	for _, f := range files {
		any = any || f.Display.Len() > 0
		for _, proto := range protos {
			for _, name := range sectionOf(f.Display, proto, "services").keys() {
				live[name] = true
			}
		}
	}
	if !any {
		return nil, nil
	}
	off := plainDict(disabled)
	for _, key := range off.keys() {
		if agent, _ := snapshotScope(key); agent == "" {
			for _, ref := range snapshotRefs(&Dict{Keys: []string{key}, M: off.M}, "") {
				live[beforeAt(refText(ref.in.M[ref.key]))] = true
			}
		}
	}
	for _, it := range ledger {
		name, ours := strings.CutPrefix(it.Key, "svc::")
		row, _ := it.Value.(yamlrt.Map)
		if kind, _ := row.Get("kind"); ours && kind == "composite-service" && !live[name] {
			stale = append(stale, it.Key)
		}
	}
	return stale, nil
}

func OwnedServices(ledger yamlrt.Map, agentID string) (children, parents []any) {
	children, parents = []any{}, []any{}
	prefix := svcLedgerKey("", agentID)
	names := map[bool][]string{}
	for _, it := range ledger {
		name, ours := strings.CutPrefix(it.Key, prefix)
		row, _ := it.Value.(yamlrt.Map)
		if kind, _ := row.Get("kind"); !ours || kind != "composite-service" {
			continue
		}
		child, _ := row.Get("child")
		names[child == true] = append(names[child == true], name)
	}
	slices.Sort(names[true])
	slices.Sort(names[false])
	return append(children, anyList(names[true])...), append(parents, anyList(names[false])...)
}
