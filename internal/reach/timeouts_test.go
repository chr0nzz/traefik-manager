package reach

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	sendTimeouts[time.Second] = true
	os.Exit(m.Run())
}

func TestSendRefusesTimeoutsOutsideTheList(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer srv.Close()
	g := &HTTPGetter{Client: NewHTTPClient(func(string) string { return "" })}
	for i := range 50 {
		d := 7*time.Second + time.Duration(i)*time.Millisecond
		for _, open := range []bool{false, true} {
			_, err := g.Send(context.Background(), &Request{Method: "GET", URL: srv.URL, Timeout: d, Open: open, Insecure: !open})
			if !errors.Is(err, ErrTimeout) {
				t.Fatalf("timeout %s: %v", d, err)
			}
		}
	}
	if hits != 0 || len(g.variants) != 0 {
		t.Fatalf("%d requests sent, %d transports cached", hits, len(g.variants))
	}
	for _, d := range []time.Duration{2 * time.Second, 3 * time.Second, 4 * time.Second, 5 * time.Second, 8 * time.Second, 10 * time.Second, 15 * time.Second} {
		if _, err := g.Send(context.Background(), &Request{Method: "GET", URL: srv.URL, Timeout: d, Open: true}); err != nil {
			t.Fatalf("timeout %s: %v", d, err)
		}
	}
	if hits != 7 || len(g.variants) != 7 {
		t.Fatalf("%d requests, %d transports", hits, len(g.variants))
	}
}
