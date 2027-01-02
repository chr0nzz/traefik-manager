package agentsapi

import (
	"crypto/tls"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type linkAgent struct {
	mu      sync.Mutex
	srv     *httptest.Server
	curves  []tls.CurveID
	version string
	keys    []string
	calls   int
}

func (l *linkAgent) looks() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.calls
}

func (l *linkAgent) offers(version string, curves ...tls.CurveID) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.version, l.curves = version, curves
}

func (l *linkAgent) took() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := strings.Join(l.keys, " ")
	l.keys = nil
	return out
}

func newLinkAgent(t *testing.T) (*linkAgent, *rig) {
	l := &linkAgent{version: "2.0.0", curves: []tls.CurveID{tls.X25519MLKEM768}}
	l.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if r.URL.Path == "/health" {
			l.calls++
		}
		if key := r.Header.Get("X-Api-Key"); key != "" {
			l.keys = append(l.keys, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"ok":true,"version":%q,"Version":"3.8.3"}`, l.version)
	}))
	l.srv.TLS = &tls.Config{GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		l.mu.Lock()
		defer l.mu.Unlock()
		c := l.srv.TLS.Clone()
		c.GetConfigForClient, c.CurvePreferences = nil, l.curves
		return c, nil
	}}
	l.srv.StartTLS()
	t.Cleanup(l.srv.Close)
	bundle := filepath.Join(t.TempDir(), "ca.pem")
	os.WriteFile(bundle, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: l.srv.Certificate().Raw}), 0o600)
	r := newRig(t, l.srv.URL)
	r.api.Reach = reach.NewClient(func(name string) string { return map[string]string{"REQUESTS_CA_BUNDLE": bundle}[name] })
	return l, r
}

func (r *rig) link(t *testing.T) string {
	t.Helper()
	list, err := r.api.Agents.Load()
	if err != nil {
		t.Fatal(err)
	}
	return list[0].Text(agentstore.Link)
}

func (r *rig) asked(t *testing.T, path string) map[string]any {
	t.Helper()
	var out map[string]any
	w := r.do("GET", "/api/agents/"+path, "")
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body)
	}
	out["http"] = w.Code
	return out
}

func TestTheFirstLookDecides(t *testing.T) {
	for name, tc := range map[string]struct {
		version string
		curves  []tls.CurveID
		want    string
	}{
		"v2, post-quantum": {"2.0.0-beta.4", []tls.CurveID{tls.X25519MLKEM768}, agentstore.LinkStrong},
		"v2, classic":      {"2.0.0", []tls.CurveID{tls.X25519}, agentstore.LinkAny},
		"v1, post-quantum": {"1.17.4", []tls.CurveID{tls.X25519MLKEM768}, agentstore.LinkAny},
		"no version":       {"", []tls.CurveID{tls.X25519MLKEM768}, ""},
	} {
		l, r := newLinkAgent(t)
		l.offers(tc.version, tc.curves...)
		told := 0
		tell := func(string, *i18n.Spec) { told++ }
		r.api.judgeLinks(t.Context(), tell, nil)
		if got := r.link(t); got != tc.want || l.took() != "" || (told == 1) != (tc.want == agentstore.LinkStrong) {
			t.Errorf("%s: %q, told %d", name, got, told)
		}
		l.offers("2.0.0", tls.X25519MLKEM768)
		r.api.judgeLinks(t.Context(), tell, nil)
		if got := r.link(t); tc.want != "" && got != tc.want {
			t.Errorf("%s: decided twice: %q", name, got)
		}
	}
	_, r := newLinkAgent(t)
	r.do("PUT", "/api/agents/a1", `{"pq_link":"allow"}`)
	r.api.judgeLinks(t.Context(), nil, nil)
	if got := r.link(t); got != agentstore.LinkAny {
		t.Errorf("the choice of the user stays: %q", got)
	}
}

func TestALinkThatLostItGetsNoKey(t *testing.T) {
	l, r := newLinkAgent(t)
	if got := r.asked(t, "a1/health"); got["link"] != "pq" || got["pq_link"] != nil {
		t.Errorf("not decided yet: %v", got)
	}
	r.api.judgeLinks(t.Context(), nil, nil)
	if got := r.asked(t, "a1/health"); got["ok"] != true || got["pq_link"] != agentstore.LinkStrong || got["link"] != "pq" || got["curve"] != "X25519MLKEM768" || l.took() != "" {
		t.Errorf("%v", got)
	}
	if got := r.asked(t, "proxy/a1/traefik/version"); got["http"] != 200 || l.took() == "" {
		t.Errorf("a good link works: %v", got)
	}
	l.offers("2.0.0", tls.X25519)
	l.srv.CloseClientConnections()
	r.api.Reach.Getter.(*reach.HTTPGetter).Client.CloseIdleConnections()
	for _, path := range []string{"proxy/a1/traefik/version", "proxy/a1/configs", "a1/routes", "a1/cert-resolvers"} {
		got := r.asked(t, path)
		if seen := l.took(); seen != "" {
			t.Fatalf("%s: the key was sent to %s", path, seen)
		}
		if strings.HasPrefix(path, "proxy") && (got["http"] != 502 || got["reason"] != agentcfg.LinkRefused || !strings.Contains(fmt.Sprint(got["error"]), "does not send its key")) {
			t.Errorf("%s: %v", path, got)
		}
	}
	if w := r.do("POST", "/api/agents/proxy/a1/configs", `{"name":"a.yml","content":"http: {}"}`); w.Code != 502 || l.took() != "" {
		t.Errorf("a write: %d %s", w.Code, w.Body)
	}
	if got := r.asked(t, "a1/health"); got["ok"] != false || got["link"] != "classic" || got["reason"] != agentcfg.LinkRefused || got["version"] != "2.0.0" || l.took() != "" {
		t.Errorf("the health check still says why: %v", got)
	}
	if w := r.do("PUT", "/api/agents/a1", `{"pq_link":"allow"}`); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := r.asked(t, "proxy/a1/traefik/version"); got["http"] != 200 || l.took() == "" {
		t.Errorf("accepted by the user: %v", got)
	}
}

func TestTheSettingOfALink(t *testing.T) {
	_, r := newLinkAgent(t)
	for body, code := range map[string]int{`{"pq_link":"yes"}`: 400, `{"pq_link":""}`: 400, `{"pq_link":true}`: 400, `{"pq_link":"require"}`: 200} {
		if w := r.do("PUT", "/api/agents/a1", body); w.Code != code {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
	list, _ := r.api.Agents.Load()
	key := list[0].Text("api_key")
	if w := r.do("PUT", "/api/agents/a1", `{"name":"other"}`); w.Code != 200 || r.link(t) != agentstore.LinkStrong {
		t.Errorf("another field: %d %q", w.Code, r.link(t))
	}
	move := func(url, more string) int {
		return r.do("PUT", "/api/agents/a1", fmt.Sprintf(`{"url":%q,"current_api_key":%q%s}`, url, key, more)).Code
	}
	if code := move("http://10.0.0.9:8090", `,"pq_link":"require"`); code != 400 || r.link(t) != agentstore.LinkStrong {
		t.Errorf("http cannot be required: %d %q", code, r.link(t))
	}
	if code := move("http://10.0.0.9:8090", `,"pq_link":"allow"`); code != 200 || move("http://10.0.0.8:8090", "") != 200 || r.link(t) != "" {
		t.Errorf("a changed address is looked at again: %d %q", code, r.link(t))
	}
	r.api.judgeLinks(t.Context(), nil, nil)
	if r.link(t) != "" {
		t.Error("http is never judged")
	}
	if code := move("https://agent.invalid", ""); code != 200 || r.link(t) != "" {
		t.Errorf("%d", code)
	}
	if code := move("https://agent2.invalid", `,"pq_link":"require"`); code != 200 || move("https://agent3.invalid", "") != 200 || r.link(t) != agentstore.LinkStrong {
		t.Errorf("a new address that does not answer drops nothing: %q", r.link(t))
	}
	move("http://10.0.0.9:8090", `,"pq_link":"allow"`)
	move("https://agent.invalid", "")
	r.api.judgeLinks(t.Context(), nil, nil)
	if r.link(t) != "" {
		t.Error("an agent nobody reaches is asked again later")
	}
}

func TestManyAgentsAreLookedAtTogether(t *testing.T) {
	l, r := newLinkAgent(t)
	list, _ := r.api.Agents.Load()
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	for i := range 60 {
		url := l.srv.URL
		if i%20 == 0 {
			url = "https://" + silent.Addr().String()
		}
		list = append(list, agentstore.New(yamlrt.Map{{Key: "id", Value: fmt.Sprint("m", i)}, {Key: "name", Value: "many"}, {Key: "url", Value: url}, {Key: "api_key", Value: "k"}}))
	}
	if err := r.api.Agents.Save(list); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	r.api.judgeLinks(t.Context(), nil, nil)
	took := time.Since(start)
	done := 0
	list, _ = r.api.Agents.Load()
	for _, ag := range list {
		if ag.Text(agentstore.Link) == agentstore.LinkStrong {
			done++
		}
	}
	if done != 58 || took > 9*time.Second || l.took() != "" {
		t.Errorf("%d decided in %s", done, took)
	}
}

func TestANewAddressIsLookedAtBeforeTheKey(t *testing.T) {
	for name, tc := range map[string]struct {
		curve      tls.CurveID
		link, note string
	}{
		"post-quantum": {tls.X25519MLKEM768, agentstore.LinkStrong, "only sent over it"},
		"classic":      {tls.X25519, agentstore.LinkAny, "also accepts older encryption"},
	} {
		l, r := newLinkAgent(t)
		list, _ := r.api.Agents.Load()
		key, url := list[0].Text("api_key"), list[0].Text("url")
		r.do("PUT", "/api/agents/a1", `{"pq_link":"require"}`)
		if w := r.do("PUT", "/api/agents/a1", fmt.Sprintf(`{"url":"https://agent.invalid","current_api_key":%q}`, key)); w.Code != 200 || !strings.Contains(w.Body.String(), "did not answer") || r.link(t) != agentstore.LinkStrong {
			t.Errorf("%s: %d %s %q", name, w.Code, w.Body, r.link(t))
		}
		l.offers("2.0.0", tc.curve)
		if w := r.do("PUT", "/api/agents/a1", fmt.Sprintf(`{"url":%q,"current_api_key":"wrong"}`, url)); w.Code != 403 || l.looks() != 0 {
			t.Errorf("%s: nobody looks at an address without the key of the agent: %d, %d looks", name, w.Code, l.looks())
		}
		if tc.link == agentstore.LinkAny {
			stays := func(what, to string) {
				t.Helper()
				w := r.do("PUT", "/api/agents/a1", fmt.Sprintf(`{"url":%q,"current_api_key":%q}`, to, key))
				list, _ := r.api.Agents.Load()
				if w.Code != 409 || !strings.Contains(w.Body.String(), `"code":"weaker_link"`) || list[0].Text("url") != "https://agent.invalid" || r.link(t) != agentstore.LinkStrong || l.took() != "" {
					t.Errorf("%s asks first and changes nothing: %d %s, %s %q", what, w.Code, w.Body, list[0].Text("url"), r.link(t))
				}
			}
			stays("classic", url)
			stays("http", "http://10.0.0.9:8090")
			if w := r.do("PUT", "/api/agents/a1", fmt.Sprintf(`{"url":%q,"current_api_key":%q,"pq_link":"allow"}`, url, key)); w.Code != 200 || r.link(t) != agentstore.LinkAny || l.took() != "" {
				t.Errorf("accepted: %d %s %q", w.Code, w.Body, r.link(t))
			}
			if got := r.asked(t, "proxy/a1/traefik/version"); got["http"] != 200 || l.took() == "" {
				t.Errorf("%s: the first call afterwards: %v", name, got)
			}
			r.do("PUT", "/api/agents/a1", fmt.Sprintf(`{"url":"https://agent.invalid","current_api_key":%q}`, key))
			if w := r.do("PUT", "/api/agents/a1", fmt.Sprintf(`{"url":%q,"current_api_key":%q}`, url, key)); w.Code != 200 || !strings.Contains(w.Body.String(), tc.note) || r.link(t) != agentstore.LinkAny {
				t.Errorf("an agent that was not strict needs no question: %d %s", w.Code, w.Body)
			}
			continue
		}
		w := r.do("PUT", "/api/agents/a1", fmt.Sprintf(`{"url":%q,"current_api_key":%q}`, url, key))
		if w.Code != 200 || !strings.Contains(w.Body.String(), tc.note) || r.link(t) != tc.link || l.looks() != 1 || l.took() != "" {
			t.Errorf("%s: %d %s, %q, %d looks", name, w.Code, w.Body, r.link(t), l.looks())
		}
		if got := r.asked(t, "proxy/a1/traefik/version"); got["http"] != 200 || l.took() == "" {
			t.Errorf("%s: the first call afterwards: %v", name, got)
		}
	}
}

func TestAnOlderAgentThatIsPostQuantumOnlyMovesWithoutAQuestion(t *testing.T) {
	l, r := newLinkAgent(t)
	list, _ := r.api.Agents.Load()
	key, url := list[0].Text("api_key"), list[0].Text("url")
	move := func(to string) (int, string) {
		w := r.do("PUT", "/api/agents/a1", fmt.Sprintf(`{"url":%q,"current_api_key":%q}`, to, key))
		return w.Code, w.Body.String()
	}
	r.do("PUT", "/api/agents/a1", `{"pq_link":"require"}`)
	move("https://agent.invalid")
	l.offers("1.17.4", tls.X25519)
	if code, body := move(url); code != 409 || !strings.Contains(body, "weaker_link") {
		t.Errorf("a classic address still asks: %d %s", code, body)
	}
	l.offers("1.17.4", tls.X25519MLKEM768)
	if code, body := move(url); code != 200 || r.link(t) != agentstore.LinkStrong || l.took() != "" {
		t.Errorf("%d %s %q", code, body, r.link(t))
	}
}
