package agentrole

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/version"
)

var lapiCalls = [][3]string{
	{"GET", "/api/crowdsec/decisions", ""}, {"GET", "/api/crowdsec/decisions/search", ""}, {"GET", "/api/crowdsec/alerts", ""},
	{"GET", "/api/crowdsec/summary", ""}, {"POST", "/api/crowdsec/decisions", `{"value":"203.0.113.5"}`}, {"DELETE", "/api/crowdsec/decisions/5", ""},
}

var lapiSecrets = []string{"made-up-bouncer-key", "made-up-password", "made-up-token"}

func goodLAPI(w http.ResponseWriter, r *http.Request) {
	switch r.Method + " " + r.URL.Path {
	case "POST /v1/watchers/login":
		fmt.Fprint(w, `{"token":"made-up-token","expire":"2099-01-01T00:00:00Z"}`)
	case "GET /v1/decisions/stream":
		fmt.Fprint(w, `{"new":[{"id":1,"value":"192.0.2.1","scope":"Ip","type":"ban","origin":"cscli"}],"deleted":null}`)
	default:
		fmt.Fprint(w, `[]`)
	}
}

func machineAt(url string, more ...string) []string {
	return append([]string{"TMA_RATE_LIMIT=0", "CROWDSEC_LAPI_URL=" + url, "CROWDSEC_API_KEY=made-up-bouncer-key", "CROWDSEC_MACHINE_ID=tm", "CROWDSEC_MACHINE_PASSWORD=made-up-password"}, more...)
}

func (a *inside) clock(now func() time.Time) { a.crowdsec.(*crowdsec).client.Now = now }

func TestLAPISecretsGoOnlyToTheConfiguredAddress(t *testing.T) {
	other := spying(t, goodLAPI)
	status, login := 0, false
	api := spying(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/watchers/login" && login {
			goodLAPI(w, r)
			return
		}
		w.Header().Set("Location", other.URL+r.URL.Path)
		w.WriteHeader(status)
	})
	for _, login = range []bool{true, false} {
		for _, status = range []int{301, 302, 303, 307, 308} {
			a := within(t, t.TempDir(), machineAt(api.URL, "TMA_DEBUG=true")...)
			for _, c := range lapiCalls {
				w := a.ask(c[0], c[1], c[2], mainKey)
				if (w.Code != 502 && !strings.HasSuffix(c[1], "summary")) || !strings.Contains(w.Body.String(), "redirect not followed") || strings.Contains(w.Body.String(), other.URL) {
					t.Errorf("%d %v: %d %s", status, c, w.Code, w.Body)
				}
				for _, s := range lapiSecrets {
					if strings.Contains(w.Body.String()+fmt.Sprint(w.Header())+a.out.String(), s) {
						t.Errorf("%d %v shows %s", status, c, s)
					}
				}
			}
		}
	}
	if n := len(other.take()); n != 0 {
		t.Errorf("%d requests followed a redirect", n)
	}
	if len(api.take()) == 0 {
		t.Error("nothing was asked")
	}
}

func TestLAPIRequestsNameTheAgent(t *testing.T) {
	api := spying(t, goodLAPI)
	a := within(t, t.TempDir(), machineAt(api.URL)...)
	for _, c := range lapiCalls {
		if w := a.ask(c[0], c[1], c[2], mainKey); w.Code != 200 {
			t.Errorf("%v: %d %s", c, w.Code, w.Body)
		}
	}
	seen := api.take()
	if len(seen) < 6 {
		t.Fatalf("%d requests", len(seen))
	}
	for _, r := range seen {
		if r.UserAgent() != version.AgentUserAgent() {
			t.Errorf("%s %s: %s", r.Method, r.URL, r.UserAgent())
		}
	}
}

func keyPair(t *testing.T, dir string) (cert, key string, pair tls.Certificate) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "made up"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := x509.MarshalECPrivateKey(k)
	certPEM, keyPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: b})
	cert, key = filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	os.WriteFile(cert, certPEM, 0o600)
	os.WriteFile(key, keyPEM, 0o600)
	if pair, err = tls.X509KeyPair(certPEM, keyPEM); err != nil {
		t.Fatal(err)
	}
	return cert, key, pair
}

