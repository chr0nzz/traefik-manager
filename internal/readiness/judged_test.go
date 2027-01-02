package readiness

import (
	"slices"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

func noted(r *Result, code string) string {
	for _, n := range r.Notes {
		if n.Code == code {
			return n.Text
		}
	}
	return ""
}

func TestTheResultIsTheSameBeforeAndAfterARotation(t *testing.T) {
	for name, tc := range map[string]struct {
		live         Seen
		saved        SavedRoute
		bots         int64
		result       string
		note, search string
	}{
		"a scanner":       {Seen{Classic: 3, Left: Part{Classic: 3}}, SavedRoute{Bots: 3}, 3, Ready, "3 requests from the internet looked like scanners, so they do not decide. Look for them in the access log, on these routes: web@file", ""},
		"a real device":   {Seen{Classic: 3}, SavedRoute{Classic: 3}, 0, NotReady, "", ""},
		"a search engine": {Seen{Classic: 3, Search: 3}, SavedRoute{Search: 3}, 0, Ready, "", "Search engines would no longer reach: web@file"},
		"all of them":     {Seen{Classic: 9, Left: Part{Classic: 3}, Search: 3}, SavedRoute{Classic: 3, Bots: 3, Search: 3}, 3, NotReady, "3 requests", "web@file"},
	} {
		for _, rotated := range []bool{false, true} {
			in := rotatedDaily()
			if tc.saved.PQ = 400; rotated {
				in.Saved.Days[ago(1)]["web@file"], in.Saved.Left = tc.saved, map[string]int64{ago(1): tc.bots}
			} else {
				c, web := in.Count, &in.Count.Routers[0]
				c.Classic, c.Left, c.Search, c.Bots = tc.live.Classic, tc.live.Left, tc.live.Search, tc.bots
				web.Classic, web.Left, web.Search = tc.live.Classic, tc.live.Left, tc.live.Search
				c.Days[0].Classic, c.Days[0].Left, c.Days[0].Search = tc.live.Classic, tc.live.Left, tc.live.Search
				tc.saved.PQ = 500
				in.Saved.Days[ago(0)]["web@file"], in.Saved.Left = tc.saved, map[string]int64{ago(0): tc.bots}
			}
			r := Check(in, i18n.Null)
			if r.Result != tc.result || !strings.HasPrefix(noted(r, "bots"), tc.note) || (noted(r, "bots") == "") != (tc.note == "") || !strings.HasSuffix(noted(r, "search"), tc.search) || (noted(r, "search") == "") != (tc.search == "") || r.Period.Classic != map[bool]int64{true: 3}[tc.result == NotReady] {
				t.Errorf("%s, rotated %v: %s %v %+v %+v", name, rotated, r.Result, codes(r), r.Notes, r.Period)
			}
		}
	}
}

func TestWhatNobodyKnowsAboutOlderDays(t *testing.T) {
	in := rotatedDaily()
	in.Saved.Before = map[string]int64{ago(8): 4, ago(9): 3, ago(10): -5}
	if r := Check(in, i18n.Null); r.Result != Ready || !strings.Contains(noted(r, "bots_before"), "up to 7 more requests") || noted(r, "bots") != "" {
		t.Errorf("%+v", r.Notes)
	}
}

func TestNotesNameOnlyRoutesThatWouldChange(t *testing.T) {
	in := rotatedDaily()
	in.Routers[0].Options = "own@file"
	in.Saved.Days[ago(2)]["web@file"] = SavedRoute{PQ: 400, Bots: 2, Search: 2}
	in.Saved.Days[ago(2)]["gone@file"] = SavedRoute{Search: 2}
	in.Saved.Left = map[string]int64{ago(2): 2}
	r := Check(in, i18n.Null)
	if noted(r, "search") != "" || strings.Contains(noted(r, "bots"), "web@file") || !strings.Contains(noted(r, "bots"), "2 requests") {
		t.Errorf("%+v", r.Notes)
	}
	in = rotatedDaily()
	in.Count.Home, in.Count.Stray = 2, Seen{Classic: 2}
	in.Count.Classic += 2
	if r = Check(in, i18n.Null); r.Result != Ready || !strings.Contains(noted(r, "no_route"), "2 requests matched no route") || slices.Contains(codes(r), "classic") {
		t.Errorf("%s %+v", r.Result, r.Notes)
	}
}

func TestAnAgentWithoutTheNewNumbersCountsEverything(t *testing.T) {
	in := rotatedDaily()
	in.Count.Classic, in.Count.Routers[0].Classic = 3, 3
	if r := Check(in, i18n.Null); r.Result != NotReady || r.Period.Classic != 3 {
		t.Errorf("%s %+v", r.Result, r.Period)
	}
}
