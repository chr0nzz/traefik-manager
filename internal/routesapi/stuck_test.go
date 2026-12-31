package routesapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type stuck struct {
	srv  *httptest.Server
	seen chan struct{}
	end  chan struct{}
}

func newStuck(t *testing.T) *stuck {
	s := &stuck{seen: make(chan struct{}, 100), end: make(chan struct{})}
	s.srv = httptest.NewServer(http.HandlerFunc(s.hang))
	t.Cleanup(func() { close(s.end); s.srv.Close() })
	return s
}

func (s *stuck) hang(_ http.ResponseWriter, r *http.Request) {
	s.seen <- struct{}{}
	select {
	case <-s.end:
	case <-r.Context().Done():
	}
}

func (s *stuck) asked(t *testing.T) {
	t.Helper()
	select {
	case <-s.seen:
	case <-time.After(5 * time.Second):
		t.Error("the version was not asked for")
	}
}