func TestLAPIUsesTheProxyLikeV1(t *testing.T) {
	cert, key, _ := keyPair(t, t.TempDir())
	proxy, process := spying(t, goodLAPI), spying(t, goodLAPI)
	t.Setenv("HTTP_PROXY", process.URL)
	t.Setenv("http_proxy", process.URL)
	for _, c := range []struct {
		name string
		env  []string
		via  bool
	}{
		{"HTTP_PROXY", []string{"HTTP_PROXY=" + proxy.URL}, true},
		{"http_proxy", []string{"http_proxy=" + proxy.URL}, true},
		{"NO_PROXY", []string{"HTTP_PROXY=" + proxy.URL, "NO_PROXY=lapi.invalid"}, false},
		{"no proxy", nil, false},
		{"client certificate", []string{"HTTP_PROXY=" + proxy.URL, "CROWDSEC_CLIENT_CERT=" + cert, "CROWDSEC_CLIENT_KEY=" + key}, false},
		{"CA", []string{"http_proxy=" + proxy.URL, "CROWDSEC_CA_CERT=" + cert}, false},
		{"unusable client certificate", []string{"HTTP_PROXY=" + proxy.URL, "CROWDSEC_CLIENT_CERT=/none", "CROWDSEC_CLIENT_KEY=" + key}, true},
	} {
		a := within(t, t.TempDir(), append([]string{"CROWDSEC_LAPI_URL=http://lapi.invalid:8080", "CROWDSEC_API_KEY=made-up-bouncer-key"}, c.env...)...)
		w := a.ask("GET", "/api/crowdsec/decisions", "", mainKey)
		if asked := len(proxy.take()); (asked == 1) != c.via || (w.Code == 200) != c.via {
			t.Errorf("%s: %d requests through the proxy, %d %s", c.name, asked, w.Code, w.Body)
		}
	}
	if n := len(process.take()); n != 0 {
		t.Errorf("%d requests used the proxy of the process", n)
	}
}

func TestAnUnusableClientCertificateLeavesTheBouncerKey(t *testing.T) {
	cert, key, pair := keyPair(t, t.TempDir())
	srv := httptest.NewUnstartedServer(http.HandlerFunc(goodLAPI))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{pair}}
	srv.StartTLS()
	defer srv.Close()
	a := within(t, t.TempDir(), "CROWDSEC_LAPI_URL="+srv.URL, "CROWDSEC_API_KEY=made-up-bouncer-key", "CROWDSEC_CA_CERT="+cert, "CROWDSEC_CLIENT_CERT="+key, "CROWDSEC_CLIENT_KEY="+key)
	if w := a.ask("GET", "/api/crowdsec/decisions", "", mainKey); w.Code != 200 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if log := a.out.String(); strings.Count(log, "client certificate unusable") != 1 || strings.Contains(log, "PRIVATE") {
		t.Errorf("log: %s", log)
	}
}

func TestLAPIReadTimeout(t *testing.T) {
	api := spying(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(1300 * time.Millisecond)
		goodLAPI(w, r)
	})
	for value, want := range map[string]int{"1": 502, "3": 200, "120": 200, "999": 200, "": 200} {
		t.Run(value, func(t *testing.T) {
			t.Parallel()
			a := within(t, t.TempDir(), "CROWDSEC_LAPI_URL="+api.URL, "CROWDSEC_API_KEY=x", "CROWDSEC_READ_TIMEOUT="+value)
			if w := a.ask("GET", "/api/crowdsec/decisions", "", mainKey); w.Code != want {
				t.Errorf("%d %s", w.Code, w.Body)
			}
		})
	}
	a := within(t, t.TempDir(), "CROWDSEC_READ_TIMEOUT=120")
	if got := a.crowdsec.(*crowdsec).config; got.Read != 120*time.Second || got.Connect != 10*time.Second {
		t.Errorf("read %s, connect %s", got.Read, got.Connect)
	}
}

func TestOnlyAPositiveWholeNumberReachesLAPI(t *testing.T) {
	api := spying(t, goodLAPI)
	a := within(t, t.TempDir(), machineAt(api.URL)...)
	for _, id := range []string{"0", "007", "-1", "+1", "1.0", "1e3", "0x1", "%201", "1%0A", "1%00", "..%2F..%2Fv1%2Falerts", "%2e%2e", "1%3Fscope=Ip", "1%23", "1%2F2", "1;2", "%EF%BC%91", "12345678901234567890", "*"} {
		if w := a.ask("DELETE", "/api/crowdsec/decisions/"+id, "", mainKey); w.Code != 400 && w.Code != 404 || (w.Code == 400 && codeOf(w) != "invalid_decision_id") {
			t.Errorf("%s: %d %s", id, w.Code, w.Body)
		}
	}
	if n := len(api.take()); n != 0 {
		t.Fatalf("%d requests reached LAPI", n)
	}
	if w := a.ask("DELETE", "/api/crowdsec/decisions/1234567890123456789", "", mainKey); w.Code != 200 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if seen := api.take(); len(seen) != 2 || seen[1].URL.Path != "/v1/decisions/1234567890123456789" {
		t.Errorf("%d requests", len(seen))
	}
}

func TestAWriteLAPIDidNotConfirmIsNoSuccess(t *testing.T) {
	text := ""
	api := spying(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, text) })
	a := within(t, t.TempDir(), "TMA_RATE_LIMIT=0", "CROWDSEC_LAPI_URL="+api.URL, "CROWDSEC_API_KEY=x")
	for body, want := range map[string]int{"<html>sign in</html>": 502, `{"cut":`: 502, "": 200, `["1"]`: 200} {
		text = body
		for _, c := range lapiCalls[4:] {
			if w := a.ask(c[0], c[1], c[2], mainKey); w.Code != want || (want == 502 && codeOf(w) != "crowdsec_unavailable") {
				t.Errorf("%q %v: %d %s", body, c, w.Code, w.Body)
			}
		}
	}
}

