package viewtest

import (
	"encoding/json"
	"net/http/httptest"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/flaskcookie"
)

func sameSession(w *httptest.ResponseRecorder, c Case, m Meta) bool {
	text := func(s map[string]any) string {
		b, _ := auth.PyJSON(s)
		return string(b)
	}
	var v1 map[string]any
	json.Unmarshal(c.Cookie, &v1)
	v1 = flaskcookie.Plain(v1)
	for _, cookie := range w.Result().Cookies() {
		now, _ := auth.NewSessionCodec([]byte(m.SecretKey)).Decode(cookie.Value, time.Unix(0, int64(m.Now*1e9)))
		b, _ := json.Marshal(now)
		var plain map[string]any
		json.Unmarshal(b, &plain)
		return text(plain) == text(v1)
	}
	return len(v1) == 0
}
