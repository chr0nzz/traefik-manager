package routesapi

import "testing"

func TestNewEntriesDoNotReplaceAFileTheAgentCannotRead(t *testing.T) {
	f := newFileAgent(t, false, "dynamic.yml", mwFileA)
	f.unreadable = []any{map[string]any{"name": "locked.yml", "code": "file_unreadable", "error": "permission denied"}}
	h := &entityGate{helpGate: agentGate(t, map[string]string{"a1": f.srv.URL}), t: t}
	h.refuses("new middleware", agentMw(h.helpGate, "", "fresh", "compress: {}", "locked.yml"), 409, "locked.yml")
	h.refuses("new profile", h.saveTLS(map[string]any{"name": "fresh", "originalName": "", "sniStrict": true, "configFile": "locked.yml", "server": "a1"}), 409, "locked.yml")
	if len(f.posts) != 0 {
		t.Errorf("sent %v", f.posts)
	}
	if w := agentMw(h.helpGate, "", "fresh", "compress: {}", "dynamic.yml"); w.Code != 200 {
		t.Errorf("a readable file: %d %s", w.Code, w.Body)
	}
}
