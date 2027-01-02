package readiness

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

func kept(from, to int, row SavedRoute) *Saved {
	out := &Saved{Days: map[string]map[string]SavedRoute{}}
	for i := from; i <= to; i++ {
		out.Days[ago(i)] = map[string]SavedRoute{"web@file": row}
	}
	return out
}

func ago(days int) string { return now.AddDate(0, 0, -days).Format(time.DateOnly) }

func rotatedDaily() Input {
	in := good()
	in.Count.Rotated, in.Count.Start = true, now.Add(-12*time.Hour).Format(time.RFC3339)
	in.Count.Days = days(0, 0, 500)
	in.Count.PQ, in.Count.Routers[0].PQ, in.Count.Curves[0].N = 500, 500, 500
	in.Saved = kept(0, 13, SavedRoute{PQ: 400})
	return in
}

func TestSavedDaysCountAfterADailyRotation(t *testing.T) {
	r := Check(rotatedDaily(), i18n.Null)
	if r.Result != Ready || len(r.Reasons) > 0 || r.Period.Days != 14 || r.Period.From != ago(13) || r.Period.Requests != 500+13*400 {
		t.Errorf("%s %v %+v", r.Result, codes(r), r.Period)
	}
	in := rotatedDaily()
	in.Count = &Count{Reason: "no_requests"}
	in.Saved = kept(1, 13, SavedRoute{PQ: 400})
	if r := Check(in, i18n.Null); r.Result != Ready || r.Period.Days != 13 {
		t.Errorf("just rotated, no request yet: %s %v", r.Result, codes(r))
	}
	in.Count.Reason = "not_json"
	if r := Check(in, i18n.Null); r.Result != CannotTell || codes(r)[0] != "count_not_json" {
		t.Errorf("a log nobody can read now: %s %v", r.Result, codes(r))
	}
}

func TestAnOlderDeviceOnASavedDayDecides(t *testing.T) {
	in := rotatedDaily()
	in.Saved.Days[ago(3)]["web@file"] = SavedRoute{PQ: 400, Classic: 2}
	r := Check(in, i18n.Null)
	if r.Result != NotReady || codes(r)[0] != "classic" || !slices.Equal(r.Reasons[0].Routers.List, []string{"web@file"}) || r.Period.Classic != 2 || len(r.Classic) != 1 || r.Classic[0].LastClassic != ago(3) {
		t.Errorf("%s %v %+v", r.Result, codes(r), r.Classic)
	}
	in.Saved.Days[ago(3)] = map[string]SavedRoute{"web@file": {PQ: 400}, "gone@file": {Classic: 1}}
	if r = Check(in, i18n.Null); r.Result != NotReady || r.Classic[0].Router != "gone@file" {
		t.Errorf("a route the current log does not name: %s %+v", r.Result, r.Classic)
	}
	in = rotatedDaily()
	in.Routers[0].Options = "own@file"
	in.Saved.Days[ago(3)]["web@file"] = SavedRoute{PQ: 400, Classic: 9}
	if r = Check(in, i18n.Null); r.Result == NotReady || r.Period.Classic != 0 || len(r.Classic) != 0 {
		t.Errorf("a route with a profile of its own: %s %v", r.Result, codes(r))
	}
}

func TestADayInBothIsCountedOnce(t *testing.T) {
	in := rotatedDaily()
	in.Count.Classic, in.Count.Routers[0].Classic = 3, 3
	in.Saved.Days[ago(0)]["web@file"] = SavedRoute{PQ: 500, Classic: 3}
	if r := Check(in, i18n.Null); r.Period.Classic != 3 || r.Classic[0].Classic != 3 || r.Period.PQ != 500+13*400 || r.Period.onDays != 503+13*400 {
		t.Errorf("%+v %+v", r.Period, r.Classic)
	}
	in.Saved.Days[ago(0)]["web@file"] = SavedRoute{PQ: 900, Classic: 5}
	if r := Check(in, i18n.Null); r.Period.Classic != 5 || r.Period.PQ != 900+13*400 {
		t.Errorf("the part of today that was rotated away: %+v", r.Period)
	}
}

