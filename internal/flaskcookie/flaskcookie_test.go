package flaskcookie

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

func TestSessionsOfV1AreReadAndTranslated(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "auth", "testdata", "python.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		SecretKey string `json:"secret_key"`
		Now       int64  `json:"now"`
		Sessions  []struct{ Name, Cookie, Payload string }
	}
	if err := json.Unmarshal(raw, &v); err != nil || len(v.Sessions) < 5 {
		t.Fatal(err, len(v.Sessions))
	}
	key, now := []byte(v.SecretKey), time.Unix(v.Now, 0)
	for _, s := range v.Sessions {
		if _, err := auth.NewSessionCodec(key).Decode(s.Cookie, now); err == nil {
			t.Errorf("%s: the program takes a cookie of v1", s.Name)
		}
		if strings.Contains(s.Payload, `{" `) && !strings.Contains(s.Payload, `{" t"`) {
			continue
		}
		var want map[string]any
		dec := json.NewDecoder(strings.NewReader(s.Payload))
		dec.UseNumber()
		dec.Decode(&want)
		got, err := auth.NewSessionCodec(key).Decode(Translate(s.Cookie, key, now), now)
		if err != nil {
			t.Errorf("%s: %v", s.Name, err)
			continue
		}
		a, _ := auth.PyJSON(got)
		b, _ := auth.PyJSON(Plain(want))
		if string(a) != string(b) {
			t.Errorf("%s: %s, want %s", s.Name, a, b)
		}
		if other := Translate(s.Cookie, []byte("another key"), now); other != s.Cookie {
			t.Errorf("%s: translated with another key", s.Name)
		}
	}
}
