package gate

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

func callWith(t *testing.T, session string) *Call {
	t.Helper()
	q := &request{sess: auth.Session{}}
	if err := json.Unmarshal([]byte(session), &q.sess); err != nil {
		t.Fatal(err)
	}
	return &Call{q: q}
}

func TestFlashMessagesAreReadOnce(t *testing.T) {
	c := callWith(t, `{"a":1,"_flashes":[["success","Saved"],["error","<b>"],["error"],[1,"x"],{"x":1},5,null]}`)
	want := []Flash{{"success", "Saved"}, {"error", "<b>"}}
	if got := c.TakeFlashes(); !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
	if !c.q.modified || c.q.sess.Has("_flashes") || !c.q.sess.Has("a") {
		t.Errorf("session afterwards: %v, changed %v", c.q.sess, c.q.modified)
	}
	if got := c.TakeFlashes(); got != nil {
		t.Errorf("a second time: %v", got)
	}
}

func TestWithoutMessagesTheSessionStaysAsItIs(t *testing.T) {
	c := callWith(t, `{"a":1}`)
	if got := c.TakeFlashes(); got != nil || c.q.modified || !c.q.accessed {
		t.Errorf("%v, changed %v, read %v", got, c.q.modified, c.q.accessed)
	}
}

func TestFlashIsPlainJSON(t *testing.T) {
	c := callWith(t, `{"_flashes":[["success","Saved"]]}`)
	c.Flash("error", "Agent not found")
	got, err := auth.PyJSON(c.q.sess)
	if want := `{"_flashes":[["success","Saved"],["error","Agent not found"]]}`; err != nil || string(got) != want {
		t.Errorf("%s %v", got, err)
	}
	if !c.q.modified {
		t.Error("the session is not saved")
	}
	if all := c.TakeFlashes(); len(all) != 2 || all[1] != (Flash{"error", "Agent not found"}) {
		t.Errorf("%v", all)
	}
}

func TestLanguageInAQueryWithBrokenBytes(t *testing.T) {
	for query, want := range map[string]string{"x=%00%ff&lang=fr": "fr", "lang=%66r&lang=de": "fr", "lang": "", "l%61ng=nl": "nl", "a=1": "-", "lang=%ff": "%FF"} {
		got, ok := queryFirst(query, "lang")
		if !ok {
			got = "-"
		}
		if got != want {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}
}