func TestTooFewSavedDays(t *testing.T) {
	few := func(change func(in *Input)) *Result {
		in := rotatedDaily()
		in.Saved = kept(0, 2, SavedRoute{PQ: 400})
		change(&in)
		return Check(in, i18n.Null)
	}
	for name, tc := range map[string]struct {
		change func(in *Input)
		code   string
		text   string
	}{
		"three days":          {func(in *Input) {}, "short", "counted 3 of 7 days"},
		"being filled":        {func(in *Input) { in.Saved.Filling = true }, "filling", "still being counted"},
		"nothing saved":       {func(in *Input) { in.Saved = &Saved{Filling: true} }, "filling", ""},
		"an older agent":      {func(in *Input) { in.Saved = &Saved{Filling: true, Old: true} }, "no_days", "Update the agent"},
		"without the days":    {func(in *Input) { in.Saved = nil }, "short", "counted 1 of 7 days"},
		"many saved, filling": {func(in *Input) { in.Saved = kept(0, 13, SavedRoute{PQ: 400}); in.Saved.Filling = true }, "filling", ""},
		"days without a number": {func(in *Input) {
			in.Saved.Days["2027-13-40"], in.Saved.Days[ago(5)] = in.Saved.Days[ago(1)], map[string]SavedRoute{}
		}, "short", "counted 3 of 7 days"},
		"one request a day": {func(in *Input) { in.Saved = kept(1, 13, SavedRoute{PQ: 1}) }, "short", "counted 1 of 7 days"},
		"days to come":      {func(in *Input) { in.Saved = kept(-9, 2, SavedRoute{PQ: 400}) }, "short", "counted 3 of 7 days"},
	} {
		if r := few(tc.change); r.Result != CannotTell || !slices.Equal(codes(r), []string{tc.code}) || !strings.Contains(r.Reasons[0].Text, tc.text) || strings.Contains(r.Reasons[0].Text, "rotat") {
			t.Errorf("%s: %s %v %s", name, r.Result, codes(r), r.Reasons[0].Text)
		}
	}
	in := rotatedDaily()
	for i := 1; i < 13; i += 2 {
		delete(in.Saved.Days, ago(i))
	}
	if r := Check(in, i18n.Null); r.Result != Ready || r.Period.Days != 8 {
		t.Errorf("gaps: %s %v %d", r.Result, codes(r), r.Period.Days)
	}
	in = good()
	in.Saved = &Saved{Old: true}
	if r := Check(in, i18n.Null); r.Result != Ready {
		t.Errorf("an older agent with a long log: %s %v", r.Result, codes(r))
	}
}

func TestDaysBeforeTraefikWroteTheKeyExchange(t *testing.T) {
	in := rotatedDaily()
	for i := 9; i < 14; i++ {
		in.Saved.Days[ago(i)]["web@file"] = SavedRoute{Other: 400}
	}
	in.Saved.Days[ago(8)]["web@file"] = SavedRoute{PQ: 100, Other: 200}
	if r := Check(in, i18n.Null); r.Result != Ready || r.Period.Days != 9 || r.Period.From != ago(8) {
		t.Errorf("%s %v %+v", r.Result, codes(r), r.Period)
	}
	in.Saved.Days[ago(4)]["web@file"] = SavedRoute{PQ: 400, Other: 2}
	if r := Check(in, i18n.Null); !slices.Equal(codes(r), []string{"other"}) {
		t.Errorf("an unknown key exchange later: %v", codes(r))
	}
}

func TestNumbersNobodyCanCount(t *testing.T) {
	for name, odd := range map[string]SavedRoute{"negative": {PQ: 400, Classic: -2}, "too large": {PQ: 1<<63 - 1, Classic: 1<<63 - 1}} {
		in := rotatedDaily()
		in.Saved.Days[ago(3)]["web@file"] = SavedRoute{PQ: 400, Classic: 2}
		in.Saved.Days[ago(5)]["web@file"] = odd
		in.Saved.Days[ago(6)] = map[string]SavedRoute{"web@file": {PQ: -400, Classic: -400, Other: -9}}
		if r := Check(in, i18n.Null); r.Result != NotReady || codes(r)[0] != "classic" || r.Period.Classic < 2 || r.Period.PQ < 0 || r.Period.Days != 13 {
			t.Errorf("%s: %s %v %+v", name, r.Result, codes(r), r.Period)
		}
	}
}
