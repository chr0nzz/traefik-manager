package routesapi

import (
	"encoding/json"

	"github.com/chr0nzz/traefik-manager/internal/gate"
)

func (a *API) AgentProblem(c *gate.Call, id string) *gate.Reply {
	st, missing := a.agentMissing(c, id)
	if !missing {
		return nil
	}
	var said struct{ Message string }
	json.Unmarshal(st.reply.Body, &said)
	r := gate.JSONReply(st.reply.Status, map[string]any{"ok": false, "error": said.Message, "message": said.Message})
	return &r
}
