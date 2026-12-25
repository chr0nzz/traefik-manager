package routesapi

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gate"
)

func everyEdit(h *entityGate) map[string]func() *httptest.ResponseRecorder {
	return map[string]func() *httptest.ResponseRecorder{
		"route save": func() *httptest.ResponseRecorder {
			return h.form("/save", "serviceName", "fresh", "targetIp", "10.0.0.1", "targetPort", "80")
		},
		"route off": func() *httptest.ResponseRecorder {
			return h.do("POST", "/api/routes/plain/toggle", `{"enable": false}`, nil)
		},
		"route delete": func() *httptest.ResponseRecorder { return h.form("/delete/plain") },
		"raw save": func() *httptest.ResponseRecorder {
			return h.do("POST", "/api/routes/plain/raw", `{"content": "http:\n  routers:\n    plain: {rule: a, service: b}\n"}`, nil)
		},
		"middleware save": func() *httptest.ResponseRecorder {
			return h.form("/save-middleware", "middlewareName", "fresh", "middlewareContent", "compress: {}")
		},
		"middleware delete": func() *httptest.ResponseRecorder { return h.form("/delete-middleware/gzip", "force", "true") },
		"service save": func() *httptest.ResponseRecorder {
			return h.call("POST", "/api/services", svc("fresh", "", "loadBalancer", "http://x"))
		},
		"service delete": func() *httptest.ResponseRecorder { return h.do("DELETE", "/api/services/api?force=1", "", nil) },
		"service ownership": func() *httptest.ResponseRecorder {
			return h.do("POST", "/api/services/api/ownership", `{"adopt": true}`, nil)
		},
		"tls save":   func() *httptest.ResponseRecorder { return h.saveTLS(map[string]any{"name": "fresh"}) },
		"tls delete": func() *httptest.ResponseRecorder { return h.do("DELETE", "/api/tls-options/strict", "", nil) },
		"self route": func() *httptest.ResponseRecorder { return h.do("POST", "/api/settings/self-route", selfBody, nil) },
	}
}

func TestEveryEditIsBusyWithoutALockOrSlot(t *testing.T) {
	old := editSlotWait
	editSlotWait = 60 * time.Millisecond
	defer func() { editSlotWait = old }()
	for _, held := range []string{"lock", "slots"} {
		h := newEntityGate(t, mwFileA, mwFileB, "")
		before := h.files()
		settings, _ := readSettings(h.settings)
		var free []func()
		if held == "lock" {
			unlock, ok := fileio.StrictEditLock(h.settings, "config:local")
			if !ok {
				t.Fatal("lock")
			}
			free = append(free, unlock)
		} else {
			for range cap(localEditSlots) {
				release, ok := acquireSlot(t.Context(), localEditSlots)
				if !ok {
					t.Fatal("slot")
				}
				free = append(free, release)
			}
		}
		for name, edit := range everyEdit(h) {
			if w := edit(); w.Code != 503 || !strings.Contains(w.Body.String(), "Try again") || !strings.Contains(w.Body.String(), `"code":"edit_busy"`) {
				t.Errorf("%s with %s held: %d %s", name, held, w.Code, w.Body)
			}
		}
		if now, _ := readSettings(h.settings); h.files() != before || string(now) != string(settings) {
			t.Errorf("%s held: something was written", held)
		}
		for _, f := range free {
			f()
		}
		lockFree(t, h.helpGate)
		if w := everyEdit(h)["route save"](); w.Code != 200 {
			t.Errorf("after %s: %d %s", held, w.Code, w.Body)
		}
		lockFree(t, h.helpGate)
	}
}

type betweenSteps struct {
	gate.Handler
	run func()
}

func (h betweenSteps) Decide(c *gate.Call) bool {
	ok := h.Handler.(gate.Decider).Decide(c)
	h.run()
	return ok
}

func TestAHostFileChangedBetweenReadAndWrite(t *testing.T) {
	for _, src := range []string{commentedHost, strings.ReplaceAll(commentedHost, " # c", "")} {
		for endpoint, edit := range map[string]func(h *helpGate) *httptest.ResponseRecorder{
			"api_toggle_route": func(h *helpGate) *httptest.ResponseRecorder {
				return h.do("POST", "/api/routes/base/toggle", `{"enable": false}`, nil)
			},
			"delete_entry": func(h *helpGate) *httptest.ResponseRecorder { return h.doForm("/delete/base", "") },
			"save_entry": func(h *helpGate) *httptest.ResponseRecorder {
				return h.doForm("/save", "serviceName=base&targetIp=h&targetPort=1&isEdit=true&originalId=base&insecureSkipVerify=true")
			},
			"save_middleware": func(h *helpGate) *httptest.ResponseRecorder {
				return h.doForm("/save-middleware", "middlewareName=m&middlewareContent=compress:%20{}")
			},
		} {
			h := newWrappedGate(t, "", nil, func(h *helpGate, m map[string]gate.Handler) {
				m[endpoint] = betweenSteps{m[endpoint], func() { os.WriteFile(h.cfg, []byte(src+"# by hand\n"), 0o644) }}
			})
			os.WriteFile(h.cfg, []byte(src), 0o644)
			settings, _ := readSettings(h.settings)
			w := edit(h)
			now, _ := os.ReadFile(h.cfg)
			after, _ := readSettings(h.settings)
			if w.Code != 409 || !strings.Contains(w.Body.String(), "changed on disk") || string(now) != src+"# by hand\n" || string(after) != string(settings) {
				t.Errorf("%s: %d %s\n%s", endpoint, w.Code, w.Body, now)
			}
			lockFree(t, h)
		}
	}
}

const commentedHost = "http:\n  routers:\n    base: # c\n      rule: Host(`b`)\n      service: s\n  services:\n    s: {loadBalancer: {servers: [url: 'http://s']}}\n"

func TestARefusedEditFreesTheLockAndTheSlot(t *testing.T) {
	h := newEntityGate(t, commentedHost, mwFileB, "")
	for name, edit := range map[string]func() *httptest.ResponseRecorder{
		"unknown route": func() *httptest.ResponseRecorder {
			return h.do("POST", "/api/routes/nope/toggle", `{"enable": false}`, nil)
		},
		"taken name": func() *httptest.ResponseRecorder {
			return h.form("/save", "serviceName", "base", "targetIp", "h", "targetPort", "1")
		},
		"no body": func() *httptest.ResponseRecorder { return h.form("/save-middleware", "middlewareName", "x") },
		"left to v1": func() *httptest.ResponseRecorder {
			return h.doForm("/save", "serviceName=x&protocol=h%C3%A9&targetIp=h")
		},
		"raw": func() *httptest.ResponseRecorder {
			return h.do("POST", "/api/routes/nope/raw", `{"content": "http: {}"}`, nil)
		},
	} {
		for range 3 {
			edit()
		}
		t.Run(name, func(t *testing.T) { lockFree(t, h.helpGate) })
	}
}
