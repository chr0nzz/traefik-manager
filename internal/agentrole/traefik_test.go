package agentrole

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

var traefikPaths = []string{"/api/traefik/overview", "/api/traefik/version", "/api/traefik/entrypoints", "/api/traefik/router/http/web@file",
	"/api/traefik/routers", "/api/traefik/services", "/api/traefik/middlewares"}

type spy struct {
	*httptest.Server
	mu   sync.Mutex
	seen []*http.Request
}

func spying(t *testing.T, serve http.HandlerFunc) *spy {
	t.Helper()
	s := &spy{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.seen = append(s.seen, r)
		s.mu.Unlock()
		serve(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *spy) take() []*http.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.seen
	s.seen = nil
	return out
}

func says(text string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(text)) }
}

func (a *inside) object(t *testing.T, path string, status int) map[string]any {
	t.Helper()
	w := a.ask("GET", path, "", mainKey)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != status {
		t.Fatalf("%s: %d %.300s %v", path, w.Code, w.Body, err)
	}
	return out
}

func numbered(from, to int) string {
	rows := make([]string, 0, to-from)
	for i := from; i < to; i++ {
		rows = append(rows, fmt.Sprintf(`{"name":"r%d"}`, i))
	}
	return "[" + strings.Join(rows, ",") + "]"
}

func TestThePasswordGoesOnlyToTheConfiguredAddress(t *testing.T) {
	other := spying(t, says("[]"))
	status := 0
	api := spying(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", other.URL+"/api/overview")
		w.WriteHeader(status)
	})
	a := within(t, t.TempDir(), "TMA_DEBUG=true", "TMA_RATE_LIMIT=0", "TRAEFIK_API_URL="+api.URL, "TRAEFIK_API_USER=j\u00fcrgen", "TRAEFIK_API_PASSWORD=made-up-p\u00e4ss")
	for _, status = range []int{301, 302, 303, 307, 308} {
		for _, path := range traefikPaths {
			w := a.ask("GET", path, "", mainKey)
			if w.Code != 502 || !strings.Contains(w.Body.String(), "redirect not followed") || strings.Contains(w.Body.String(), other.URL) {
				t.Errorf("%d %s: %d %s", status, path, w.Code, w.Body)
			}
			asked := api.take()
			if len(asked) == 0 {
				t.Errorf("%s asked nothing", path)
			}
			for _, r := range asked {
				if user, password, _ := r.BasicAuth(); user != "j\u00fcrgen" || password != "made-up-p\u00e4ss" || r.Method != "GET" || !strings.HasPrefix(r.UserAgent(), "traefik-manager-agent/") {
					t.Errorf("%s: %s %v", path, r.Method, r.Header)
				}
			}
		}
	}
	if stolen := other.take(); len(stolen) != 0 {
		t.Errorf("a redirect was followed: %d requests, %v", len(stolen), stolen[0].Header)
	}
	if log := a.out.String(); strings.Contains(log, "made-up") || strings.Contains(log, "bWFkZS11cC") || !strings.Contains(log, "[debug] traefik") {
		t.Errorf("log: %.500s", log)
	}
}

func TestALoginInTheAddressIsUsedAndNeverShown(t *testing.T) {
	api := spying(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) })
	host := strings.TrimPrefix(api.URL, "http://")
	for address, reaches := range map[string]bool{
		"http://admin:made-up@" + host: true, "admin:made-up@" + host: false, "http://admin:made-up%zz@" + host: false, "http://admin:made-up/x@" + host: false,
	} {
		a := within(t, t.TempDir(), "TMA_DEBUG=true", "TRAEFIK_API_URL="+address)
		for _, path := range traefikPaths {
			w := a.ask("GET", path, "", mainKey)
			if strings.Contains(w.Body.String(), "made-up") || w.Code < 500 {
				t.Errorf("%s %s: %d %s", address, path, w.Code, w.Body)
			}
		}
		asked := api.take()
		if (len(asked) > 0) != reaches {
			t.Errorf("%s: %d requests", address, len(asked))
		}
		for _, r := range asked {
			if user, password, _ := r.BasicAuth(); user != "admin" || password != "made-up" {
				t.Errorf("%s: %v", address, r.Header)
			}
		}
		if strings.Contains(a.out.String(), "made-up") {
			t.Errorf("log: %s", a.out)
		}
	}
}

