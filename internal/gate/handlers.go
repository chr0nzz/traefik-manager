package gate

import (
	"html"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/policy"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
)

type Reply struct {
	Status  int
	Ctype   string
	Body    []byte
	Failure string
	Header  http.Header
	Stream  *Stream
}

type Stream struct {
	Body io.Reader
	Size int64
}

type Limit struct {
	ratelimit.Limit
	Name     string
	Deduct   func(Reply) bool
	OnBreach func(c *Call) Reply
	Message  func(c *Call) string
}

type Handler interface {
	Prepare(c *Call) bool
	Limits(c *Call) []*Limit
	Serve(c *Call) Reply
}

type Decider interface {
	Decide(c *Call) bool
}

type LargeBody interface {
	BodyLimit() int
}

type Call struct {
	q     *request
	Body  []byte
	State any
	held  *heldLogs
	done  []func()

	endpoint string

	refusal *refusal
}

func (c *Call) OnDone(f func()) {
	c.done = append(c.done, f)
}

func (c *Call) runDone() {
	for len(c.done) > 0 {
		f := c.done[len(c.done)-1]
		c.done = c.done[:len(c.done)-1]
		f()
	}
}

type heldLine struct {
	to  *log.Logger
	msg string
}

type heldLogs struct {
	mu    sync.Mutex
	lines []heldLine
}

type heldWriter struct {
	h  *heldLogs
	to *log.Logger
}

func (w heldWriter) Write(p []byte) (int, error) {
	w.h.mu.Lock()
	defer w.h.mu.Unlock()
	w.h.lines = append(w.h.lines, heldLine{w.to, string(p)})
	return len(p), nil
}

func (c *Call) logger(to *log.Logger) *log.Logger {
	if c.held == nil || to == nil {
		return to
	}
	return log.New(heldWriter{c.held, to}, "", 0)
}

func (c *Call) decide(d Decider) (ok bool) {
	defer func() {
		if !ok {
			c.runDone()
		}
	}()
	c.held = &heldLogs{}
	ok = d.Decide(c)
	held := c.held
	c.held = nil
	if ok {
		held.mu.Lock()
		lines := held.lines
		held.mu.Unlock()
		for _, l := range lines {
			l.to.Print(l.msg)
		}
	}
	return ok
}

func (c *Call) Request() *http.Request   { return c.q.r }
func (c *Call) Remote() string           { return c.q.remote }
func (c *Call) Now() time.Time           { return c.q.g.now() }
func (c *Call) IsAPIKey() bool           { return c.q.headerKey != "" && c.q.apiKeyValid() }
func (c *Call) HeaderKey() string        { return c.q.headerKey }
func (c *Call) AuthEnabled() bool        { return c.q.authEnabled() }
func (c *Call) AuthRequired() bool       { return c.q.authRequired() }
func (c *Call) OIDCActive() bool         { return c.q.loadSettings().OIDCEnabled }
func (c *Call) Info() *log.Logger        { return c.logger(c.q.g.info) }
func (c *Call) Warn() *log.Logger        { return c.logger(c.q.g.warn) }
func (c *Call) Error() *log.Logger       { return c.logger(c.q.g.errl) }
func (c *Call) T() *i18n.Translations    { return c.q.g.catalogs.For(c.q.lang()) }
func (c *Call) Getenv(k string) string   { return c.q.g.getenv(k) }
func (c *Call) Catalogs() *i18n.Catalogs { return c.q.g.catalogs }
func (c *Call) Language() string         { return c.q.lang() }
func (c *Call) URLLanguage() string      { return c.q.urlLocale }
func (c *Call) SavedLanguage() string {
	return c.q.g.catalogs.Normalize(c.q.loadSettings().DefaultLanguage)
}
func (c *Call) BasePath() string   { return c.q.g.basePath }
func (c *Call) ScriptRoot() string { return c.q.scriptName }
func (c *Call) Path() string       { return c.q.pathInfo }
func (c *Call) FlaskError() *log.Logger {
	if c.q.g.flaskErr != nil {
		return c.logger(c.q.g.flaskErr)
	}
	return c.logger(c.q.g.errl)
}

func (c *Call) Session() auth.Session {
	c.q.accessed = true
	return c.q.session()
}

func (c *Call) Get(key string) any { return c.q.get(key) }

func (c *Call) CSRFToken(random func(n int) string) string {
	if !c.Session().Has(auth.CSRFSessionKey) {
		c.Set(auth.CSRFSessionKey, random(32))
	}
	return c.Session().Str(auth.CSRFSessionKey)
}

