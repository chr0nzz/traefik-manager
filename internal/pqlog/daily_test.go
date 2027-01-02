package pqlog

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

var dayNow = time.Date(2027, 3, 10, 15, 0, 0, 0, time.UTC)

type logged struct {
	at                                time.Time
	route, curve, client, agent, path string
	status                            int
}

func (l logged) String() string {
	if l.at.IsZero() {
		l.at = dayNow.Add(-time.Hour)
	}
	if l.status == 0 {
		l.status = 200
	}
	m := map[string]any{"StartUTC": l.at.Format(time.RFC3339Nano), "DownstreamStatus": l.status, "RequestScheme": "https", "TLSVersion": "1.3", "TLSCurve": l.curve, "ClientHost": l.client, "RequestPath": l.path, "entryPointName": "s"}
	if l.route != "" {
		m["RouterName"] = l.route
	}
	if l.agent != "" {
		m["request_User-Agent"] = l.agent
	}
	raw, _ := json.Marshal(m)
	return string(raw) + "\n"
}

func daysOf(t *testing.T, path string) *Daily {
	t.Helper()
	all, _ := (&Days{}).Read(context.Background(), path, dayNow)
	return all
}

func TestWhatADayKeeps(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	const secret = "/private/letter-to-anna?token=abc"
	var b strings.Builder
	for _, l := range []logged{
		{route: "zebra@file", curve: "X25519MLKEM768", client: "203.0.113.9"},
		{route: "zebra@file", curve: "X25519", client: "192.168.7.31", agent: "Mozilla/5.0 (X11; Linux armv7l) CrKey/1.56", path: secret},
		{route: "s-conflicted-zebra@file", curve: "X25519", client: "100.77.1.2", agent: "ExoPlayerLib/2 (Linux; Android 9)", path: secret},
		{route: "zebra@file", curve: "X25519", client: "fd00::5", agent: "<script>alert(1)</script>", path: "/", status: 401},
		{route: "zebra@file", curve: "X25519", client: "198.51.100.7", agent: "okhttp/4", path: secret},
		{route: "zebra@file", curve: "X25519", client: "198.51.100.8", agent: "Mozilla/5.0 (Windows NT 6.1) Firefox/52.0", path: "/login"},
		{route: "zebra@file", curve: "X25519", client: "198.51.100.9", path: "/wp-admin", status: 404},
		{route: "zebra@file", curve: "X25519", client: "198.51.100.10", agent: "CensysInspect/1.1", path: "/x"},
		{curve: "X25519", client: "192.168.7.31", path: "/"},
		{route: "zebra@file", curve: "X25519", client: "172.18.0.2", agent: "traefik-manager/2.0 (health check)", path: "/"},
		{route: "zebra@file", curve: "X25519", client: "10.0.0.1", at: dayNow.AddDate(0, 0, -20)},
		{route: "zebra@file", curve: "X25519", client: "10.0.0.1", at: dayNow.AddDate(1, 0, 0)},
	} {
		b.WriteString(l.String())
	}
	os.WriteFile(path, []byte(b.String()+"not json\n{\"half\": "), 0o644)
	d := daysOf(t, path)
	r := d.Days["2027-03-10"]["zebra@file"]
	if len(d.Days) != 1 || len(d.Days["2027-03-10"]) != 2 || d.Days["2027-03-10"][""].Classic != 1 || r.PQ != 1 || r.Classic != 5 || r.Bots != 2 || d.Left["2027-03-10"] != 2 || len(d.Bots) != 0 || !d.Agents || d.Filling {
		t.Fatalf("%+v %+v", d, r)
	}
	if x := r.Home["chromecast"]; x == nil || !x.OK || r.Home["player/android"] == nil || r.Home["unknown"] == nil || r.Home["unknown"].OK || r.Away["androidapp"] == nil || r.Away["androidapp"].Real == 0 || r.Away["firefox/windows"] == nil || r.Away["firefox/windows"].Real > 0 {
		t.Errorf("%+v %+v", r.Home, r.Away)
	}
	store := &Store{Path: filepath.Join(t.TempDir(), StoreName)}
	if err := store.Put("", d, dayNow); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(store.Path)
	for _, leak := range []string{"192.168", "198.51", "203.0", "100.77", "fd00", "anna", "token", "login", "script", "Mozilla", "okhttp", "CrKey", "Censys"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("%q is stored: %s", leak, raw)
		}
	}
	if st, _ := os.Stat(store.Path); st.Mode().Perm() != 0o600 {
		t.Errorf("%v", st.Mode())
	}
}

