package routes

import (
	"encoding/json"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/jsonin"
	"github.com/chr0nzz/traefik-manager/internal/pyjson"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/tlsnames"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type backends struct{ m yamlrt.Map }

func (er *editRun) parseBackends(raw string) *backends {
	if raw == "" {
		return nil
	}
	v, err := jsonNumbers([]byte(raw))
	if err != nil {
		badBody(badText)
	}
	if !er.text {
		checkJSONText(v)
	}
	m, ok := v.(yamlrt.Map)
	if !ok {
		if jsonTruthy(v) {
			badBody(badText)
		}
		return nil
	}
	servers, sent := m.Get("servers")
	rows, isList := servers.([]any)
	usable := slices.ContainsFunc(rows, func(row any) bool { _, isMap := row.(yamlrt.Map); return isMap })
	if sent && jsonTruthy(servers) && (!isList || !usable) {
		badBody(badText)
	}
	return &backends{m: m}
}

func jsonNumbers(raw []byte) (any, error) {
	if _, err := pyjson.Loads(raw); err != nil {
		return nil, err
	}
	text, err := jsonin.Text(raw)
	if err != nil {
		return nil, err
	}
	v, err := yamlrt.DecodeJSON(text)
	return lastWins(v), err
}

func lastWins(v any) any {
	switch x := v.(type) {
	case yamlrt.Map:
		at, out := map[string]int{}, x[:0]
		for _, it := range x {
			it.Value = lastWins(it.Value)
			if i, twice := at[it.Key]; twice {
				out[i].Value = it.Value
				continue
			}
			at[it.Key] = len(out)
			out = append(out, it)
		}
		return out
	case []any:
		for i, e := range x {
			x[i] = lastWins(e)
		}
	}
	return v
}

func mapGetAny(b *backends, k string) any {
	if b == nil {
		return nil
	}
	v, _ := b.m.Get(k)
	return v
}

func jsonTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case json.Number:
		f, err := strconv.ParseFloat(x.String(), 64)
		return err != nil || f != 0
	case yamlrt.Map:
		return len(x) > 0
	case []any:
		return len(x) > 0
	}
	badBody(badValue)
	return false
}

func jsonStr(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case string:
		return x
	case bool:
		if x {
			return "True"
		}
		return "False"
	case json.Number:
		s := x.String()
		if strings.ContainsAny(s, ".eE") {
			f, err := x.Float64()
			if err != nil {
				badBody(badNumber)
			}
			return settings.PyStr(f)
		}
		n, ok := new(big.Int).SetString(s, 10)
		if !ok {
			badBody(badNumber)
		}
		return n.String()
	}
	badBody(badValue)
	return ""
}

func jsonStrOr(v any) string {
	if !jsonTruthy(v) {
		return ""
	}
	return jsonStr(v)
}

var schemeInHost = regexp.MustCompile(`(?i)^(https?|h2c)://`)

func backendServers(rows any, key, schemeDefault string) []any {
	out := []any{}
	list, ok := rows.([]any)
	if !ok {
		return out
	}
	for _, row := range list {
		m, ok := row.(yamlrt.Map)
		if !ok {
			continue
		}
		b := &backends{m: m}
		host := settings.PyStrip(jsonStrOr(mapGetAny(b, "host")))
		if host == "" {
			continue
		}
		port := settings.PyStrip(jsonStrOr(mapGetAny(b, "port")))
		srv := NewDict()
		if key == "url" {
			if schemeInHost.MatchString(host) {
				srv.Set("url", host)
			} else {
				sv := mapGetAny(b, "scheme")
				scheme := schemeDefault
				if jsonTruthy(sv) {
					scheme = jsonStr(sv)
				}
				scheme = settings.PyStrip(scheme)
				if scheme == "" {
					scheme = schemeDefault
				}
				if port != "" {
					srv.Set("url", scheme+"://"+host+":"+port)
				} else {
					srv.Set("url", scheme+"://"+host)
				}
			}
		} else if port != "" {
			srv.Set(key, host+":"+port)
		} else {
			srv.Set(key, host)
		}
		out = append(out, srv)
	}
	return out
}