func (c *Call) Set(key string, v any) {
	s := c.Session()
	s[key] = v
	c.q.modified = true
}

func (c *Call) Pop(key string) (any, bool) {
	s := c.Session()
	v, ok := s[key]
	if ok {
		delete(s, key)
		c.q.modified = true
	}
	return v, ok
}

func (c *Call) Drop(key string) (any, bool) {
	if !c.q.session().Has(key) {
		return nil, false
	}
	return c.Pop(key)
}

func JSONReply(status int, v map[string]any) Reply {
	b, err := auth.PyJSON(v)
	if err != nil {
		panic(err)
	}
	return Reply{Status: status, Ctype: "application/json", Body: append(b, '\n')}
}

func HTMLError(status int, title, description string) Reply {
	body := "<!doctype html>\n<html lang=en>\n<title>" + strconv.Itoa(status) + " " + title + "</title>\n<h1>" + title +
		"</h1>\n<p>" + html.EscapeString(description) + "</p>\n"
	return Reply{Status: status, Ctype: "text/html; charset=utf-8", Body: []byte(body)}
}

var silentPrefixes = []string{"/static/", "/api/notifications", "/api/traefik/", "/api/routes", "/api/dashboard/",
	"/api/manager/version", "/api/configs", "/api/settings/tabs", "/api/ping", "/api/health"}

func (q *request) logRequest() {
	path := policy.Normalize(q.pathInfo)
	if q.r.Method == http.MethodGet {
		if q.remote == "127.0.0.1" {
			return
		}
		for _, p := range silentPrefixes {
			if strings.HasPrefix(path, p) {
				return
			}
		}
	}
	q.g.info.Printf("%s → %s %s", q.remote, q.r.Method, path)
}

func (q *request) readAll(limit int) ([]byte, bool) {
	if q.r.Body == nil || q.r.Body == http.NoBody {
		return nil, true
	}
	return q.readBody(limit)
}

type served struct {
	policy  *policy.Policy
	call    *Call
	h       Handler
	pending []ratelimit.Pending
	deducts map[*ratelimit.Limit]*Limit
	ran     bool
	late    int
	refused bool
}

type SignedInBody interface {
	SignedInBodyLimit() int
}

func (q *request) bodyLimit(h Handler, open bool) int {
	if _, late := h.(LargeBody); late || (q.r.ContentLength >= 0 && q.r.ContentLength <= maxGoBytes) {
		return maxGoBytes
	}
	form := mimetype(q.r.Header.Get("Content-Type"))
	if open && form == "application/x-www-form-urlencoded" {
		return maxFormBytes
	}
	if open && form == "multipart/form-data" {
		return maxMultipartBytes
	}
	if !q.apiKeyValid() && !q.stillSignedIn() {
		return maxGoBytes
	}
	if big, ok := h.(SignedInBody); ok && (q.apiKeyValid() || q.headerTokenFits()) {
		return big.SignedInBodyLimit()
	}
	if form == "application/x-www-form-urlencoded" {
		return maxFormBytes
	}
	return maxJSONBytes
}

func (q *request) stillSignedIn() bool {
	if !q.authRequired() || !q.isAuthenticated() {
		return !q.authRequired()
	}
	epoch, ok := pyIntValue(q.get("epoch"))
	idle, known := q.idleTooLong()
	return ok && known && !idle && epoch == q.loadSettings().SessionEpoch
}

func (q *request) headerTokenFits() bool {
	expected, _ := q.get("csrf_token").(string)
	return expected != "" && auth.CSRFMatch(auth.Session{auth.CSRFSessionKey: expected}, joinHeader(q.r.Header, "X-CSRF-Token"))
}

func (q *request) handlerFor() (*served, bool) {
	m, ok := q.g.table.Lookup(q.r.Method, q.pathInfo)
	if !ok || m.Policy == nil {
		return nil, false
	}
	h, ok := q.g.handlers[m.Policy.Endpoint]
	if !ok {
		return nil, false
	}
	c := &Call{q: q, endpoint: m.Policy.Endpoint}
	sv := &served{call: c, h: h, policy: m.Policy, deducts: map[*ratelimit.Limit]*Limit{}}
	body, ok := q.readAll(q.bodyLimit(h, !m.Policy.Has(policy.Login)))
	if !ok && !q.bodyTimedOut && q.bodyTooLarge {
		if l, isLarge := h.(LargeBody); isLarge && l.BodyLimit() > maxGoBytes {
			sv.late = l.BodyLimit()
			return sv, true
		}
	}
	if !ok {
		q.refuseBody(c)
		h.Prepare(c)
		sv.refused = true
		return sv, true
	}
	c.Body = body
	sv.refused = !h.Prepare(c)
	return sv, true
}

