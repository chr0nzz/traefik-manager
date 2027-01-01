package agentcfg

import (
	"net/http"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/reach"
)

const (
	CodeUnreachable = "agent_unreachable"
	LinkRefused     = "not_post_quantum"
)

var LinkText = &i18n.Spec{ID: "The address of this agent no longer offers post-quantum encryption, so Traefik Manager does not send its key"}

var NotUsable = &i18n.Spec{ID: "the answer is not the expected JSON"}

func Failure(ag *Agent, resp *reach.Response, err error) any {
	if err != nil {
		if reach.IsNotStrong(err) {
			return LinkText
		}
		if spec := reach.FailureReason(err, ag.URL); spec != nil {
			return spec
		}
		return reach.FailureText(err, ag.URL, i18n.Null)
	}
	if resp.Status >= 300 && resp.Status < 400 {
		return RedirectSpec(resp.Status)
	}
	return &i18n.Spec{ID: "HTTP %(status)s", Params: []i18n.Param{{Key: "status", Value: int64(resp.Status)}}}
}

func Unreachable(c *gate.Call, why any) gate.Reply {
	spec := &i18n.Spec{ID: "Cannot reach agent (%(reason)s)", Params: []i18n.Param{{Key: "reason", Value: why}}}
	body := map[string]any{"ok": false, "code": CodeUnreachable}
	if own, ok := why.(*i18n.Spec); ok && (own.ID == redirectText || own == LinkText) {
		if spec = own; own == LinkText {
			body["reason"] = LinkRefused
		}
	}
	text := i18n.Render(spec, c.T())
	body["error"], body["message"] = text, text
	return gate.JSONReply(http.StatusBadGateway, body)
}
