package crowdsec

import (
	"context"
	"errors"
	"io"
	"log"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/jsonin"
	"github.com/chr0nzz/traefik-manager/internal/pyjson"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/secreturl"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	MaxBody       = 64 << 20
	maxErrorText  = 2000
	tokenEarly    = 2 * time.Minute
	tokenFallback = 58 * time.Minute
)

type Unavailable struct {
	Spec   *i18n.Spec
	Status int
	Detail string
	http   int
	spent  bool
	odd    bool
}

func (e *Unavailable) Error() string {
	if e.Spec == nil {
		return e.Detail
	}
	return i18n.Render(e.Spec, i18n.Null)
}

type Client struct {
	Reach *reach.Client
	Store Store
	Now   func() time.Time
	Agent *AgentRules

	mu       sync.Mutex
	last     *identity
	token    token
	noStream bool
	kept     *Doc
	keptAt   string
	needFull string
}

type token struct {
	login  identity
	value  string
	expiry time.Time
}

type Query struct {
	*Client
	Config
	ctx  context.Context
	info *log.Logger
	warn *log.Logger
}

func orDiscard(l *log.Logger) *log.Logger {
	if l == nil {
		return log.New(io.Discard, "", 0)
	}
	return l
}

func (c *Client) Query(ctx context.Context, cfg Config, info, warn *log.Logger) *Query {
	q := &Query{Client: c, Config: cfg, ctx: context.WithoutCancel(ctx), info: orDiscard(info), warn: orDiscard(warn)}
	id := cfg.identity()
	c.mu.Lock()
	moved := c.last != nil && *c.last != id
	c.last = &id
	c.mu.Unlock()
	if moved {
		q.ResetDecisions()
		q.ResetAlerts()
	}
	return q
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (q *Query) send(method, path string, header map[string]string, body []byte, most int64) (*reach.Response, error) {
	h := map[string]string{"Accept": "application/json"}
	for k, v := range header {
		h[k] = v
	}
	if body != nil {
		h["Content-Type"] = "application/json"
	}
	if q.Agent != nil {
		h["User-Agent"] = q.Agent.UserAgent
	}
	return q.Reach.Send(q.ctx, &reach.Request{Method: method, URL: q.base() + path, Header: h, Body: body, Open: true,
		Connect: q.Connect, Timeout: q.Read, Files: q.files(), MaxBody: most})
}

func (q *Query) failure(err error) any {
	if !reach.IsHTTP(strings.ToLower(q.base())) {
		return "the address does not start with http:// or https://"
	}
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		err = wrapped.Err
	}
	if spec := reach.FailureReason(err, q.base()); spec != nil {
		return spec
	}
	return reach.FailureText(err, "", i18n.Null)
}

func failureText(v any) string {
	if spec, ok := v.(*i18n.Spec); ok {
		return i18n.Render(spec, i18n.Null)
	}
	return v.(string)
}

func neverSent(err error) bool {
	switch reach.Kind(err) {
	case "dns", "refused", "no_route", "network", "tls", "blocked":
		return true
	}
	return false
}

func unreachable(reason any) *i18n.Spec {
	return &i18n.Spec{ID: "CrowdSec LAPI unreachable: %(error)s", Params: []i18n.Param{{Key: "error", Value: reason}}}
}

func statusProblem(r *reach.Response) string {
	if r.Status >= 300 && r.Status < 400 {
		return "HTTP " + settings.PyStr(int64(r.Status)) + ": redirect not followed"
	}
	masked := *r
	masked.URL = secreturl.MaskCredentials(r.URL)
	return reach.HTTPError(&masked)
}

func (q *Query) strict(method, path string, body []byte, most int64) (*reach.Response, error) {
	if q.Agent != nil {
		return q.agentRead(path, false, most)
	}
	if q.base() == "" || (q.Key == "" && !q.HasCert()) {
		return nil, &Unavailable{Spec: &i18n.Spec{ID: "CrowdSec LAPI URL, bouncer API key or client certificate is not set"}}
	}
	header := map[string]string{}
	if q.Key != "" {
		header["X-Api-Key"] = q.Key
	}
	resp, err := q.send(method, path, header, body, most)
	if err != nil {
		reason := q.failure(err)
		q.warn.Printf("CrowdSec LAPI error %s %s: %s", method, path, failureText(reason))
		return nil, &Unavailable{Spec: unreachable(reason), spent: !neverSent(err)}
	}
	if problem := statusProblem(resp); problem != "" {
		q.warn.Printf("CrowdSec LAPI error %s %s: %s", method, path, problem)
		return nil, &Unavailable{Spec: &i18n.Spec{ID: "LAPI answered HTTP %(status)s on %(path)s",
			Params: []i18n.Param{{Key: "status", Value: int64(resp.Status)}, {Key: "path", Value: path}}}, http: resp.Status, spent: resp.Status >= 500}
	}
	return resp, nil
}

