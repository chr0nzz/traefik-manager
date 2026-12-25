package ratelimit

import (
	"errors"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

type Granularity struct {
	Seconds int64
	Name    string
}

var granularities = []Granularity{
	{86400, "day"}, {86400 * 30, "month"}, {86400 * 30 * 12, "year"}, {3600, "hour"}, {60, "minute"}, {1, "second"},
}

type Item struct {
	Amount        int64
	Multiples     int64
	G             Granularity
	amountText    string
	multiplesText string
}

func (i Item) Expiry() time.Duration {
	if i.Multiples > math.MaxInt64/int64(time.Second)/i.G.Seconds {
		return time.Duration(math.MaxInt64)
	}
	return time.Duration(i.G.Seconds*i.Multiples) * time.Second
}

func text(n int64, t string) string {
	if t != "" {
		return t
	}
	return strconv.FormatInt(n, 10)
}

func parseCount(s string) (int64, string) {
	t := strings.TrimLeft(s, "0")
	if t == "" {
		t = "0"
	}
	n, err := strconv.ParseInt(t, 10, 64)
	if err != nil {
		return math.MaxInt64, t
	}
	return n, t
}

func (i Item) String() string {
	return strconv.FormatInt(i.Amount, 10) + " per " + strconv.FormatInt(i.Multiples, 10) + " " + i.G.Name
}

func (i Item) Key(identifiers ...string) string {
	parts := append(append([]string{}, identifiers...), text(i.Amount, i.amountText), text(i.Multiples, i.multiplesText), i.G.Name)
	return "LIMITER/" + strings.Join(parts, "/")
}

const single = `\s*([0-9]+)\s*(/|\s*per\s*)\s*([0-9]+)?\s*([a-z]+)\s*`

var (
	separators = regexp.MustCompile(`[,;|]`)
	singleRe   = regexp.MustCompile(`(?i)^` + single)
	exprRe     = regexp.MustCompile(`(?i)^` + single + `(:?[,;|]` + single + `)*$`)
)

var ErrParse = errors.New("couldn't parse rate limit string")

func ParseMany(s string) ([]Item, error) {
	if !exprRe.MatchString(s) {
		return nil, ErrParse
	}
	var out []Item
	for _, part := range separators.Split(s, -1) {
		m := singleRe.FindStringSubmatch(part)
		if m == nil {
			continue
		}
		amount, amountText := parseCount(m[1])
		multiples, multiplesText := int64(1), "1"
		if m[3] != "" {
			multiples, multiplesText = parseCount(m[3])
			if multiples == 0 {
				multiples, multiplesText = 1, "1"
			}
		}
		g, ok := granularity(m[4])
		if !ok {
			return nil, ErrParse
		}
		out = append(out, Item{amount, multiples, g, amountText, multiplesText})
	}
	return out, nil
}

func granularity(s string) (Granularity, bool) {
	s = strings.ToLower(s)
	for _, g := range granularities {
		if s == g.Name || s == g.Name+"s" {
			return g, true
		}
	}
	return Granularity{}, false
}

func FailureLimit(raw string, set bool, def string, warn func(string)) string {
	if !set {
		return def
	}
	t := strings.TrimSpace(raw)
	switch strings.ToLower(t) {
	case "", "0", "off", "false", "none":
		return ""
	}
	if items, err := ParseMany(t); err != nil || len(items) == 0 {
		if warn != nil {
			warn(t)
		}
		return def
	}
	return t
}

type Limit struct {
	Value      string
	Scope      string
	Shared     bool
	Methods    []string
	Key        func() string
	Exempt     func() bool
	DeductWhen any
}

type Pending struct {
	Item     Item
	Args     []string
	When     any
	Reserved bool
	Expires  float64
}

type Limiter struct {
	Store *auth.RateStore
}

func (l *Limiter) Test(item Item, args ...string) bool {
	return l.Store.Get(item.Key(args...)) < item.Amount
}

func (l *Limiter) Hit(item Item, args ...string) bool {
	return l.Store.Incr(item.Key(args...), item.Expiry(), 1) <= item.Amount
}

type runtime struct {
	item  Item
	limit *Limit
}

type Breach struct {
	Item  Item
	Limit *Limit
}

func (l *Limiter) Check(endpoint, method string, limits []*Limit) (*Breach, []Pending, error) {
	var rts []runtime
	for _, lim := range limits {
		items, err := ParseMany(lim.Value)
		if err != nil {
			return nil, nil, err
		}
		for _, it := range items {
			rts = append(rts, runtime{it, lim})
		}
	}
	sort.SliceStable(rts, func(i, j int) bool { return rts[i].item.G.Seconds < rts[j].item.G.Seconds })
	var pending []Pending
	for _, rt := range rts {
		lim := rt.limit
		if lim.Exempt != nil && lim.Exempt() {
			continue
		}
		if lim.Methods != nil {
			ok := false
			for _, m := range lim.Methods {
				if strings.EqualFold(m, method) {
					ok = true
				}
			}
			if !ok {
				continue
			}
		}
		scope := endpoint
		if lim.Scope != "" {
			scope = lim.Scope
			if !lim.Shared {
				scope = endpoint + ":" + lim.Scope
			}
		}
		key := lim.Key()
		if key == "" || scope == "" {
			continue
		}
		args := []string{key, scope}
		var ok bool
		if lim.DeductWhen != nil {
			count, expires := l.Store.IncrExpires(rt.item.Key(args...), rt.item.Expiry(), 1)
			pending = append(pending, Pending{Item: rt.item, Args: args, When: lim.DeductWhen, Reserved: true, Expires: expires})
			ok = count <= rt.item.Amount
		} else {
			ok = l.Hit(rt.item, args...)
		}
		if !ok {
			return &Breach{rt.item, lim}, pending, nil
		}
	}
	return nil, pending, nil
}

func (l *Limiter) Deduct(p Pending) {
	l.Settle(p, true)
}

func (l *Limiter) Settle(p Pending, deduct bool) {
	switch {
	case p.Reserved && !deduct:
		l.Store.Release(p.Item.Key(p.Args...), p.Expires)
	case !p.Reserved && deduct:
		l.Hit(p.Item, p.Args...)
	}
}
