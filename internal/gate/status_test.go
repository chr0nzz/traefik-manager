package gate

import (
	"net/http/httptest"
	"testing"
)

type statusHandler struct {
	stubHandler
	status int
}

func (h *statusHandler) Serve(c *Call) Reply { return Reply{Status: h.status, Body: []byte("{}")} }

func TestStatusCodesNoBrowserKnowsBecome502(t *testing.T) {
	for status, want := range map[int]int{0: 502, 42: 502, 101: 502, 199: 502, 200: 200, 599: 599, 600: 502, 1000: 502} {
		g, _ := handlerGate(t, &statusHandler{status: status})
		r := httptest.NewRequest("GET", "/api/auth/otp/status", nil)
		r.AddCookie(signedIn(t))
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%d: answered %d", status, w.Code)
		}
	}
}
