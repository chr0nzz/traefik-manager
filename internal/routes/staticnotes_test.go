package routes

import (
	"fmt"
	"testing"
)

func TestStaticNotes(t *testing.T) {
	for text, want := range map[string]string{
		"": "false false", "accessLog: {}\n": "false false", "accessLog:\n  filters: {}\n": "false false", "accessLog:\n  filters: {statusCodes: ['500']}\n": "true false", "accesslog: {Filters: {minDuration: 1s}}\n": "true false",
		"accessLog: {addInternals: true}\n": "false true", "[accessLog]\naddInternals = true\n[accessLog.filters]\nretryAttempts = true\n": "true true",
	} {
		n, known := StaticNotesOf(text)
		if got := fmt.Sprint(n.Filtered, n.Internals); got != want || !known {
			t.Errorf("%q: %s %v", text, got, known)
		}
	}
	n, _ := StaticNotesOf("serversTransport: {curvePreferences: [X25519]}\ntcpServersTransport: {tls: {minVersion: VersionTLS13}}\n")
	if n.HTTP == nil || len(n.HTTP.Curves) != 1 || n.TCP == nil || n.TCP.MinVersion != "VersionTLS13" {
		t.Errorf("%+v", n)
	}
	if _, known := StaticNotesOf("a: ["); known {
		t.Error("broken YAML is known")
	}
}
