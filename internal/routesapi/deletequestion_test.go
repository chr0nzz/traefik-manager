package routesapi

import (
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func (h *entityGate) question(name string, fields ...string) (*httptest.ResponseRecorder, map[string]any) {
	h.t.Helper()
	w := h.form("/delete-middleware/"+name, fields...)
	var body map[string]any
	json.Unmarshal(w.Body.Bytes(), &body)
	return w, body
}

func eachServer(t *testing.T, a, b string, run func(t *testing.T, h *entityGate, texts func() [2]string, fields ...string)) {
	t.Run("host", func(t *testing.T) {
		h := newEntityGate(t, a, b, "")
		run(t, h, h.files)
	})
	t.Run("agent", func(t *testing.T) {
		f := newFileAgent(t, false, "dynamic.yml", a, "b.yml", b)
		h := &entityGate{helpGate: agentGate(t, map[string]string{"a1": f.srv.URL}), t: t}
		run(t, h, func() [2]string { return [2]string{f.files["dynamic.yml"], f.files["b.yml"]} }, "agent_id", "a1")
	})
}

const (
	twinA = "http:\n  routers:\n    web: {rule: a, service: s, middlewares: [auth]}\n  middlewares:\n    auth: {basicAuth: {users: ['a:b']}}\n"
	twinB = "http:\n  routers:\n    far: {rule: b, service: s, middlewares: [stack]}\n  middlewares:\n    auth: {stripPrefix: {prefixes: [/x]}}\n    stack: {chain: {middlewares: [auth]}}\n"
)

func TestDeletingOneOfTwoDefinitionsSaysSo(t *testing.T) {
	eachServer(t, twinA, twinB, func(t *testing.T, h *entityGate, texts func() [2]string, fields ...string) {
		before := texts()
		w, body := h.question("auth", append([]string{"configFile", "dynamic.yml"}, fields...)...)
		if w.Code != 409 || body["needsConfirm"] != true || !reflect.DeepEqual(body["definedIn"], []any{"b.yml"}) ||
			!reflect.DeepEqual(body["keptBy"], []any{"far", "stack", "web"}) || !reflect.DeepEqual(body["inUseBy"], []any{}) ||
			!strings.HasPrefix(body["message"].(string), "auth is also defined in b.yml. These keep the name and then use the settings from there: far, stack, web.") {
			t.Errorf("%d %s", w.Code, w.Body)
		}
		if texts() != before {
			t.Error("the question changed a file")
		}
		w, _ = h.question("auth", append([]string{"configFile", "dynamic.yml", "force", "true"}, fields...)...)
		now := texts()
		if w.Code != 200 || now[1] != before[1] || strings.Contains(now[0], "basicAuth") || !strings.Contains(now[0], "middlewares: [auth]") {
			t.Errorf("confirmed: %d %s\n%s", w.Code, w.Body, now)
		}
	})
}

func TestASecondDefinitionNobodyUsesIsNoQuestion(t *testing.T) {
	eachServer(t, "http:\n  middlewares:\n    auth: {basicAuth: {users: ['a:b']}}\n", "http:\n  middlewares:\n    auth: {compress: {}}\n",
		func(t *testing.T, h *entityGate, texts func() [2]string, fields ...string) {
			if w, _ := h.question("auth", append([]string{"configFile", "dynamic.yml"}, fields...)...); w.Code != 200 {
				t.Errorf("%d %s", w.Code, w.Body)
			}
		})
}

func TestAChainWithAMiddlewareFromElsewhereWarns(t *testing.T) {
	for member, warns := range map[string]bool{"authelia@docker": true, "nowhere": true, "gzip": false} {
		a := "http:\n  routers:\n    web: {rule: a, service: s, middlewares: [stack]}\n    deep: {rule: b, service: s, middlewares: [outer]}\n  middlewares:\n" +
			"    stack: {chain: {middlewares: ['" + member + "']}}\n    gzip: {compress: {}}\n    outer: {chain: {middlewares: [stack]}}\n"
		eachServer(t, a, "http: {}\n", func(t *testing.T, h *entityGate, texts func() [2]string, fields ...string) {
			w, body := h.question("stack", fields...)
			text, _ := body["warning"].(string)
			if w.Code != 409 || strings.Contains(text, "not in the config files. If that one does the sign-in, these routes lose it: deep, web") != warns ||
				reflect.DeepEqual(body["mayOpen"], []any{"deep", "web"}) != warns || body["opens"] != nil {
				t.Errorf("%s: %d %s", member, w.Code, w.Body)
			}
		})
	}
}
