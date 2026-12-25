package gate

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type largeHandler struct {
	stubHandler
	limit    int
	prepared int
	got      int
}

func (h *largeHandler) BodyLimit() int { return h.limit }
func (h *largeHandler) Prepare(c *Call) bool {
	h.prepared++
	h.got = len(c.Body)
	return true
}

func TestLargeBodiesAreReadAfterSignIn(t *testing.T) {
	h := &largeHandler{limit: 256 << 10}
	g, s := handlerGate(t, h)
	send := func(size int, cookie *http.Cookie) (*httptest.ResponseRecorder, int64) {
		*h = largeHandler{limit: h.limit}
		s.called = false
		body := &countingReader{r: strings.NewReader(strings.Repeat("x", size))}
		r := httptest.NewRequest("GET", "/api/auth/otp/status", body)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return w, body.n.Load()
	}
	if w, n := send(200<<10, nil); w.Code != 401 || h.served || s.called || n > 2*maxGoBytes {
		t.Fatalf("anonymous: %d, served %v, forwarded %v, read %d", w.Code, h.served, s.called, n)
	}
	if w, _ := send(200<<10, signedIn(t)); w.Code != 200 || !h.served || s.called || h.prepared != 1 || h.got != 200<<10 {
		t.Fatalf("signed in: %d, served %v, forwarded %v, prepared %d with %d bytes", w.Code, h.served, s.called, h.prepared, h.got)
	}
	if w, n := send(3<<20, signedIn(t)); w.Code != 413 || h.served || s.called || n > int64(h.limit)+64<<10 {
		t.Fatalf("over the limit: %d, served %v, forwarded %v, read %d", w.Code, h.served, s.called, n)
	}
	if _, _ = send(10, signedIn(t)); !h.served || h.prepared != 1 || h.got != 10 {
		t.Fatalf("small: served %v, prepared %d with %d bytes", h.served, h.prepared, h.got)
	}
}