func stickyBlock(v any) *Dict {
	m, ok := v.(yamlrt.Map)
	if !ok {
		return nil
	}
	b := &backends{m: m}
	if !jsonTruthy(mapGetAny(b, "enabled")) {
		return nil
	}
	cookie := NewDict()
	if name := settings.PyStrip(jsonStrOr(mapGetAny(b, "cookieName"))); name != "" {
		cookie.Set("name", name)
	}
	if jsonTruthy(mapGetAny(b, "secure")) {
		cookie.Set("secure", true)
	}
	if jsonTruthy(mapGetAny(b, "httpOnly")) {
		cookie.Set("httpOnly", true)
	}
	out := NewDict()
	out.Set("cookie", cookie)
	return out
}

var cleanDurationRe = regexp.MustCompile(`^(\d+(ms|s|m|h))+$`)

func asciiDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func cleanDuration(v any) string {
	s := settings.PyStrip(plainDigits(jsonStrOr(v)))
	if s == "" {
		return ""
	}
	if asciiDigits(s) {
		return s + "s"
	}
	if cleanDurationRe.MatchString(s) {
		return s
	}
	return ""
}

func digitsInt(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		badBody(badNumber)
	}
	return n
}

func healthcheckBlock(v any) *Dict {
	m, ok := v.(yamlrt.Map)
	if !ok {
		return nil
	}
	b := &backends{m: m}
	if !jsonTruthy(mapGetAny(b, "enabled")) {
		return nil
	}
	block := NewDict()
	if path := settings.PyStrip(jsonStrOr(mapGetAny(b, "path"))); path != "" {
		block.Set("path", path)
	}
	for _, field := range []string{"interval", "unhealthyInterval", "timeout"} {
		if d := cleanDuration(mapGetAny(b, field)); d != "" {
			block.Set(field, d)
		}
	}
	for _, field := range []string{"scheme", "mode", "hostname", "method"} {
		if t := settings.PyStrip(jsonStrOr(mapGetAny(b, field))); t != "" {
			block.Set(field, t)
		}
	}
	for _, field := range []string{"port", "status"} {
		t := settings.PyStrip(plainDigits(jsonStrOr(mapGetAny(b, field))))
		if asciiDigits(t) {
			block.Set(field, digitsInt(t))
		}
	}
	if fr, ok := mapGetAny(b, "followRedirects").(bool); ok && !fr {
		block.Set("followRedirects", false)
	}
	if hm, ok := mapGetAny(b, "headers").(yamlrt.Map); ok {
		clean := NewDict()
		for _, it := range hm {
			k := settings.PyStrip(it.Key)
			if k == "" {
				continue
			}
			clean.Set(k, jsonStr(it.Value))
		}
		if clean.Len() > 0 {
			block.Set("headers", clean)
		}
	}
	return block
}

func cleanPriority(v any) (int64, bool) {
	n := pyIntOr(v, 0)
	return n, n != 0
}

func pySplitLines(s string) []string {
	var out []string
	start := 0
	rs := []rune(s)
	i := 0
	for i < len(rs) {
		r := rs[i]
		switch r {
		case '\n', '\r', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
			out = append(out, string(rs[start:i]))
			if r == '\r' && i+1 < len(rs) && rs[i+1] == '\n' {
				i++
			}
			i++
			start = i
			continue
		}
		i++
	}
	if start < len(rs) {
		out = append(out, string(rs[start:]))
	}
	return out
}

var durationRe = regexp.MustCompile(`^(\d+(\.\d+)?(ns|us|µs|ms|s|m|h))+$`)
var durationPart = regexp.MustCompile(`(\d+(\.\d+)?)(ns|us|µs|ms|s|m|h)`)

func validDuration(v string) bool {
	return v != "" && (asciiDigits(v) || durationRe.MatchString(v))
}

func durationSeconds(v any) float64 {
	var text string
	switch x := v.(type) {
	case int64:
		return float64(x)
	case string:
		text = x
	default:
		badBody(badValue)
	}
	if asciiDigits(text) {
		f, _ := strconv.ParseFloat(text, 64)
		return f
	}
	units := map[string]float64{"ns": 1e-9, "us": 1e-6, "µs": 1e-6, "ms": 1e-3, "s": 1, "m": 60, "h": 3600}
	var total float64
	for _, m := range durationPart.FindAllStringSubmatch(text, -1) {
		f, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			badBody(badNumber)
		}
		total += f * units[m[3]]
	}
	return total
}