func packed(text string) []byte {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	z.Write([]byte(text))
	z.Close()
	return b.Bytes()
}

func fresh(dir string) {
	list, _ := os.ReadDir(dir)
	for _, e := range list {
		os.Chtimes(filepath.Join(dir, e.Name()), dayNow, dayNow)
	}
}

func TestADayInSeveralFiles(t *testing.T) {
	dir := t.TempDir()
	path, at := filepath.Join(dir, "access.log"), func(name string) string { return filepath.Join(dir, name) }
	line := func(route, agent string, days int) string {
		return logged{route: route, curve: "X25519", client: "10.0.0.1", agent: agent, path: "/a", at: dayNow.AddDate(0, 0, -days)}.String()
	}
	os.WriteFile(path, []byte(line("a@file", "roku", 0)+line("a@file", "xbox", 0)), 0o644)
	os.WriteFile(at("access.log.1"), []byte(line("a@file", "docker/1", 0)+line("a@file", "docker/1", 1)), 0o644)
	os.WriteFile(at("access.log.2.gz"), packed(line("b@file", "git/2", 3)), 0o644)
	os.WriteFile(at("access-20270301.log"), []byte(line("c@file", "kodi", 9)), 0o644)
	os.WriteFile(at("other.log.1"), []byte(line("x@file", "kodi", 0)), 0o644)
	os.WriteFile(at("access.log.bak"), []byte(line("x@file", "kodi", 0)), 0o644)
	os.Symlink(at("other.log.1"), at("access.log.3"))
	os.Mkdir(at("access.log.4"), 0o755)
	os.WriteFile(at("access.log.5.gz"), []byte("no gzip at all"), 0o644)
	fresh(dir)
	d := daysOf(t, path)
	today := d.Days["2027-03-10"]["a@file"]
	if today.Classic != 3 || len(today.Home) != 3 || d.Days["2027-03-09"]["a@file"].Classic != 1 || d.Days["2027-03-07"]["b@file"] == nil || d.Days["2027-03-01"]["c@file"] == nil || strings.Contains(fmt.Sprint(d.Days), "x@file") {
		raw, _ := json.Marshal(d)
		t.Fatalf("%s", raw)
	}
	c := &Days{}
	_, c.files = c.Read(context.Background(), path, dayNow)
	os.Rename(path, at("access.log.0"))
	os.WriteFile(path, []byte(line("a@file", "plex", 0)), 0o644)
	fresh(dir)
	again, files := c.Read(context.Background(), path, dayNow)
	c.files = files
	if x := again.Days["2027-03-10"]["a@file"]; x.Classic != 4 || len(x.Home) != 4 {
		t.Errorf("rotated while counting: %+v", x)
	}
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(line("a@file", "plex", 0) + strings.TrimSuffix(line("a@file", "plex", 0), "\n"))
	f.Close()
	if x, _ := c.Read(context.Background(), path, dayNow); x.Days["2027-03-10"]["a@file"].Classic != 5 {
		t.Errorf("only whole new lines are added: %+v", x.Days["2027-03-10"]["a@file"])
	}
	os.WriteFile(path, []byte(line("a@file", "nintendo", 0)), 0o644)
	if x, _ := c.Read(context.Background(), path, dayNow); x.Days["2027-03-10"]["a@file"].Home["nintendo"] == nil {
		t.Errorf("a file that was emptied: %+v", x.Days["2027-03-10"]["a@file"])
	}
}

