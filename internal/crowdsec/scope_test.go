package crowdsec

import (
	"reflect"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func row(kv ...any) yamlrt.Map {
	out := yamlrt.Map{}
	for i := 0; i < len(kv); i += 2 {
		out = append(out, yamlrt.Item{Key: kv[i].(string), Value: kv[i+1]})
	}
	return out
}

func TestScopeOfABan(t *testing.T) {
	for _, c := range []struct{ value, target, scope string }{
		{"203.0.113.5", "203.0.113.5", "Ip"}, {"2001:db8::5", "2001:db8::5", "Ip"}, {"203.0.113.5/32", "203.0.113.5", "Ip"},
		{"2001:db8::5/128", "2001:db8::5", "Ip"}, {"198.51.100.0/24", "198.51.100.0/24", "Range"}, {"10.0.0.9/8", "10.0.0.9/8", "Range"},
		{"2001:db8::/32", "2001:db8::/32", "Range"}, {"0.0.0.0/0", "0.0.0.0/0", "Range"},
	} {
		if target, scope, ok := BanTarget(c.value); target != c.target || scope != c.scope || !ok {
			t.Errorf("%s: %q %q %v", c.value, target, scope, ok)
		}
	}
	for _, v := range []string{"", "x", "DE", "AS64500", "64500", "203.0.113.5 ", "203.0.113", "203.0.113.05", "203.0.113.5/", "203.0.113.5/33", "203.0.113.5/08", "/24",
		"203.0.113.5/24/8", "10.0.0.0/255.0.0.0", "fe80::1%eth0", "fe80::%eth0/64", "2001:db8::/129", "203.0.113.5-203.0.113.9", "203.0.113.5:80", "\u0661.1.1.1", "1.1.1.1\n"} {
		if target, scope, ok := BanTarget(v); ok || target != v || scope != "Ip" {
			t.Errorf("%q: %q %q %v", v, target, scope, ok)
		}
	}
}

func TestOldRangeBansReadAsRange(t *testing.T) {
	old := row("id", int64(1), "scope", "Ip", "value", "198.51.100.0/24")
	kept := row("id", int64(1), "scope", "Ip", "value", "198.51.100.0/24")
	got := scopedRows([]any{old, row("scope", "Ip", "value", "198.51.100.7"), row("scope", "Country", "value", "DE/24"), row("scope", "Ip", "value", "x/24"), "text", row("value", "198.51.100.0/24"), row("scope", "session", "value", "198.51.100.0/24")})
	want := []any{row("id", int64(1), "scope", "Range", "value", "198.51.100.0/24"), row("scope", "Ip", "value", "198.51.100.7"), row("scope", "Country", "value", "DE/24"),
		row("scope", "Ip", "value", "x/24"), "text", row("value", "198.51.100.0/24"), row("scope", "session", "value", "198.51.100.0/24")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
	if !reflect.DeepEqual(old, kept) {
		t.Errorf("the kept row changed: %v", old)
	}
	alert := row("source", old, "decisions", []any{old})
	alerts := scopedAlerts([]any{alert, "text", row("source", nil)})
	if !reflect.DeepEqual(alerts[0], row("source", want[0], "decisions", []any{want[0]})) || !reflect.DeepEqual(alert, row("source", kept, "decisions", []any{kept})) {
		t.Errorf("%v %v", alerts, alert)
	}
}
