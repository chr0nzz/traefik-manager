package readiness

import (
	"slices"
	"testing"
)

func TestWhatARuleReaches(t *testing.T) {
	for rule, tc := range map[string]struct {
		hosts        []string
		fixed, whole bool
		may, not     []string
	}{
		"Host(`A.test.`)":                                    {[]string{"a.test"}, true, true, []string{"a.test"}, []string{"b.test"}},
		"Host(`a.test`) || Host(`b.test`)":                   {[]string{"a.test", "b.test"}, true, true, []string{"b.test"}, []string{"c.test"}},
		"Host(`a.test`) && PathPrefix(`/x`)":                 {[]string{"a.test"}, true, false, []string{"a.test"}, []string{"b.test"}},
		"(Host(`a.test`) || Host(`b.test`)) && !Path(`/x)`)": {[]string{"a.test", "b.test"}, true, false, nil, []string{"c.test"}},
		"Host(`a.test`) || PathPrefix(`/x`)":                 {[]string{"a.test"}, false, false, []string{"a.test", "c.test"}, nil},
		"PathPrefix(`/`)":                                    {nil, false, false, []string{"a.test", ""}, nil},
		"ClientIP(`10.0.0.0/8`)":                             {nil, false, false, []string{"a.test"}, nil},
		"Header(`X`, `Host(`)":                               {nil, false, false, []string{"a.test"}, nil},
		"!Host(`a.test`)":                                    {nil, false, false, []string{"b.test", "a.test"}, nil},
		"HostRegexp(`^.+\\.test$`)":                          {nil, false, false, []string{"a.test"}, []string{"a.org"}},
		"HostRegexp ( `^.+\\.test$` )":                       {nil, false, false, []string{"a.test"}, []string{"a.org"}},
		"HostRegexp(`(`)":                                    {nil, false, false, []string{"a.org"}, nil},
		"Host(`*.test`)":                                     {nil, false, false, []string{"a.test"}, []string{"a.org"}},
		"HostSNI(`*`)":                                       {nil, false, false, []string{"a.org"}, nil},
		"HostSNI(`a.test`)":                                  {[]string{"a.test"}, true, true, nil, []string{"b.test"}},
		"HostSNIRegexp(`^a`)":                                {nil, false, false, []string{"a.test"}, []string{"b.test"}},
		"Host(`a.test`) &&":                                  {[]string{"a.test"}, false, false, []string{"b.test"}, nil},
		"Host(a.test)":                                       {nil, false, false, []string{"a.test"}, nil},
		"":                                                   {nil, false, false, []string{"a.test"}, nil},
		"what is this":                                       {nil, false, false, []string{"a.test"}, nil},
	} {
		r := ReachOf(rule)
		if !slices.Equal(r.Hosts, tc.hosts) || r.Fixed != tc.fixed || r.Whole != tc.whole {
			t.Errorf("%s: %+v", rule, r)
		}
		for _, h := range tc.may {
			if !r.May(h) {
				t.Errorf("%s may reach %q", rule, h)
			}
		}
		for _, h := range tc.not {
			if r.May(h) {
				t.Errorf("%s never reaches %q", rule, h)
			}
		}
	}
}
