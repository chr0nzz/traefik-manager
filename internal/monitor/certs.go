package monitor

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/acmestore"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	certsEvery     = 24 * time.Hour
	maxCertAnswer  = 8 << 20
	maxCerts       = 2000
	maxCertAlerts  = 50
	maxCertName    = 253
	maxResolver    = 100
	maxKeptForever = 5000
	maxSameName    = 50
)

var (
	certDays = []int64{14, 3, 0}
	certTime = regexp.MustCompile(`^(\d{4})-(\d{1,2})-(\d{1,2})T(\d{1,2}):(\d{1,2}):(\d{1,2})Z?$`)
)

type certSource struct {
	id, name string
	certs    []acmestore.Expiry
	checked  bool
	complete bool
}

func parseExpiry(text string) (int64, bool) {
	m := certTime.FindStringSubmatch(text)
	if m == nil {
		return 0, false
	}
	var n [6]int
	for i := range n {
		n[i], _ = strconv.Atoi(m[i+1])
	}
	if n[0] < 1 || n[1] < 1 || n[1] > 12 || n[2] < 1 || n[3] > 23 || n[4] > 59 || n[5] > 61 {
		return 0, false
	}
	day := time.Date(n[0], time.Month(n[1]), n[2], 0, 0, 0, 0, time.UTC)
	if day.Day() != n[2] {
		return 0, false
	}
	return day.Unix() + int64(n[3]*3600+n[4]*60+n[5]), true
}

func (c *Checks) hostCerts(ctx context.Context) certSource {
	out := certSource{id: HostServer, checked: true, complete: true}
	warn := c.quiet("certificates", c.Warn)
	list, ok := c.Configs()
	if !ok {
		out.checked = false
		return out
	}
	s, paths := c.cycle().settings, c.Storage.Paths
	acme, _, ok1 := paths.Configured("acme", s, warn)
	static, _, ok2 := paths.Configured("static", s, nil)
	if !ok1 || !ok2 {
		out.checked = false
		return out
	}
	env := paths.Env()
	var parts []string
	for _, part := range strings.Split(acme, ",") {
		if part = settings.PyStrip(part); part != "" {
			parts = append(parts, env.Abs(part))
		}
	}
	stores := acmestore.Files(strings.Join(parts, ","), warn)
	reader := paths.Reader(list.Paths, acme, static)
	for _, store := range stores {
		path := reader.Resolve(store, warn)
		if path == "" || !acmestore.Exists(path) {
			continue
		}
		found, complete := acmestore.Expiries(path)
		if out.certs = append(out.certs, found...); !complete {
			out.complete = false
			c.tell(c.Warn, "certificates in "+path, "Not every certificate in "+path+" can be read, so their expiry is not checked")
		}
	}
	budget := routes.NewBudget()
	for _, config := range list.Paths {
		parsed, err := routes.ReadFileContext(ctx, budget, config)
		if err != nil || parsed.ReadError || parsed.Error != nil {
			out.complete = false
			continue
		}
		tls, _ := parsed.Display.Get("tls")
		block, _ := tls.(*routes.Dict)
		if block == nil {
			continue
		}
		entries, _ := block.GetOr("certificates", nil).([]any)
		for _, item := range entries {
			entry, _ := item.(*routes.Dict)
			if entry == nil {
				continue
			}
			file, _ := entry.GetOr("certFile", "").(string)
			if file == "" || strings.Contains(file, "{{") {
				continue
			}
			file = env.Abs(file)
			if !acmestore.Exists(file) {
				continue
			}
			cert, ok := acmestore.FileCert(file)
			if !ok || cert == nil {
				out.complete = false
				c.tell(c.Warn, "certificate "+file, "The certificate "+file+" cannot be read, so its expiry is not checked")
				continue
			}
			main, _ := cert["main"].(string)
			until, _ := cert["not_after"].(string)
			out.certs = append(out.certs, acmestore.Expiry{Resolver: "file", Main: main, NotAfter: until})
		}
	}
	return out
}

func (c *Checks) agentCerts(ctx context.Context, a *server) certSource {
	out := certSource{id: a.id, name: a.name}
	if !c.usable(ctx, a) {
		return out
	}
	v, err := c.agentJSON(ctx, a, "/api/traefik/certs", maxCertAnswer)
	top, isMap := v.(yamlrt.Map)
	if err != nil || !isMap && settings.Truthy(v) {
		return out
	}
	out.checked, out.complete = true, !settings.Truthy(get(top, "error"))
	list, _ := get(top, "certs").([]any)
	for _, item := range list {
		if _, isMap := item.(yamlrt.Map); isMap {
			out.certs = append(out.certs, acmestore.Expiry{Resolver: textOf(get(item, "resolver"), maxResolver),
				Main: textOf(get(item, "main"), maxCertName), NotAfter: textOf(get(item, "not_after"), 32)})
		}
	}
	return out
}

