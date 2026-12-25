package crowdsec

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/reach"
)

type AgentRules struct{ UserAgent string }

func (q *Query) Ask(method, path string, body []byte, machine bool) (*reach.Response, error) {
	return q.ask(method, path, body, machine, MaxBody)
}

func (q *Query) ask(method, path string, body []byte, machine bool, most int64) (*reach.Response, error) {
	machine = machine && q.HasMachine()
	for again := false; ; again = true {
		header, value := map[string]string{}, ""
		if machine {
			var refused *loginProblem
			if value, refused = q.signIn(); value == "" {
				return nil, refused.unavailable()
			}
			header = bearer(value)
		} else if q.Key != "" {
			header["X-Api-Key"] = q.Key
		}
		resp, err := q.send(method, path, header, body, most)
		if err != nil {
			return nil, &Unavailable{Detail: q.agentFailure(err), spent: !neverSent(err)}
		}
		if redirected(resp) {
			return nil, &Unavailable{Detail: redirectText}
		}
		if resp.Status != http.StatusUnauthorized || !machine || again {
			return resp, nil
		}
		q.info.Print("CrowdSec refused the machine token, logging in again")
		q.dropToken(value)
	}
}

const redirectText = "redirect not followed"

func redirected(r *reach.Response) bool {
	switch r.Status {
	case 301, 302, 303, 307, 308:
		return r.Location != ""
	}
	return false
}

func (p *loginProblem) unavailable() *Unavailable {
	switch {
	case p.resp == nil:
		return &Unavailable{Detail: p.short}
	case redirected(p.resp):
		return &Unavailable{Detail: redirectText}
	}
	return &Unavailable{Detail: fmt.Sprintf("CrowdSec login failed (HTTP %d)", p.resp.Status)}
}

func ErrorText(r *reach.Response) string {
	return strings.TrimSpace(clip(strings.ToValidUTF8(string(r.Body), "\ufffd"), maxErrorText))
}

func (q *Query) agentRead(path string, machine bool, most int64) (*reach.Response, error) {
	resp, err := q.ask("GET", path, nil, machine, most)
	if err != nil {
		return nil, err
	}
	if resp.Status != http.StatusOK {
		return nil, &Unavailable{Detail: fmt.Sprintf("LAPI %d: %s", resp.Status, ErrorText(resp)), Status: resp.Status, http: resp.Status, spent: resp.Status >= 500}
	}
	return resp, nil
}

func (q *Query) agentFailure(err error) string {
	reason := q.failure(err)
	if spec, ok := reason.(*i18n.Spec); ok {
		return i18n.Render(spec, i18n.Null)
	}
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		err = wrapped.Err
	}
	return clip(err.Error(), maxErrorText)
}

type streamShape struct {
	New     []json.RawMessage `json:"new"`
	Deleted []json.RawMessage `json:"deleted"`
}

func understood(resp *reach.Response, shape any) (any, error) {
	if err := json.Unmarshal(resp.Body, shape); err != nil {
		return nil, notUnderstood(err.Error())
	}
	v, err := decode(resp)
	if err != nil {
		return nil, notUnderstood("it cannot be read")
	}
	return v, nil
}

func notUnderstood(why string) error {
	return &Unavailable{Detail: "the answer is not the expected JSON (" + why + ")"}
}

func CheckWritten(resp *reach.Response) error {
	if len(resp.Body) == 0 {
		return nil
	}
	_, err := understood(resp, &json.RawMessage{})
	return err
}

func agentRows(resp *reach.Response) ([]any, error) {
	v, err := understood(resp, &[]json.RawMessage{})
	rows, _ := v.([]any)
	return rows, err
}

func (q *Query) agentAlerts(path string) ([]any, error) {
	resp, err := q.agentRead(path, true, MaxBody)
	if err != nil {
		return nil, err
	}
	return agentRows(resp)
}

func (q *Query) agentLogin() []byte {
	who := map[string]any{"scenarios": []string{}}
	if q.MachineID != "" && q.Password != "" {
		who["machine_id"], who["password"] = q.MachineID, q.Password
	}
	b, _ := json.Marshal(who)
	return b
}