func TestTheStoreNeverForgetsADevice(t *testing.T) {
	path := filepath.Join(t.TempDir(), StoreName)
	store := &Store{Path: path}
	put := func(s *Store, agent string, n int, at time.Time) {
		log := filepath.Join(t.TempDir(), "access.log")
		os.WriteFile(log, []byte(strings.Repeat(logged{route: "a@file", curve: "X25519", client: "10.0.0.1", agent: agent, path: "/a"}.String(), n)), 0o644)
		if err := s.Put("x", daysOf(t, log), at); err != nil {
			t.Fatal(err)
		}
	}
	put(store, "roku", 9, dayNow)
	put(store, "kodi", 2, dayNow)
	store = &Store{Path: path}
	put(store, "roku", 9, dayNow)
	d, known := store.Of("x")
	if r := d.Days["2027-03-10"]["a@file"]; !known || r.Classic != 9 || r.Home["roku"].N != 9 || r.Home["player"].N != 2 {
		t.Errorf("counted twice or lost: %+v", d.Days)
	}
	if _, known := store.Of("y"); known {
		t.Error("a server nobody counted")
	}
	store.Put("x", NewDaily(), dayNow.AddDate(0, 0, KeptDays))
	if d, _ := store.Of("x"); len(d.Days) != 0 {
		t.Errorf("older than %d days: %+v", KeptDays, d.Days)
	}
	store.Only(map[string]bool{})
	if _, known := store.Of("x"); known {
		t.Error("a server that is gone stays")
	}
	for _, odd := range []string{"", "[]", `{"version":2,"servers":{"x":null}}`, `{"version":1,"servers":{"x":{"days":{"2027-03-10":{"a":null,"b":{"home":{"roku":null}}}}}}}`} {
		os.WriteFile(path, []byte(odd), 0o600)
		(&Store{Path: path}).Of("x")
	}
}

func TestHugeAndHostileLogs(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "access.log")
	good := logged{route: "a@file", curve: "X25519", client: "10.0.0.1", agent: "roku", path: "/a"}.String()
	os.WriteFile(path, []byte(strings.Repeat("x", 3*longLine)+"\n"+good+strings.Repeat("{", 100000)+"\n"+good), 0o644)
	if d := daysOf(t, path); d.Days["2027-03-10"]["a@file"].Classic != 2 {
		t.Errorf("after a line without end: %+v", d.Days)
	}
	bomb, _ := os.Create(path + ".1.gz")
	z := gzip.NewWriter(bomb)
	z.Write([]byte(good))
	zeros := make([]byte, 1<<20)
	for range 300 {
		z.Write(zeros)
	}
	z.Close()
	bomb.Close()
	fresh(dir)
	start := time.Now()
	all, _ := (&Days{Most: 20 << 20}).Read(context.Background(), path, dayNow)
	if took := time.Since(start); took > 3*time.Second || all.Days["2027-03-10"]["a@file"].Classic != 3 {
		t.Errorf("%s %+v", took, all.Days)
	}
	var many strings.Builder
	for i := range 4000 {
		many.WriteString(logged{route: fmt.Sprintf("r%d@file", i%3500), curve: "X25519", client: "10.0.0.1", agent: fmt.Sprintf("agent %d", i), path: "/a"}.String())
	}
	os.Remove(path + ".1.gz")
	os.WriteFile(path, []byte(many.String()), 0o644)
	if d := daysOf(t, path); len(d.Days["2027-03-10"]) != mostRoutes {
		t.Errorf("%d routes", len(d.Days["2027-03-10"]))
	}
	os.WriteFile(path, []byte(strings.Repeat(good, 20000)), 0o644)
	c := &Days{Bytes: 1 << 20}
	total := int64(0)
	for range 10 {
		all, c.files = c.Read(context.Background(), path, dayNow)
		if n := all.Days["2027-03-10"]["a@file"].Classic; n <= total && total < 20000 {
			t.Fatalf("a large log goes on where it stopped: %d after %d", n, total)
		} else {
			total = n
		}
	}
	if total != 20000 || all.Filling {
		t.Errorf("%d %v", total, all.Filling)
	}
}

