package readiness

import (
	"slices"
	"testing"
)

func TestARuleForOnePartOfAHost(t *testing.T) {
	for rule, want := range map[string]bool{
		"Host(`a.test`) && PathPrefix(`/x`)": true, "Path(`/x/y`) && Host(`a.test`)": true, "Host(`a.test`) && (PathPrefix(`/x`) || Path(`/y`))": true, "Host(`a.test`) && PathPrefix(`/x`, `/y`)": true,
		"Host(`a.test`)": false, "Host(`a.test`) && PathPrefix(`/`)": false, "Host(`a.test`) && PathPrefix(`/x`, `/`)": false, "Host(`a.test`) && !PathPrefix(`/x`)": false, "Host(`a.test`) && (PathPrefix(`/x`) || Path(`/`))": false,
		"Host(`a.test`) && PathPrefix(`/{x:.*}`)": false, "Host(`a.test`) && PathPrefix(`//`)": false, "Host(`a.test`) && PathRegexp(`^/x`)": false, "Host(`a.test`) && PathPrefix(`/x`": false,
	} {
		if got := ReachOf(rule).Part; got != want {
			t.Errorf("%s: %v", rule, got)
		}
	}
}

func TestWhatARuleReaches(t *testing.T) {
	for rule, tc := range map[string]struct {
		hosts    []string
		plain    bool
		may, not []string
	}{
		"Host(`A.test.`)":                                    {[]string{"a.test"}, true, []string{"a.test"}, []string{"b.test"}},
		"Host(\"a.test\")":                                   {[]string{"a.test"}, true, []string{"a.test"}, []string{"b.test"}},
		"Host(`a.test`) || Host(`b.test`)":                   {[]string{"a.test", "b.test"}, true, []string{"b.test"}, []string{"c.test"}},
		"Host(`a.test`, `b.test`)":                           {[]string{"a.test", "b.test"}, true, []string{"b.test"}, []string{"c.test"}},
		"Host(`a.test`) && PathPrefix(`/x`)":                 {[]string{"a.test"}, true, []string{"a.test"}, []string{"b.test"}},
		"PathPrefix(`/x`) && Host(`a.test`)":                 {[]string{"a.test"}, true, []string{"a.test"}, []string{"b.test"}},
		"HostRegexp(`^.*$`) && Host(`a.test`)":               {[]string{"a.test"}, true, []string{"a.test"}, []string{"b.test"}},
		"(Host(`a.test`) || Host(`b.test`)) && !Path(`/x)`)": {[]string{"a.test", "b.test"}, true, nil, []string{"c.test"}},
		"Host(`a.test`) && !Host(`b.test`)":                  {[]string{"a.test", "b.test"}, true, []string{"a.test"}, []string{"c.test"}},
		"Host(`a.test`) || PathPrefix(`/x`)":                 {[]string{"a.test"}, false, []string{"a.test", "c.test"}, nil},
		"HostRegexp(`^nope$`) || PathPrefix(`/`)":            {nil, false, []string{"a.test"}, nil},
		"Host(`*.nope.test`) || ClientIP(`0.0.0.0/0`)":       {nil, false, []string{"a.test"}, nil},
		"HostRegexp(`{sub:[a-z]+}.test`)":                    {nil, false, []string{"a.test"}, nil},
		"HostRegexp(`{sub}.test`)":                           {nil, false, []string{"a.test"}, nil},
		"Host(`{sub:[a-z]+}.test`)":                          {nil, false, []string{"a.test"}, nil},
		"HostRegexp(`^a[a-z]{1,3}\\.test$`)":                 {nil, false, []string{"abc.test"}, []string{"b.test"}},
		"HostRegexp(`^nope$`) && PathPrefix(`/`)":            {nil, false, []string{"nope"}, []string{"a.test"}},
		"PathPrefix(`/`) && HostRegexp(`^nope$`)":            {nil, false, []string{"nope"}, []string{"a.test"}},
		"HostRegexp(`(`)":                                    {nil, false, []string{"a.test"}, nil},
		"PathPrefix(`/`)":                                    {nil, false, []string{"a.test", ""}, nil},
		"ClientIP(`10.0.0.0/8`)":                             {nil, false, []string{"a.test"}, nil},
		"Header(`X`, `Host(`)":                               {nil, false, []string{"a.test"}, nil},
		"HostHeader(`a.test`)":                               {nil, false, []string{"b.test"}, nil},
		"!Host(`a.test`)":                                    {[]string{"a.test"}, false, []string{"b.test", "a.test"}, nil},
		"!(Host(`a.test`) && Path(`/`))":                     {[]string{"a.test"}, false, []string{"b.test"}, nil},
		"HostRegexp(`^.+\\.a\\.test$`)":                      {nil, false, []string{"x.a.test"}, []string{"a.test", "b.test"}},
		"Host(`*.a.test`)":                                   {nil, false, []string{"x.a.test"}, []string{"a.test", "b.test"}},
		"HostSNI(`*`)":                                       {nil, false, []string{"a.test"}, nil},
		"Host(``)":                                           {nil, false, []string{"a.test"}, nil},
		"Host(`bücher.test`)":                                {nil, false, []string{"xn--bcher-kva.test"}, nil},
		"Host(`a.test`) &&":                                  {[]string{"a.test"}, false, []string{"b.test"}, nil},
		"Host(`a.test`":                                      {nil, false, []string{"b.test"}, nil},
		"Host(`a.test`)) || (Path(`/`)":                      {[]string{"a.test"}, false, []string{"b.test"}, nil},
		"":                                                   {nil, false, []string{"b.test"}, nil},
	} {
		got := ReachOf(rule)
		if !slices.Equal(got.Hosts, tc.hosts) || got.Plain() != tc.plain {
			t.Errorf("%s: %+v plain %v", rule, got, got.Plain())
		}
		for _, h := range tc.may {
			if !got.May(h) {
				t.Errorf("%s cannot reach %q", rule, h)
			}
		}
		for _, h := range tc.not {
			if got.May(h) {
				t.Errorf("%s reaches %q", rule, h)
			}
		}
	}
}
