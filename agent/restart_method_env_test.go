package main

import "testing"

func TestRestartMethodIsCaseInsensitive(t *testing.T) {
	for _, v := range []string{"Proxy", "PROXY", " proxy "} {
		t.Setenv("TMA_API_KEY", "k")
		t.Setenv("RESTART_METHOD", v)
		if got := loadConfig().RestartMethod; got != "proxy" {
			t.Fatalf("RESTART_METHOD=%q: want proxy, got %q", v, got)
		}
	}
}
