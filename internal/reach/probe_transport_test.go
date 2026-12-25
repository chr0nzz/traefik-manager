package reach

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/version"
)

type seenRequest struct{ method, ua, path string }

func probeServer(t *testing.T, tlsOn bool, h func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, *[]seenRequest) {
	var mu sync.Mutex
	seen := &[]seenRequest{}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*seen = append(*seen, seenRequest{r.Method, r.Header.Get("User-Agent"), r.URL.Path})
		mu.Unlock()
		h(w, r)
	})
	var srv *httptest.Server
	if tlsOn {
		srv = httptest.NewTLSServer(handler)
	} else {
		srv = httptest.NewServer(handler)
	}
	t.Cleanup(srv.Close)
	return srv, seen
}

func realProber() *Prober {
	return &Prober{Client: &Client{Getter: &HTTPGetter{Client: NewHTTPClient(noEnv)}, Resolver: net.DefaultResolver}, Clock: MonotonicClock()}
}

func TestProbeSendsHealthUserAgentAndSkipsVerify(t *testing.T) {
	srv, seen := probeServer(t, true, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	out := realProber().Probe(srv.URL+"/x", "")
	if out["ok"] != true || out["status_code"] != int64(204) {
		t.Fatalf("%v", out)
	}
	if len(*seen) != 1 || (*seen)[0].method != "HEAD" || (*seen)[0].ua != version.UserAgent()+" (health check)" {
		t.Fatalf("%+v", *seen)
	}
}

func TestProbeRetriesWithGetWithoutReadingTheBody(t *testing.T) {
	srv, seen := probeServer(t, false, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "HEAD" {
			w.WriteHeader(405)
			return
		}
		w.WriteHeader(200)
		chunk := []byte(strings.Repeat("x", 1<<20))
		for i := 0; i < 64; i++ {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	})
	start := time.Now()
	out := realProber().Probe(srv.URL, "")
	if out["ok"] != true || out["status_code"] != int64(200) {
		t.Fatalf("%v", out)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("took %v", time.Since(start))
	}
	if len(*seen) != 2 || (*seen)[0].method != "HEAD" || (*seen)[1].method != "GET" {
		t.Fatalf("%+v", *seen)
	}
}

func TestProbeDoesNotFollowRedirects(t *testing.T) {
	srv, seen := probeServer(t, false, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://169.254.169.254/latest/meta-data/")
		w.WriteHeader(302)
	})
	out := realProber().Probe(srv.URL, "")
	if out["ok"] != true || out["unverified"] != true || out["status_code"] != int64(302) {
		t.Fatalf("%v", out)
	}
	if len(*seen) != 1 {
		t.Fatalf("%+v", *seen)
	}
}

func TestProbeClosedConnectionRetriesWithGet(t *testing.T) {
	srv, seen := probeServer(t, false, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "HEAD" {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				conn.Close()
			}
			return
		}
		w.WriteHeader(200)
	})
	out := realProber().Probe(srv.URL, "")
	if out["ok"] != true || out["status_code"] != int64(200) {
		t.Fatalf("%v", out)
	}
	methods := []string{}
	for _, s := range *seen {
		methods = append(methods, s.method)
	}
	if methods[len(methods)-1] != "GET" {
		t.Fatalf("%v", methods)
	}
}

func TestProbeRefusesBlockedAddressAtDialTime(t *testing.T) {
	out := realProber().Probe("http://169.254.169.254/latest/meta-data/", "")
	if out["ok"] != false || out["latency_ms"] != nil {
		t.Fatalf("%v", out)
	}
	if verdict := realProber().BackendState("http://169.254.169.254/"); verdict != "unknown" {
		t.Fatalf("backend %q", verdict)
	}
}

func TestProbeTLSFailureIsDown(t *testing.T) {
	srv, _ := probeServer(t, false, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	target := "https://" + strings.TrimPrefix(srv.URL, "http://")
	if v := realProber().BackendState(target); v != "down" {
		t.Fatalf("%q", v)
	}
}

func TestProbeStopsWithTheRequest(t *testing.T) {
	srv, seen := probeServer(t, false, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p := realProber()
	p.Ctx = ctx
	if out := p.Probe(srv.URL, ""); out["ok"] != false || len(*seen) != 0 {
		t.Fatalf("%v after the caller left, %d requests", out, len(*seen))
	}
}

func TestPoolChecksAFewServersAtOnce(t *testing.T) {
	var now, most atomic.Int32
	srv, seen := probeServer(t, false, func(w http.ResponseWriter, r *http.Request) {
		n := now.Add(1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		time.Sleep(40 * time.Millisecond)
		now.Add(-1)
		w.WriteHeader(200)
	})
	var urls []string
	for i := range 4 * PoolWorkers {
		urls = append(urls, fmt.Sprintf("%s/%d", srv.URL, i))
	}
	pool := realProber().PoolHealth(urls)
	if pool == nil || pool.Up != len(urls) || len(*seen) != len(urls) {
		t.Fatalf("%+v, %d requests", pool, len(*seen))
	}
	if m := most.Load(); m > PoolWorkers || m < 2 {
		t.Fatalf("%d checks at once, want 2 to %d", m, PoolWorkers)
	}
}
