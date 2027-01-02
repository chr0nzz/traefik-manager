package routesapi

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/pqlog"
)

func TestTheSavedDaysOfEachServerDecide(t *testing.T) {
	now := time.Now().UTC()
	line := func(at time.Time, curve, agent, status, client string) string {
		return fmt.Sprintf(`{"StartUTC":%q,"RouterName":"door@file","entryPointName":"websecure","RequestScheme":"https","TLSVersion":"1.3","TLSCipher":"TLS_AES_128_GCM_SHA256","TLSCurve":%q,"DownstreamStatus":%s,"ClientHost":%q,"RequestPath":"/","request_User-Agent":%q}`, at.Format(time.RFC3339), curve, status, client, agent)
	}
	read := func(lines ...string) *pqlog.Daily {
		path := filepath.Join(t.TempDir(), "access.log")
		os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
		d, _ := (&pqlog.Days{}).Read(t.Context(), path, now)
		return d
	}
	var steady []string
	for day := 1; day < 14; day++ {
		for range 30 {
			steady = append(steady, line(now.AddDate(0, 0, -day), "X25519MLKEM768", "Mozilla/5.0 Firefox/145.0", "200", "10.0.0.5"))
		}
	}
	older := line(now.AddDate(0, 0, -3), "X25519", "Mozilla/5.0 Chrome/90.0", "200", "10.0.0.6")
	bot := line(now.AddDate(0, 0, -3), "X25519", "Googlebot/2.1", "200", "203.0.113.9")
	path := filepath.Join(t.TempDir(), pqlog.StoreName)
	store := &pqlog.Store{Path: path}
	api := &API{Days: store}
	store.Put("", read(steady...), now)
	store.Put("a1", read(append(slices.Clone(steady), older)...), now)
	store.Put("a2", read(append(slices.Clone(steady), bot)...), now)
	store.SetOld("a3", true)
	if got := (&API{Days: &pqlog.Store{Path: path}}).savedDays(""); len(got.Days) != 13 || !got.Filling {
		t.Errorf("after a start nothing is judged before the first whole count: %d, %v", len(got.Days), got.Filling)
	}
	for server, want := range map[string]struct {
		days         int
		classic      int64
		filling, old bool
	}{"": {13, 0, false, false}, "a1": {13, 1, false, false}, "a2": {13, 0, false, false}, "a3": {0, 0, true, true}, "a4": {0, 0, true, false}} {
		got, classic := api.savedDays(server), int64(0)
		for _, rows := range got.Days {
			for _, r := range rows {
				classic += r.Classic
			}
		}
		if len(got.Days) != want.days || classic != want.classic || got.Filling != want.filling || got.Old != want.old {
			t.Errorf("%q: %d days, %d classic, %+v", server, len(got.Days), classic, want)
		}
	}
	os.WriteFile(path, []byte(`{"version": 1, "servers": {"": {"days"`), 0o600)
	if got := (&API{Days: &pqlog.Store{Path: path}}).savedDays(""); len(got.Days) != 0 || !got.Filling {
		t.Errorf("a damaged file: %+v", got)
	}
	if (&API{}).savedDays("") != nil {
		t.Error("nothing is saved here")
	}
}

func TestTheReadinessCheckReadsTheSavedDays(t *testing.T) {
	h, _ := homeGate(t)
	now := time.Now().UTC()
	h.api.PqCount = func(*gate.Call, string) []byte { return []byte(`{"known": false, "reason": "no_requests"}`) }
	d := pqlog.NewDaily()
	for day := 1; day < 14; day++ {
		d.Days[now.AddDate(0, 0, -day).Format(time.DateOnly)] = map[string]*pqlog.RouteDay{"zebra@file": {PQ: 90}}
	}
	d.Days[now.AddDate(0, 0, -3).Format(time.DateOnly)]["zebra@file"].Classic = 1
	h.api.Days = &pqlog.Store{Path: filepath.Join(t.TempDir(), pqlog.StoreName)}
	h.api.Days.Put("", d, now)
	w := h.do("GET", "/api/readiness", "", nil)
	var out struct {
		Result  string
		Period  struct{ Days int }
		Classic []struct{ Router, LastClassic string }
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if out.Result != "not_ready" || out.Period.Days != 13 || len(out.Classic) != 1 || out.Classic[0].Router != "zebra@file" || strings.Contains(w.Body.String(), "rotated") {
		t.Errorf("%s", w.Body)
	}
}