func (q *request) refuseBody(c *Call) {
	if q.bodyTooLarge {
		c.Refuse(http.StatusRequestEntityTooLarge, CodeTooLarge, c.T().Gettext("The request is too large"))
		return
	}
	c.Refuse(http.StatusBadRequest, CodeBadRequest, c.T().Gettext("The request was cut off before it was complete. Try again."))
}

func (q *request) runLimits(s *served, endpoint string) *response {
	if s.ran {
		return nil
	}
	s.ran = true
	specs := s.h.Limits(s.call)
	limits := make([]*ratelimit.Limit, len(specs))
	for i, sp := range specs {
		if sp.Deduct != nil {
			sp.Limit.DeductWhen = sp.Deduct
		}
		limits[i] = &sp.Limit
		s.deducts[&sp.Limit] = sp
	}
	lim := &ratelimit.Limiter{Store: q.g.rates}
	breach, pending, err := lim.Check(endpoint, q.r.Method, limits)
	if err != nil {
		q.g.errl.Printf("Rate limit check failed for %s: %v", endpoint, err)
		return replyResponse(HTMLError(500, "Internal Server Error", InternalError))
	}
	s.pending = pending
	if breach == nil {
		return nil
	}
	spec := s.deducts[breach.Limit]
	if spec != nil && spec.OnBreach != nil {
		return replyResponse(spec.OnBreach(s.call))
	}
	desc := breach.Item.String()
	if spec != nil && spec.Message != nil {
		desc = spec.Message(s.call)
	}
	return replyResponse(HTMLError(429, "Too Many Requests", desc))
}

func (c *Call) OwnLimit(perAddress string) *Reply {
	lim := &ratelimit.Limiter{Store: c.q.g.rates}
	breach, _, err := lim.Check(c.endpoint, c.q.r.Method, []*ratelimit.Limit{{Value: perAddress, Key: c.Remote}})
	if err != nil {
		c.Error().Printf("Rate limit check failed for %s: %v", c.endpoint, err)
		r := HTMLError(http.StatusInternalServerError, "Internal Server Error", InternalError)
		return &r
	}
	if breach == nil {
		return nil
	}
	r := HTMLError(http.StatusTooManyRequests, "Too Many Requests", breach.Item.String())
	return &r
}

const InternalError = "The server encountered an internal error and was unable to complete your request. Either the server is overloaded or there is an error in the application."

func replyResponse(r Reply) *response {
	return &response{status: r.Status, ctype: r.Ctype, body: r.Body, header: r.Header, stream: r.Stream}
}

func (q *request) finish(s *served, r Reply) {
	lim := &ratelimit.Limiter{Store: q.g.rates}
	for _, p := range s.pending {
		f, ok := p.When.(func(Reply) bool)
		lim.Settle(p, ok && f(r))
	}
}

func (s *served) readLate(q *request) bool {
	if s.late == 0 {
		return true
	}
	body, ok := q.readAll(s.late)
	if !ok {
		q.refuseBody(s.call)
		return false
	}
	s.call.Body = body
	return s.h.Prepare(s.call)
}

func (g *Gate) serveGo(w http.ResponseWriter, q *request, s *served) {
	defer s.call.runDone()
	resp := q.evaluateWith(s.policy, s)
	ready := !s.refused
	if resp == nil && ready {
		ready = s.readLate(q)
	}
	if resp == nil && ready {
		if d, ok := s.h.(Decider); ok {
			ready = s.call.decide(d)
		}
	}
	if q.bodyTimedOut {
		bodyTimeout(w)
		return
	}
	if resp == nil && !ready {
		if q.lockedNow(s.policy) {
			resp = q.lockedAnswer(s.policy)
		} else {
			resp = replyResponse(s.call.refusalReply())
		}
		q.refreshPermanent()
		q.write(w, resp)
		return
	}
	q.logRequest()
	q.flush()
	var reply Reply
	if resp != nil {
		reply = Reply{Status: resp.status, Ctype: resp.ctype, Body: resp.body}
	} else {
		reply = s.h.Serve(s.call)
		resp = replyResponse(reply)
	}
	q.refreshPermanent()
	q.writeQuiet(w, resp)
	q.finish(s, reply)
}

func (q *request) refreshPermanent() {
	if !q.accessed && pyTruthySession(q.session()["_permanent"]) {
		q.accessed = true
	}
}