func decode(resp *reach.Response) (any, error) {
	if len(resp.Body) == 0 {
		return nil, nil
	}
	res, err := traefikapi.Decode(resp)
	if err != nil {
		return nil, &Unavailable{Spec: unreachable(&i18n.Spec{ID: "the answer is not valid JSON"}), spent: true, odd: !errors.Is(err, jsonin.ErrNotJSON)}
	}
	return res.Value, nil
}

func notJSON(resp *reach.Response) string {
	if s := pyjson.Error(resp.Body); s != "" {
		return s
	}
	return "the answer is not JSON"
}

type loginProblem struct {
	text  string
	short string
	resp  *reach.Response
}

func (q *Query) login() string {
	value, problem := q.signIn()
	if problem != nil && problem.text != "" {
		q.warn.Printf("CrowdSec machine login failed: %s", problem.text)
	}
	return value
}

func (q *Query) signIn() (string, *loginProblem) {
	id := q.identity()
	if id.url == "" || !q.HasMachine() {
		return "", &loginProblem{}
	}
	now := q.now()
	q.mu.Lock()
	if t := q.token; t.value != "" && t.login == id && now.Before(t.expiry) {
		q.mu.Unlock()
		return t.value, nil
	}
	q.mu.Unlock()
	payload := yamlrt.Map{{Key: "scenarios", Value: []any{}}}
	if q.MachineID != "" && q.Password != "" {
		payload = append(payload, yamlrt.Item{Key: "machine_id", Value: q.MachineID}, yamlrt.Item{Key: "password", Value: q.Password})
	}
	sent := []byte(pyjson.Dump(payload))
	if q.Agent != nil {
		sent = q.agentLogin()
	}
	resp, err := q.send("POST", "/v1/watchers/login", map[string]string{"Accept": "*/*"}, sent, reach.MaxBody)
	problem, short := "", ""
	var body any
	switch {
	case err != nil:
		problem, short = failureText(q.failure(err)), q.agentFailure(err)
	case statusProblem(resp) != "":
		problem = statusProblem(resp)
	default:
		if body, err = decode(resp); err != nil || len(resp.Body) == 0 {
			problem = notJSON(resp)
		}
	}
	value, _ := get(body, "token").(string)
	if problem != "" || value == "" {
		return "", &loginProblem{text: problem, short: short, resp: resp}
	}
	expiry := now.Add(tokenFallback)
	if raw, ok := get(body, "expire").(string); ok {
		if t, ok := parseMoment(raw); ok {
			expiry = t.Add(-tokenEarly)
		}
	}
	q.mu.Lock()
	q.token = token{login: id, value: value, expiry: expiry}
	q.mu.Unlock()
	return value, nil
}

func (q *Query) dropToken(value string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.token.value == value {
		q.token = token{}
	}
}

func bearer(value string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + value}
}

func (q *Query) machine(method, path string, body []byte) (any, bool) {
	value := q.login()
	if value == "" {
		return nil, false
	}
	resp, err := q.send(method, path, bearer(value), body, MaxBody)
	if err == nil && resp.Status == 401 {
		q.info.Print("CrowdSec refused the machine token, logging in again")
		q.dropToken(value)
		if value = q.login(); value == "" {
			return nil, false
		}
		resp, err = q.send(method, path, bearer(value), body, MaxBody)
	}
	problem := ""
	if err != nil {
		problem = failureText(q.failure(err))
	} else {
		problem = statusProblem(resp)
	}
	var out any
	if problem == "" {
		if len(resp.Body) == 0 {
			return yamlrt.Map{}, true
		}
		if out, err = decode(resp); err != nil {
			if oddAnswer(err) {
				return yamlrt.Map{}, true
			}
			problem = notJSON(resp)
		}
	}
	if problem != "" {
		q.warn.Printf("CrowdSec machine request error %s %s: %s", method, path, problem)
		return nil, false
	}
	return out, out != nil
}

func (q *Query) Write(method, path string, body []byte) bool {
	if q.HasMachine() {
		_, ok := q.machine(method, path, body)
		return ok
	}
	resp, err := q.strict(method, path, body, MaxBody)
	if err != nil {
		return false
	}
	out, err := decode(resp)
	return out != nil || oddAnswer(err)
}

func oddAnswer(err error) bool {
	var gone *Unavailable
	return errors.As(err, &gone) && gone.odd
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func errorBody(resp *reach.Response) any {
	if v, err := decode(resp); err == nil {
		for _, k := range []string{"message", "error"} {
			if msg := get(v, k); settings.Truthy(msg) {
				if n, ok := msg.(int64); ok {
					return n
				}
				return clip(settings.PyStr(msg), maxErrorText)
			}
		}
	}
	return clip(strings.ToValidUTF8(string(resp.Body), "\ufffd"), maxErrorText)
}