func TestTheProxyOfTheEnvironmentIsNotAskedForTraefik(t *testing.T) {
	proxy := spying(t, says("[]"))
	a := within(t, t.TempDir(), "HTTP_PROXY="+proxy.URL, "http_proxy="+proxy.URL, "TRAEFIK_API_URL=http://traefik.invalid", "TRAEFIK_API_USER=admin", "TRAEFIK_API_PASSWORD=made-up")
	for _, path := range traefikPaths {
		if got := a.object(t, path, 502); !strings.Contains(fmt.Sprint(got["error"]), "traefik.invalid does not resolve") {
			t.Errorf("%s: %v", path, got)
		}
	}
	if asked := proxy.take(); len(asked) != 0 {
		t.Errorf("the proxy saw %d requests", len(asked))
	}
}

func TestAnswersThatAreNotJSONAreErrors(t *testing.T) {
	text := ""
	api := spying(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(text)) })
	a := within(t, t.TempDir(), "TMA_RATE_LIMIT=0", "TRAEFIK_API_URL="+api.URL)
	for _, text = range []string{"", " ", "<html>", "[", `[{"a":}]`, "[] []", "nul"} {
		for _, path := range traefikPaths {
			if got := a.object(t, path, 502); got["ok"] != false || !strings.Contains(fmt.Sprint(got["error"]), "not JSON") {
				t.Errorf("%q %s: %v", text, path, got)
			}
		}
	}
}

func TestTraefikAnswersHaveASizeLimit(t *testing.T) {
	size := 0
	api := spying(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("[" + strings.Repeat(" ", size-2) + "]")) })
	a := within(t, t.TempDir(), "TRAEFIK_API_URL="+api.URL)
	s := a.traefik.(*traefik)
	if s.maxBody != 32<<20 || s.limit != 12*time.Second {
		t.Errorf("limits %d %s", s.maxBody, s.limit)
	}
	s.maxBody = 4096
	for _, path := range traefikPaths {
		size = 4096
		if w := a.ask("GET", path, "", mainKey); w.Code != 200 {
			t.Errorf("%s at the limit: %d %s", path, w.Code, w.Body)
		}
		size = 4097
		if got := a.object(t, path, 502); !strings.Contains(fmt.Sprint(got["error"]), "too large") {
			t.Errorf("%s over the limit: %v", path, got)
		}
	}
}

func TestAllPagesTogetherHaveASizeLimit(t *testing.T) {
	page := 0
	api := spying(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "http") || strings.Contains(r.URL.Path, "entrypoints") {
			page++
			w.Header().Set("X-Next-Page", fmt.Sprint(page+1))
		}
		w.Write([]byte(numbered(0, 100)))
	})
	a := within(t, t.TempDir(), "TRAEFIK_API_URL="+api.URL)
	a.traefik.(*traefik).maxBody = 4096
	for _, path := range []string{"/api/traefik/entrypoints", "/api/traefik/routers", "/api/traefik/services", "/api/traefik/middlewares"} {
		page = 0
		if got := a.object(t, path, 502); !strings.Contains(fmt.Sprint(got["error"]), "too large") || page > 4 {
			t.Errorf("%s: %v after %d pages", path, got, page)
		}
	}
}

func TestTraefikIsNotWaitedForLongerThanTheLimit(t *testing.T) {
	for _, silent := range []bool{true, false} {
		api := spying(t, func(w http.ResponseWriter, r *http.Request) {
			for !silent {
				w.Write([]byte(" "))
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
					return
				case <-time.After(50 * time.Millisecond):
				}
			}
			<-r.Context().Done()
		})
		a := within(t, t.TempDir(), "TRAEFIK_API_URL="+api.URL)
		a.traefik.(*traefik).limit = time.Second
		for _, path := range []string{"/api/traefik/overview", "/api/traefik/routers"} {
			start := time.Now()
			got := a.object(t, path, 502)
			if took := time.Since(start); took < 900*time.Millisecond || took > 5*time.Second || !strings.Contains(fmt.Sprint(got["error"]), "timed out") {
				t.Errorf("silent %v %s: %s %v", silent, path, took, got)
			}
		}
	}
}

