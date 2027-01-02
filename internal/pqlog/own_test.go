package pqlog

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOnlyTheTestsOfTraefikManagerAreLeftOut(t *testing.T) {
	now, token := time.Now().UTC(), "0123456789abcdef0123456789abcdef"
	for name, tc := range map[string]struct {
		agent, path, curve string
		counted            bool
	}{
		"its test as an older device":     {"traefik-manager/2.0.0", "/api/way/" + token, "X25519", false},
		"the same below a path":           {"traefik-manager/2.0.0", "/tm/api/way/" + token + "?x=1", "X25519", false},
		"the same, no user agent logged":  {"", "/api/way/" + token, "X25519", false},
		"its health check":                {"traefik-manager/2.0.0 (health check)", "/", "X25519MLKEM768", false},
		"a health check of version 1":     {"traefik-manager/1.17.4 (health check)", "/", "X25519", false},
		"a name that only looks like it":  {"Player/2 traefik-manager/1 (health check)", "/", "X25519", true},
		"a device that uses its name":     {"traefik-manager/2.0.0", "/films", "X25519", true},
		"an app with a name like it":      {"traefik-manager-mobile/1.4", "/api/routes", "X25519", true},
		"a browser that opens the test":   {"Mozilla/5.0 Chrome/90.0", "/api/way/" + token, "X25519", true},
		"another path":                    {"traefik-manager/2.0.0", "/api/way/" + token + "/x", "X25519", true},
		"no token":                        {"", "/api/way/status", "X25519", true},
		"no token, but as long as one is": {"", "/api/way/0123456789abcdef0123456789abcdeX", "X25519", true},
	} {
		path := filepath.Join(t.TempDir(), "access.log")
		os.WriteFile(path, []byte(fmt.Sprintf(`{"StartUTC":%q,"RouterName":"site@file","entryPointName":"s","RequestScheme":"https","TLSVersion":"1.3","TLSCurve":%q,"DownstreamStatus":200,"ClientHost":"192.168.1.9","RequestPath":%q,"request_User-Agent":%q}`+"\n", now.Format(time.RFC3339), tc.curve, tc.path, tc.agent)), 0o600)
		d, _ := (&Days{}).Read(context.Background(), path, now)
		saved := int64(0)
		for _, rows := range d.Days {
			for _, r := range rows {
				saved += r.PQ + r.Classic + r.Other
			}
		}
		rep, err := New().Count(context.Background(), path, 0)
		if err != nil {
			t.Fatal(err)
		}
		if live := rep.t.pq + rep.t.classic + rep.t.other; (saved == 1) != tc.counted || live != saved {
			t.Errorf("%s: saved %d, live %d", name, saved, live)
		}
	}
}
