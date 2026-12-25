package routes

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/settings"
)

var tcpTimeoutFields = [][2]string{{"dialTimeout", "tcpDialTimeout"}, {"dialKeepAlive", "tcpDialKeepAlive"}, {"terminationDelay", "tcpTerminationDelay"}}

var tcpTLSKeys = [][2]string{{"cipherSuites", "tcpStCipherSuites"}, {"minVersion", "tcpStMinVersion"},
	{"maxVersion", "tcpStMaxVersion"}, {"curvePreferences", "tcpStCurvePreferences"}}

var tcpTLSKeptFiles = map[string]bool{"certificates": true, "rootCAs": true, "spiffe": true}

var negDurationRe = regexp.MustCompile(`^-(\d+(\.\d+)?(ns|us|µs|ms|s|m|h))+$`)

var uriScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*$`)

type tcpTPFields struct {
	any       bool
	tlsSet    bool
	tlsOn     bool
	sni       string
	insecure  bool
	sans      []any
	tlsFields *Dict
	timeouts  *Dict
	proxySet  bool
	proxy     int64
}

type tcpInvalid struct {
	code, field, value string
	tls                *tlsInvalid
}

func uriOK(v string) bool {
	i := strings.IndexByte(v, ':')
	if i < 0 || !uriScheme.MatchString(v[:i]) {
		return false
	}
	rest := v[i+1:]
	n := utf8.RuneCountInString(rest)
	if n < 1 || n > 2000 {
		return false
	}
	for _, r := range rest {
		if settings.PyIsSpace(r) {
			return false
		}
	}
	return true
}

func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func tcpSans(raw string) ([]any, *tcpInvalid) {
	out := []any{}
	for _, line := range pySplitLines(raw) {
		v := settings.PyStrip(line)
		if v == "" {
			continue
		}
		kind := "DNSName"
		if strings.Contains(v, ":") {
			if !uriOK(v) {
				return nil, &tcpInvalid{code: "san", field: "peerCertSANs", value: trunc80(v)}
			}
			kind = "URI"
		} else if !sniOK(v) {
			return nil, &tcpInvalid{code: "san", field: "peerCertSANs", value: trunc80(v)}
		}
		dup := false
		for _, e := range out {
			d := e.(*Dict)
			if d.M["type"] == kind && d.M["value"] == v {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		e := NewDict()
		e.Set("type", kind)
		e.Set("value", v)
		out = append(out, e)
	}
	return out, nil
}

func tcpDuration(raw, field string, negOK bool) (any, *tcpInvalid) {
	v := settings.PyStrip(raw)
	if v == "" {
		return nil, nil
	}
	typed := v
	if v = plainDigits(v); asciiDigits(v) {
		return digitsInt(v), nil
	}
	if v == "-1" && negOK {
		return int64(-1), nil
	}
	if durationRe.MatchString(v) || (negOK && negDurationRe.MatchString(v)) {
		return v, nil
	}
	return nil, &tcpInvalid{code: "duration", field: field, value: trunc80(typed)}
}

func parseTCPTransport(f form) (*tcpTPFields, *tcpInvalid) {
	out := &tcpTPFields{}
	if f.has("tcpBackendTls") {
		out.any, out.tlsSet = true, true
		out.tlsOn = f.get("tcpBackendTls", "") == "true"
		if out.tlsOn {
			sni := settings.PyStrip(f.get("tcpBackendServerName", ""))
			if sni != "" && !sniOK(sni) {
				return nil, &tcpInvalid{code: "sni", field: "serverName", value: trunc80(sni)}
			}
			out.sni = sni
			out.insecure = f.get("tcpInsecureSkipVerify", "") == "true"
			sans, bad := tcpSans(f.get("tcpPeerCertSans", ""))
			if bad != nil {
				return nil, bad
			}
			out.sans = sans
			fields, tbad := parseTLSKeys(f, tcpTLSKeys)
			if tbad != nil {
				return nil, &tcpInvalid{code: "tls", tls: tbad}
			}
			out.tlsFields = fields
		}
	}
	posted := false
	for _, kf := range tcpTimeoutFields {
		if f.has(kf[1]) {
			posted = true
		}
	}
	if posted {
		out.any = true
		out.timeouts = NewDict()
		for _, kf := range tcpTimeoutFields {
			v, bad := tcpDuration(f.get(kf[1], ""), kf[0], kf[0] == "terminationDelay")
			if bad != nil {
				return nil, bad
			}
			if v != nil {
				out.timeouts.Set(kf[0], v)
			}
		}
	}
	if f.has("tcpProxyProtocol") {
		out.any, out.proxySet = true, true
		raw := settings.PyStrip(f.get("tcpProxyProtocol", ""))
		switch raw {
		case "":
		case "1":
			out.proxy = 1
		case "2":
			out.proxy = 2
		default:
			return nil, &tcpInvalid{code: "proxy", field: "proxyProtocol", value: truncRunes(raw, 20)}
		}
	}
	return out, nil
}

func applyTCPTransport(tp *Dict, fields *tcpTPFields) {
	if fields.timeouts != nil {
		for _, kf := range tcpTimeoutFields {
			if v, ok := fields.timeouts.Get(kf[0]); ok {
				put(tp, kf[0], v)
			} else {
				popKey(tp, kf[0])
			}
		}
	}
	if fields.proxySet {
		if fields.proxy != 0 {
			pd := NewDict()
			pd.Set("version", fields.proxy)
			put(tp, "proxyProtocol", pd)
		} else {
			popKey(tp, "proxyProtocol")
		}
	}
	if !fields.tlsSet {
		return
	}
	cur, isDict := tp.GetOr("tls", nil).(*Dict)
	if !fields.tlsOn {
		if !isDict {
			return
		}
		kept := shallowCopy(cur)
		for _, k := range cur.Keys {
			if !tcpTLSKeptFiles[k] {
				del(kept, k)
			}
		}
		if kept.Len() > 0 {
			put(tp, "tls", kept)
		} else {
			popKey(tp, "tls")
		}
		return
	}
	tls := NewDict()
	if isDict {
		tls = shallowCopy(cur)
	}
	if fields.sni != "" {
		put(tls, "serverName", fields.sni)
	} else {
		popKey(tls, "serverName")
	}
	if fields.insecure {
		put(tls, "insecureSkipVerify", true)
	} else {
		popKey(tls, "insecureSkipVerify")
	}
	if len(fields.sans) > 0 {
		put(tls, "peerCertSANs", fields.sans)
	} else {
		popKey(tls, "peerCertSANs")
	}
	applyTransportTLS(tls, fields.tlsFields)
	put(tp, "tls", tls)
}

func checkTCPAgainst(tp *Dict, fields *tcpTPFields) *tcpInvalid {
	if !fields.tlsSet || !fields.tlsOn {
		return nil
	}
	cur, ok := tp.GetOr("tls", nil).(*Dict)
	if !ok {
		cur = NewDict()
	}
	if bad := checkTLSAgainst(cur, fields.tlsFields); bad != nil {
		return &tcpInvalid{code: "tls", tls: bad}
	}
	return nil
}

func (s *saveRun) tcpMessage(e *tcpInvalid) string {
	er := s.er
	switch e.code {
	case "passthrough":
		return er.msg("Backend TLS cannot be used with TLS passthrough")
	case "duration":
		return er.msg("Invalid duration for %(yaml_key)s: %(value)s", p("yaml_key", e.field), p("value", settings.PyRepr(e.value)))
	case "sni":
		return er.msg("Backend server name must be a hostname, got %(value)s", p("value", settings.PyRepr(e.value)))
	case "san":
		return er.msg("Backend certificate names must be hostnames or URIs, got %(value)s", p("value", settings.PyRepr(e.value)))
	case "proxy":
		return er.msg("PROXY protocol version must be 1 or 2, got %(value)s", p("value", settings.PyRepr(e.value)))
	case "tls":
		return s.tlsMessage(e.tls)
	}
	return er.msg("Invalid TCP transport setting")
}