func TestDeviceNames(t *testing.T) {
	for agent, want := range map[string]string{
		"": "Unknown device", "something/1": "Unknown device", "docker/27.3.1 go/go1.22": "Docker", "Mozilla/5.0 (Linux; Android 12) Chrome/90 CrKey/1.5": "Chromecast",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 16_0 like Mac OS X) Version/16.0 Safari/604.1": "Safari on iPhone or iPad", "Mozilla/5.0 (Windows NT 10.0) Chrome/100 Safari/537 Edg/100": "Edge on Windows",
		"Immich_Android_1.99": "Immich app on Android", "Lavf/60.3": "Video player", "ExoPlayer (Linux; Android 9)": "Video player on Android", "curl/8": "Script or program", "Uptime-Kuma/1.2": "Uptime monitor", "Mozilla/5.0+(compatible; UptimeRobot/2.0; http://www.uptimerobot.com/)": "Uptime monitor",
	} {
		if got := DeviceName(deviceOf([]byte(agent)), i18n.Null); got != want {
			t.Errorf("%q: %q", agent, got)
		}
	}
	if got := DeviceName("<b>/evil", i18n.Null); got != "Unknown device" {
		t.Errorf("%q", got)
	}
}

func TestAVisitOfAScannerIsNoRealUse(t *testing.T) {
	var lines strings.Builder
	for _, path := range []string{"/", "/login", "/login?next=/", "/assets/app.css", "/assets/app.js", "/favicon.ico"} {
		lines.WriteString(logged{route: "door@file", curve: "X25519", client: "203.0.113.9", agent: "Mozilla/5.0 (Windows NT 10.0) Chrome/109.0 Safari/537.36", path: path}.String())
	}
	log := filepath.Join(t.TempDir(), "access.log")
	os.WriteFile(log, []byte(lines.String()), 0o644)
	r := daysOf(t, log).Days["2027-03-10"]["door@file"]
	if x := r.Away["chrome/windows"]; x == nil || !x.OK || x.N != 6 || x.Real != 0 {
		t.Errorf("%+v", r.Away)
	}
}