func paged(total int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		size, page := 100, 1
		fmt.Sscan(r.URL.Query().Get("per_page"), &size)
		fmt.Sscan(r.URL.Query().Get("page"), &page)
		from := (page - 1) * size
		next := 1
		if from+size < total {
			next = page + 1
		}
		w.Header().Set("X-Next-Page", fmt.Sprint(next))
		w.Write([]byte(numbered(min(from, total), min(from+size, total))))
	}
}

func TestEveryPageIsRead(t *testing.T) {
	api := spying(t, paged(2300))
	a := within(t, t.TempDir(), "TRAEFIK_API_URL="+api.URL)
	check := func(what string, v any) {
		rows, _ := v.([]any)
		if len(rows) != 2300 || rows[2299].(map[string]any)["name"] != "r2299" {
			t.Errorf("%s: %d rows", what, len(rows))
		}
	}
	var points []any
	json.Unmarshal(a.ask("GET", "/api/traefik/entrypoints", "", mainKey).Body.Bytes(), &points)
	check("entry points", points)
	for path, protos := range map[string][]string{"routers": {"http", "tcp", "udp"}, "services": {"http", "tcp", "udp"}, "middlewares": {"http", "tcp"}} {
		got := a.object(t, "/api/traefik/"+path, 200)
		for _, proto := range protos {
			check(path+" "+proto, got[proto])
		}
		if got["complete"] != true || len(got) != len(protos)+1 {
			t.Errorf("%s: complete %v, %d fields", path, got["complete"], len(got))
		}
	}
}

func TestAListWithoutAnEndIsCutAndNotComplete(t *testing.T) {
	endless := ""
	api := spying(t, func(w http.ResponseWriter, r *http.Request) {
		page := 1
		fmt.Sscan(r.URL.Query().Get("page"), &page)
		if strings.HasPrefix(r.URL.Path, "/api/"+endless) {
			w.Header().Set("X-Next-Page", fmt.Sprint(page+1))
		}
		w.Write([]byte(numbered(page, page+1)))
	})
	a := within(t, t.TempDir(), "TRAEFIK_API_URL="+api.URL)
	for _, endless = range []string{"http", "tcp"} {
		for _, kind := range []string{"routers", "services", "middlewares"} {
			got := a.object(t, "/api/traefik/"+kind, 200)
			if rows, _ := got[endless].([]any); len(rows) != 50 || got["complete"] != false {
				t.Errorf("%s %s: %d rows, complete %v", endless, kind, len(rows), got["complete"])
			}
		}
	}
	api.take()
	endless = "entrypoints"
	a.ask("GET", "/api/traefik/entrypoints", "", mainKey)
	if n := len(api.take()); n != 50 {
		t.Errorf("%d pages of entry points", n)
	}
}

func TestTheProtocolsAreAskedAtTheSameTime(t *testing.T) {
	for _, kind := range []string{"routers", "services"} {
		var all sync.WaitGroup
		all.Add(3)
		api := spying(t, func(w http.ResponseWriter, r *http.Request) {
			all.Done()
			met := make(chan struct{})
			go func() { all.Wait(); close(met) }()
			select {
			case <-met:
				w.Write([]byte(`[{"name":"` + r.URL.Path + `"}]`))
			case <-time.After(5 * time.Second):
				w.WriteHeader(500)
			}
		})
		a := within(t, t.TempDir(), "TRAEFIK_API_URL="+api.URL)
		got := a.object(t, "/api/traefik/"+kind, 200)
		for _, proto := range []string{"http", "tcp", "udp"} {
			if want := "[map[name:/api/" + proto + "/" + kind + "]]"; fmt.Sprint(got[proto]) != want {
				t.Errorf("%s: %v, want %s", proto, got[proto], want)
			}
		}
	}
}

func TestTheProtocolOfARouterIsReadInAnyCase(t *testing.T) {
	api := spying(t, says("{}"))
	a := within(t, t.TempDir(), "TRAEFIK_API_URL="+api.URL)
	for from, to := range map[string]string{"TCP": "tcp", "Udp": "udp", "HTTP": "http", "other": "http"} {
		a.object(t, "/api/traefik/router/"+from+"/x@file", 200)
		if asked := api.take(); len(asked) != 1 || asked[0].URL.Path != "/api/"+to+"/routers/x@file" {
			t.Errorf("%s: %d requests, %v", from, len(asked), asked[0].URL)
		}
	}
}
