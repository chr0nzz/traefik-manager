package settingsapi

import (
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestHasPassword(t *testing.T) {
	withHash := yamlrt.Map{{Key: "password_hash", Value: "$2b$04$x"}}
	cases := []struct {
		env        string
		unreadable bool
		s          yamlrt.Map
		want       bool
	}{
		{"", false, yamlrt.Map{}, false},
		{" \t", false, yamlrt.Map{{Key: "password_hash", Value: ""}}, false},
		{"pw", false, yamlrt.Map{}, true},
		{"", true, yamlrt.Map{}, true},
		{"", false, withHash, true},
	}
	for _, tc := range cases {
		if got := hasPassword(tc.env, tc.unreadable, tc.s); got != tc.want {
			t.Errorf("%q %v %v: got %v", tc.env, tc.unreadable, tc.s, got)
		}
	}
}