func (s *saveRun) route38() (*Dict, string) {
	f, er := s.f, s.er
	out := NewDict()
	groups := []struct {
		name   string
		fields [][2]string
	}{
		{"router", [][2]string{{"readTimeout", "routerReadTimeout"}, {"writeTimeout", "routerWriteTimeout"}}},
		{"backend", [][2]string{{"readTimeout", "backendReadTimeout"}, {"writeTimeout", "backendWriteTimeout"}}},
	}
	for _, g := range groups {
		if !f.has(g.fields[0][1]) && !f.has(g.fields[1][1]) {
			continue
		}
		values := NewDict()
		for _, kf := range g.fields {
			raw := settings.PyStrip(f.get(kf[1], ""))
			if raw == "" {
				continue
			}
			typed := raw
			if raw = plainDigits(raw); !validDuration(raw) {
				return NewDict(), er.msg("Invalid duration for %(yaml_key)s: %(value)s", p("yaml_key", kf[0]), p("value", settings.PyRepr(typed)))
			}
			if asciiDigits(raw) {
				values.Set(kf[0], digitsInt(raw))
			} else {
				values.Set(kf[0], raw)
			}
		}
		out.Set(g.name, values)
	}
	router, _ := out.GetOr("router", nil).(*Dict)
	write := durationSeconds(router.GetOr("writeTimeout", int64(0)))
	if router.Has("readTimeout") && 0 < write && write < durationSeconds(router.M["readTimeout"]) {
		return NewDict(), er.msg("The read timeout of a router must not be longer than its write timeout")
	}
	if f.has("peerCertSans") {
		sans := []any{}
		for _, line := range pySplitLines(f.get("peerCertSans", "")) {
			v := settings.PyStrip(line)
			if v == "" {
				continue
			}
			if !strings.Contains(v, ":") && !sniOK(v) {
				return NewDict(), er.msg("Backend certificate names must be hostnames or URIs, got %(value)s", p("value", settings.PyRepr(v)))
			}
			e := NewDict()
			if strings.Contains(v, ":") {
				e.Set("type", "URI")
			} else {
				e.Set("type", "DNSName")
			}
			e.Set("value", v)
			sans = append(sans, e)
		}
		out.Set("sans", sans)
	}
	return out, ""
}

type tlsInvalid = tlsnames.Invalid

var httpTLSKeys = [][2]string{{"cipherSuites", "stCipherSuites"}, {"minVersion", "stMinVersion"}, {"maxVersion", "stMaxVersion"}, {"curvePreferences", "stCurvePreferences"}}

func parseTransportTLS(f form) (*Dict, *tlsInvalid) { return parseTLSKeys(f, httpTLSKeys) }

func parseTLSKeys(f form, keys [][2]string) (*Dict, *tlsInvalid) {
	names := map[string]string{}
	for _, kf := range keys {
		names[kf[0]] = kf[1]
	}
	fields, bad := tlsnames.Parse(func(k string) (any, bool) {
		if !f.has(k) {
			return nil, false
		}
		return f.get(k, ""), true
	}, names)
	if bad != nil {
		return nil, bad
	}
	out := NewDict()
	for _, kf := range keys {
		switch v, _ := fields.Get(kf[0]); x := v.(type) {
		case string:
			out.Set(kf[0], x)
		case []string:
			items := make([]any, len(x))
			for i, e := range x {
				items[i] = e
			}
			out.Set(kf[0], items)
		}
	}
	return out, nil
}

func trunc80(s string) string {
	r := []rune(s)
	if len(r) > 80 {
		return string(r[:80])
	}
	return s
}

func checkTLSAgainst(target, fields *Dict) *tlsInvalid {
	sent := map[string]string{tlsnames.MinVersion: tlsnames.MinVersion, tlsnames.MaxVersion: tlsnames.MaxVersion}
	f, bad := tlsnames.Parse(fields.Get, sent)
	if bad != nil {
		return bad
	}
	return f.CheckAgainst(func(k string) any { return target.GetOr(k, nil) })
}

func applyTransportTLS(tp, fields *Dict) {
	for _, field := range tlsnames.FieldNames {
		v, ok := fields.Get(field)
		if !ok {
			continue
		}
		if truthy(v) {
			put(tp, field, v)
		} else {
			popKey(tp, field)
		}
	}
}

func (s *saveRun) tlsMessage(e *tlsInvalid) string {
	return s.er.shown(e.Message())
}