func TestWhoIsLeftOut(t *testing.T) {
	const away, home = "198.51.100.7", "192.168.1.9"
	for name, tc := range map[string]struct {
		agent, client, route string
		status               int
		want                 judgement
	}{
		"an app whose login expired":     {"Jellyfin/2.6 (Android 9)", away, "a@file", 401, decides},
		"a method that is not allowed":   {"Java/1.8.0", away, "a@file", 405, decides},
		"too many requests":              {"okhttp/4", away, "a@file", 429, decides},
		"an error of the site":           {"okhttp/4", away, "a@file", 502, decides},
		"a monitor":                      {"Mozilla/5.0+(compatible; UptimeRobot/2.0; http://www.uptimerobot.com/)", away, "a@file", 200, decides},
		"an own script":                  {"health-probe/1.0", away, "a@file", 200, decides},
		"an own bot":                     {"homebot/1.0 (+https://example.org)", away, "a@file", 200, decides},
		"a phone with such a name":       {"Mozilla/5.0 (Linux; Android 10; CUBOT_X19) Chrome/109.0", away, "a@file", 200, decides},
		"another server":                 {"Mastodon/4.3 (+https://social.example)", away, "a@file", 200, decides},
		"a scanner":                      {"Mozilla/5.0 zgrab/0.x", away, "a@file", 200, leftOut},
		"a collector":                    {"Mozilla/5.0 (compatible; AhrefsBot/7.0)", away, "a@file", 200, leftOut},
		"somebody who guesses":           {"Mozilla/5.0 Chrome/109.0", away, "a@file", 404, leftOut},
		"refused":                        {"Mozilla/5.0 Chrome/109.0", away, "a@file", 403, leftOut},
		"no route":                       {"Mozilla/5.0 Chrome/109.0", away, "", 301, leftOut},
		"a search engine":                {"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)", away, "a@file", 200, searchEngine},
		"another one":                    {"Mozilla/5.0 (compatible; bingbot/2.0)", away, "a@file", 200, searchEngine},
		"at home, whatever the answer":   {"Mozilla/5.0 zgrab/0.x", home, "a@file", 404, decides},
		"at home, no route":              {"okhttp/4", home, "", 404, decides},
		"over Tailscale":                 {"okhttp/4", "100.77.1.2", "a@file", 404, decides},
		"an address that cannot be read": {"Mozilla/5.0 zgrab/0.x", "-", "a@file", 404, decides},
		"no address":                     {"", "", "a@file", 404, decides},
	} {
		e := entry{agent: []byte(tc.agent), client: []byte(tc.client), router: []byte(tc.route), status: []byte(strconv.Itoa(tc.status))}
		if got := e.judged(); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
		path := filepath.Join(t.TempDir(), "access.log")
		os.WriteFile(path, []byte(logged{route: tc.route, curve: "X25519", client: tc.client, agent: tc.agent, status: tc.status, path: "/x"}.String()), 0o600)
		d, n := daysOf(t, path), int64(0)
		for _, r := range d.Days["2027-03-10"] {
			n += r.Classic
		}
		rep, err := New().Count(context.Background(), path, 0)
		if err != nil {
			t.Fatal(err)
		}
		live := rep.t.classic - rep.t.left.classic - rep.t.search - rep.t.stray.classic
		if n != live || d.Left["2027-03-10"] != rep.t.bots || (rep.t.bots == 1) != (tc.want == leftOut) || (live == 1) != (tc.want == decides && (tc.route != "" || tc.status != 404)) {
			t.Errorf("%s: saved %d and %d left out, live %d and %d", name, n, d.Left["2027-03-10"], live, rep.t.bots)
		}
	}
}

func TestTheOldNumberGoesWhenTheDayIsReadAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), StoreName)
	old := `{"version":1,"servers":{"":{"days":{"2027-03-08":{"a@file":{"pq":10,"classic":1,"other":0}},"2027-03-09":{"a@file":{"pq":10,"classic":1,"other":0}},"2027-03-10":{"a@file":{"pq":10,"classic":1,"other":0}}},"bots":{"2027-03-08":5,"2027-03-09":5,"2027-03-10":5},"agents":true}}}`
	again := func() *Daily {
		d := NewDaily()
		d.Days["2027-03-09"] = map[string]*RouteDay{"a@file": {PQ: 10, Classic: 3, Bots: 2}}
		d.Left["2027-03-09"], d.All["2027-03-09"] = 2, 16
		d.Days["2027-03-10"] = map[string]*RouteDay{"a@file": {PQ: 4, Classic: 1}}
		d.Left["2027-03-10"], d.All["2027-03-10"] = 1, 6
		return d
	}
	os.WriteFile(path, []byte(old), 0o600)
	for range 2 {
		s := &Store{Path: path}
		for range 3 {
			s.Put("", again(), dayNow)
		}
		d, _ := s.Of("")
		if _, left := d.Bots["2027-03-09"]; left || d.Days["2027-03-09"]["a@file"].Classic != 3 || d.Days["2027-03-09"]["a@file"].PQ != 10 || d.Left["2027-03-09"] != 2 {
			t.Errorf("read again as a whole: %+v %+v", d.Bots, d.Days["2027-03-09"]["a@file"])
		}
		if r := d.Days["2027-03-10"]["a@file"]; d.Bots["2027-03-10"] != 5 || r.PQ != 10 || r.Classic != 1 {
			t.Errorf("only a part is still there: nothing lost, nothing twice: %+v %+v", d.Bots, r)
		}
		if d.Bots["2027-03-08"] != 5 || d.Days["2027-03-08"]["a@file"].Classic != 1 {
			t.Errorf("its log is gone: %+v", d.Bots)
		}
	}
}