func certText(main, resolver string, days int64) *i18n.Spec {
	where := main
	if resolver != "" {
		where += " (" + resolver + ")"
	}
	count := func(one, many string, n int64) *i18n.Spec {
		return &i18n.Spec{ID: one, Plural: &many, N: n, Params: []i18n.Param{p("domain", where)}}
	}
	switch {
	case days < 0:
		return count("Certificate for %(domain)s expired %(num)d day ago", "Certificate for %(domain)s expired %(num)d days ago", -days)
	case days == 0:
		return say("Certificate for %(domain)s expires today", p("domain", where))
	}
	return count("Certificate for %(domain)s expires in %(num)d day", "Certificate for %(domain)s expires in %(num)d days", days)
}

func entryFor(old any, until string) yamlrt.Map {
	if text, _ := get(old, "not_after").(string); text == until {
		return drop(old.(yamlrt.Map), func(k string) bool { return k == "also" })
	}
	also, _ := get(old, "also").([]any)
	for _, other := range also {
		if text, _ := get(other, "not_after").(string); text == until {
			return clone(other).(yamlrt.Map)
		}
	}
	return yamlrt.Map{{Key: "not_after", Value: until}, {Key: "fired", Value: []any{}}}
}

func crossed(entry yamlrt.Map, days int64) (yamlrt.Map, bool) {
	fired, _ := get(entry, "fired").([]any)
	var all []int64
	for _, d := range fired {
		if n, ok := number(d); ok && n == float64(int64(n)) {
			all = append(all, int64(n))
		}
	}
	news := false
	for _, d := range certDays {
		if days <= d && !slices.Contains(all, d) {
			news = true
			all = append(all, d)
		}
	}
	if !news {
		return entry, false
	}
	slices.Sort(all)
	slices.Reverse(all)
	out := []any{}
	for _, d := range slices.Compact(all) {
		out = append(out, d)
	}
	return put(append(yamlrt.Map{}, entry...), "fired", out), true
}

type sameName struct {
	last  yamlrt.Map
	also  []any
	dates map[string]bool
}

func (n *sameName) add(entry yamlrt.Map) {
	if n.last != nil && len(n.also) < maxSameName {
		n.also = append(n.also, n.last)
	}
	n.last = entry
}

func (n *sameName) value() yamlrt.Map {
	if len(n.also) == 0 {
		return n.last
	}
	return put(append(yamlrt.Map{}, n.last...), "also", n.also)
}

func (c *Checks) checkCerts(ctx context.Context, s *State) ([]Alert, error) {
	draft := s.Draft("certs")
	draft.MigrateHostKeys()
	servers, known := c.servers()
	host := c.hostCerts(ctx)
	sources := append([]certSource{host}, each(c, ctx, servers, agentWorkers, c.agentCerts)...)
	now := c.unix()
	old := map[string]any{}
	for _, it := range draft.items() {
		old[it.Key] = it.Value
	}
	var order []string
	var out []Alert
	seen, keep := map[string]*sameName{}, map[string]bool{}
	for _, src := range sources {
		if !src.checked {
			continue
		}
		if len(src.certs) > maxCerts {
			src.certs, src.complete = src.certs[:maxCerts], false
		}
		if keep[src.id] = !src.complete; ctx.Err() != nil {
			keep[src.id] = true
		}
		told := 0
		for _, cert := range src.certs {
			main, until := settings.PyStrip(cert.Main), settings.PyStrip(cert.NotAfter)
			at, ok := parseExpiry(until)
			if main == "" || !ok {
				continue
			}
			key := ServerKey(src.id, cert.Resolver+":"+main)
			n := seen[key]
			if n == nil {
				n = &sameName{dates: map[string]bool{}}
				seen[key] = n
				order = append(order, key)
			}
			if n.dates[until] {
				continue
			}
			n.dates[until] = true
			entry := entryFor(old[key], until)
			days := floorDays(float64(at) - now)
			if next, news := crossed(entry, days); news && told < maxCertAlerts {
				entry = next
				told++
				kind := "warning"
				if days <= 0 {
					kind = "error"
				}
				out = append(out, alert(kind, "certs", src.name, certText(main, cert.Resolver, days)))
			}
			n.add(entry)
		}
	}
	state := make(yamlrt.Map, 0, len(order))
	for _, key := range order {
		state = append(state, yamlrt.Item{Key: key, Value: seen[key].value()})
	}
	ids, kept := knownServers(servers), map[string]int{}
	for _, it := range draft.items() {
		id := keyServer(it.Key)
		partly, checked := keep[id]
		if seen[it.Key] != nil || checked && !partly || known && !ids[id] || kept[id] >= maxKeptForever {
			continue
		}
		kept[id]++
		state = append(state, it)
	}
	draft.Replace(state)
	s.Commit(draft)
	return out, nil
}

func floorDays(seconds float64) int64 {
	days := int64(seconds / 86400)
	if float64(days)*86400 > seconds {
		days--
	}
	return days
}
