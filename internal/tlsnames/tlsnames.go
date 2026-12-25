package tlsnames

import (
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

const (
	CipherSuites     = "cipherSuites"
	MinVersion       = "minVersion"
	MaxVersion       = "maxVersion"
	CurvePreferences = "curvePreferences"

	NotList     = "not_list"
	Unknown     = "unknown"
	MinAboveMax = "min_above_max"

	maxShown = 80
)

var FieldNames = []string{CipherSuites, MinVersion, MaxVersion, CurvePreferences}

var versions = []string{"VersionTLS10", "VersionTLS11", "VersionTLS12", "VersionTLS13"}

var suites = []string{
	"TLS_RSA_WITH_RC4_128_SHA",
	"TLS_RSA_WITH_3DES_EDE_CBC_SHA",
	"TLS_RSA_WITH_AES_128_CBC_SHA",
	"TLS_RSA_WITH_AES_256_CBC_SHA",
	"TLS_RSA_WITH_AES_128_CBC_SHA256",
	"TLS_RSA_WITH_AES_128_GCM_SHA256",
	"TLS_RSA_WITH_AES_256_GCM_SHA384",
	"TLS_ECDHE_ECDSA_WITH_RC4_128_SHA",
	"TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA",
	"TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA",
	"TLS_ECDHE_RSA_WITH_RC4_128_SHA",
	"TLS_ECDHE_RSA_WITH_3DES_EDE_CBC_SHA",
	"TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA",
	"TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA",
	"TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA256",
	"TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA256",
	"TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256",
	"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256",
	"TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384",
	"TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384",
	"TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305",
	"TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256",
	"TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305",
	"TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256",
	"TLS_AES_128_GCM_SHA256",
	"TLS_AES_256_GCM_SHA384",
	"TLS_CHACHA20_POLY1305_SHA256",
	"TLS_FALLBACK_SCSV",
}

var curves = []string{
	"X25519", "x25519",
	"CurveP256", "secp256r1",
	"CurveP384", "secp384r1",
	"CurveP521", "secp521r1",
	"X25519MLKEM768", "x25519mlkem768",
	"SecP256r1MLKEM768", "secp256r1mlkem768",
	"SecP384r1MLKEM1024", "secp384r1mlkem1024",
	"MLKEM1024", "mlkem1024",
}

type Invalid struct{ Code, Field, Value string }

func (e *Invalid) Message() *i18n.Spec {
	switch e.Code {
	case NotList:
		return &i18n.Spec{ID: "%(field)s must be a list of names", Params: []i18n.Param{{Key: "field", Value: e.Field}}}
	case MinAboveMax:
		return &i18n.Spec{ID: "The minimum TLS version must not be above the maximum TLS version"}
	}
	return &i18n.Spec{ID: "Unknown value for %(field)s: %(value)s",
		Params: []i18n.Param{{Key: "field", Value: e.Field}, {Key: "value", Value: settings.PyRepr(e.Value)}}}
}

func unknown(field, value string) *Invalid {
	if r := []rune(value); len(r) > maxShown {
		value = string(r[:maxShown])
	}
	return &Invalid{Code: Unknown, Field: field, Value: value}
}

func allowed(field string) []string {
	if field == CipherSuites {
		return suites
	}
	return curves
}

func list(raw any, field string) ([]string, *Invalid) {
	var items []string
	switch x := raw.(type) {
	case nil:
	case string:
		items = strings.FieldsFunc(x, func(r rune) bool { return r == ',' || settings.PyIsSpace(r) })
	case []any:
		for _, item := range x {
			s, ok := item.(string)
			if !ok {
				return nil, &Invalid{Code: NotList, Field: field}
			}
			items = append(items, s)
		}
	default:
		return nil, &Invalid{Code: NotList, Field: field}
	}
	out := []string{}
	for _, item := range items {
		v := settings.PyStrip(item)
		switch {
		case v == "" || slices.Contains(out, v):
		case !slices.Contains(allowed(field), v):
			return nil, unknown(field, v)
		default:
			out = append(out, v)
		}
	}
	return out, nil
}

func version(raw any, field string) (string, *Invalid) {
	if raw == nil {
		return "", nil
	}
	s, ok := raw.(string)
	if !ok {
		return "", unknown(field, settings.PyStr(raw))
	}
	if s = settings.PyStrip(s); s != "" && !slices.Contains(versions, s) {
		return "", unknown(field, s)
	}
	return s, nil
}

func above(low, high any) bool {
	l, ok1 := low.(string)
	h, ok2 := high.(string)
	i, j := slices.Index(versions, l), slices.Index(versions, h)
	return ok1 && ok2 && i >= 0 && j >= 0 && i > j
}

type Fields struct{ values map[string]any }

func Parse(get func(key string) (any, bool), keys map[string]string) (*Fields, *Invalid) {
	out := &Fields{values: map[string]any{}}
	for _, field := range FieldNames {
		key, named := keys[field]
		if !named {
			continue
		}
		raw, sent := get(key)
		if !sent {
			continue
		}
		var bad *Invalid
		if field == MinVersion || field == MaxVersion {
			out.values[field], bad = version(raw, field)
		} else {
			out.values[field], bad = list(raw, field)
		}
		if bad != nil {
			return nil, bad
		}
	}
	if low := out.values[MinVersion]; above(low, out.values[MaxVersion]) {
		return nil, &Invalid{Code: MinAboveMax, Field: MinVersion, Value: low.(string)}
	}
	return out, nil
}

func (f *Fields) Len() int { return len(f.values) }

func (f *Fields) Each(set func(field string, value any), clear func(field string)) {
	for _, field := range FieldNames {
		switch v := f.values[field].(type) {
		case string:
			if v != "" {
				set(field, v)
			} else {
				clear(field)
			}
		case []string:
			if len(v) > 0 {
				set(field, v)
			} else {
				clear(field)
			}
		}
	}
}

func (f *Fields) Get(field string) (any, bool) {
	v, ok := f.values[field]
	return v, ok
}

func (f *Fields) CheckAgainst(current func(field string) any) *Invalid {
	low, hasLow := f.values[MinVersion]
	high, hasHigh := f.values[MaxVersion]
	if !hasLow && !hasHigh {
		return nil
	}
	if !hasLow {
		low = current(MinVersion)
	}
	if !hasHigh {
		high = current(MaxVersion)
	}
	if above(low, high) {
		return &Invalid{Code: MinAboveMax, Field: MinVersion, Value: low.(string)}
	}
	return nil
}
