package backupsapi

import (
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/routes"
)

func TestARestoredBackupSaysWhatHappenedToTheWay(t *testing.T) {
	const kept = "http: {routers: {tm: {rule: \"Host(`tm.test`)\", service: s, tls: {options: tm-compatible}}}}\ntls: {options: {tm-compatible: {minVersion: VersionTLS12}}}\n"
	const open = "http: {routers: {tm: {rule: \"Host(`tm.test`)\", service: s, tls: {}}}}\n"
	const strict = "tls: {options: {default: {minVersion: VersionTLS13, curvePreferences: [X25519MLKEM768]}}}\n"
	for name, tc := range map[string]struct{ now, back, says string }{
		"from before the way was kept": {kept, open, "may no longer reach Traefik Manager"},
		"from the strict time":         {open, open + strict, "Older devices are refused now"},
		"profile gone":                 {kept, strings.Split(kept, "tls: {options: {tm")[0], "may no longer reach Traefik Manager"},
		"a name this version refuses":  {open, open + strings.Replace(strict, "default", "other", 1), "does not accept X25519MLKEM768"},
		"the same":                     {kept, kept, ""},
		"no way is kept here":          {kept, "http: {}\ntls: {}\n", ""},
		"nothing about it":             {open, "http: {}\n", ""},
	} {
		r := newRig(t, "", nil)
		r.api.Way = func(*gate.Call, string) (live routes.WayLive, hosts []string) {
			live.Version = func() string { return "3.4.5" }
			if name == "no way is kept here" {
				return live, nil
			}
			return live, []string{"tm.test"}
		}
		r.write("dynamic.yml", tc.now)
		r.write("backups/dynamic.yml"+stamp, tc.back)
		code, _, body := r.do("POST", "/api/restore/dynamic.yml"+stamp, "")
		if code != 200 || r.read("dynamic.yml") != tc.back || strings.Contains(body, "warning") != (tc.says != "") || !strings.Contains(body, tc.says) {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
}
