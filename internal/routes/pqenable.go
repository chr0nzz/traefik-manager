package routes

import (
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func (er *editRun) ownBack(agentID, name, proto string, saved yamlrt.Map, texts [][2]string) (_ yamlrt.Map, same bool, after func(*EditResult)) {
	row, nothing := pqRow(er.env.Ledger, agentID), func(*EditResult) {}
	was := rowText(rowMap(row, "old"), name)
	if proto != "http" || was == "" || strictRow(row) || rowNumber(row, "until") > 0 {
		return saved, true, nothing
	}
	router, _ := mapGet(saved, "router", nil).(yamlrt.Map)
	tls, isMap := mapGet(router, "tls", nil).(yamlrt.Map)
	gives := isMap && ownName(shownText(mapGet(tls, "options", nil)), ownFiles) == defaultProfile
	lost := gives && !er.stillStrong(was, rowMap(rowMap(row, "own"), name), texts)
	if gives && !lost {
		saved = setItem(copyMap(saved), "router", setItem(copyMap(router), "tls", setItem(copyMap(tls), "options", was)))
	}
	return saved, !gives || lost, func(res *EditResult) {
		more := map[string]any{"old": delItem(copyMap(rowMap(row, "old")), name), "own": delItem(copyMap(rowMap(row, "own")), name)}
		if gives && !lost {
			more["returned"] = anyList(sortedSet(append(profileTexts(asPlainList(row, "returned")), name)))
		}
		if lost {
			res.Body["warnings"] = []any{er.msg("%(site)s: its TLS profile %(profile)s is gone or accepts more than before, so it uses the profile default now", p("site", name), p("profile", was))}
		}
		next, key := rowWith(row, more), pqLedgerKey(agentID)
		_, chosen := next.Get("sites")
		if !chosen && len(rowMap(next, "old")) == 0 && len(profileTexts(asPlainList(next, "keep"))) == 0 {
			res.LedgerAfter = delItem(copyMap(er.env.Ledger), key)
		} else {
			res.LedgerAfter = setItem(copyMap(er.env.Ledger), key, next)
		}
		res.SaveLedger = true
	}
}

func (er *editRun) stillStrong(profile string, then yamlrt.Map, texts [][2]string) bool {
	var found, def []*Dict
	for _, one := range texts {
		f, err := ParseTextContext(er.r.env.Ctx, er.r.budget, one[0], one[1])
		if err != nil || f.Broken() {
			continue
		}
		options := sectionOf(f.Display, "tls", "options")
		if d, isMap := options.M[profile].(*Dict); isMap {
			found = append(found, d)
		}
		if d, isMap := options.M[defaultProfile].(*Dict); isMap {
			def = append(def, d)
		}
	}
	if len(then) == 0 && len(def) == 1 {
		then = traitsOf(def[0])
	}
	return len(found) == 1 && !weakerThan(found[0], then)
}