func TestOldDecisionsSayHowOldTheyAre(t *testing.T) {
	down := atomic.Bool{}
	api := spying(t, func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			w.WriteHeader(500)
			fmt.Fprint(w, "broken\r\nX-Evil: 1 \u00fc\x07"+strings.Repeat("x", 5000))
			return
		}
		if r.URL.Path == "/v1/decisions/stream" && r.URL.RawQuery == "" {
			fmt.Fprint(w, `{"new":null,"deleted":null}`)
			return
		}
		goodLAPI(w, r)
	})
	a := within(t, t.TempDir(), "TMA_RATE_LIMIT=0", "CROWDSEC_LAPI_URL="+api.URL, "CROWDSEC_API_KEY=x")
	start := time.Now()
	at := start
	a.clock(func() time.Time { return at })
	stale := func() string {
		t.Helper()
		w := a.ask("GET", "/api/crowdsec/decisions", "", mainKey)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "192.0.2.1") {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return w.Header().Get("X-CS-Stale")
	}
	stale()
	at = start.Add(4 * time.Minute)
	stale()
	down.Store(true)
	at = start.Add(18 * time.Minute)
	if got := stale(); got != "" {
		t.Errorf("after 14 minutes: %q", got)
	}
	at = start.Add(19*time.Minute + time.Second)
	got := stale()
	if !strings.HasPrefix(got, "CrowdSec has not answered for 901s, so") || !strings.Contains(got, "LAPI 500: broken") || len(got) > 1000 || strings.ContainsAny(got, "\r\n\x07\u00fc") {
		t.Errorf("%d %q", len(got), got)
	}
	var sum struct{ Decisions struct{ Stale string } }
	json.Unmarshal(a.ask("GET", "/api/crowdsec/summary", "", mainKey).Body.Bytes(), &sum)
	if !strings.Contains(sum.Decisions.Stale, "for 901s") || len(sum.Decisions.Stale) > 2200 {
		t.Errorf("summary: %d %.200q", len(sum.Decisions.Stale), sum.Decisions.Stale)
	}
	at = start.Add(30 * time.Hour)
	down.Store(false)
	if got := stale(); got != "" {
		t.Errorf("after an answer: %q", got)
	}
}

func TestDecisionsAreReadInFullEveryHourAndAfterALostAnswer(t *testing.T) {
	lost := atomic.Bool{}
	api := spying(t, func(w http.ResponseWriter, r *http.Request) {
		if lost.Load() {
			panic(http.ErrAbortHandler)
		}
		fmt.Fprint(w, `{"new":null,"deleted":null}`)
	})
	a := within(t, t.TempDir(), "TMA_RATE_LIMIT=0", "CROWDSEC_LAPI_URL="+api.URL, "CROWDSEC_API_KEY=x")
	at := time.Now()
	a.clock(func() time.Time { return at })
	full := func() bool {
		t.Helper()
		a.ask("GET", "/api/crowdsec/decisions", "", mainKey)
		seen := api.take()
		if len(seen) != 1 {
			t.Fatalf("%d requests", len(seen))
		}
		return seen[0].URL.RawQuery == "startup=true"
	}
	for i, want := range []bool{true, false, false} {
		if full() != want {
			t.Errorf("read %d", i)
		}
	}
	at = at.Add(59 * time.Minute)
	if full() {
		t.Error("full before the hour")
	}
	at = at.Add(2 * time.Minute)
	if !full() || full() {
		t.Error("one full read after an hour")
	}
	lost.Store(true)
	full()
	lost.Store(false)
	if !full() || full() {
		t.Error("one full read after a lost answer")
	}
}

func TestManyCallersOfCrowdSecAgree(t *testing.T) {
	n := atomic.Int64{}
	api := spying(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/decisions/stream" {
			goodLAPI(w, r)
			return
		}
		if r.URL.RawQuery == "startup=true" {
			n.Store(0)
		}
		id := n.Add(1)
		fmt.Fprintf(w, `{"new":[{"id":%d,"value":"v%d","origin":"cscli"}]}`, id, id)
	})
	a := within(t, t.TempDir(), machineAt(api.URL)...)
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				if w := a.ask("GET", lapiCalls[i%4][1], "", mainKey); w.Code != 200 {
					t.Errorf("%d %s", w.Code, w.Body)
				}
			}
		}()
	}
	wg.Wait()
	var rows []map[string]any
	json.Unmarshal(a.ask("GET", "/api/crowdsec/decisions", "", mainKey).Body.Bytes(), &rows)
	if int64(len(rows)) != n.Load() {
		t.Errorf("%d decisions kept, LAPI sent %d", len(rows), n.Load())
	}
}
