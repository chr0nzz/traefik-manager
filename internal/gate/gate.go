package gate

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/jsonin"
	"github.com/chr0nzz/traefik-manager/internal/policy"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

const (
	msgNotAuthenticated = "Not authenticated"
	msgCSRF             = "Session expired - please refresh the page."
	msgSessionOnly      = "API keys cannot change sign-in settings. Use the web interface."
	msgPasswordChange   = "password change required"

	maxFormBytes      = 500_000
	maxMultipartBytes = 1 << 20
	maxJSONBytes      = 1 << 20
	maxGoBytes        = 64 << 10
)

var bodyReadTimeout = 30 * time.Second

type Config struct {
	AppDir    string
	SecretKey []byte
	Getenv    func(string) string
	Info      *log.Logger
	Warn      *log.Logger
	Now       func() time.Time
	Table     *policy.Table
	LocaleDir string
	Error     *log.Logger
	Handlers  map[string]Handler
	Rates     *auth.RateStore
	FlaskErr  *log.Logger

	TrustedDefault string
	Watch          *settings.Watch
}

type Gate struct {
	xffWarned     atomic.Bool
	peerMu        sync.Mutex
	peerWarned    map[string]bool
	table         *policy.Table
	settings      *SettingsFile
	codec         *auth.SessionCodec
	catalogs      *i18n.Catalogs
	basePath      string
	cookiePath    string
	cookieSecure  bool
	inactivity    float64
	adminPassword bool
	authEnv       string
	trusted       *trustedProxies
	hops          int
	now           func() time.Time
	info, warn    *log.Logger
	errl          *log.Logger
	getenv        func(string) string
	handlers      map[string]Handler
	rates         *auth.RateStore
	flaskErr      *log.Logger

	keyMu    sync.Mutex
	keyCache map[string]bool
}

func New(c Config) (*Gate, error) {
	getenv := c.Getenv
	minutes, err := pyIntEnv(getenv("INACTIVITY_TIMEOUT_MINUTES"), 120)
	if err != nil {
		return nil, fmt.Errorf("INACTIVITY_TIMEOUT_MINUTES: %w", err)
	}
	settingsPath := getenv("SETTINGS_PATH")
	if settingsPath == "" {
		settingsPath = "/app/config/manager.yml"
	}
	if !filepath.IsAbs(settingsPath) {
		settingsPath = filepath.Join(c.AppDir, settingsPath)
	}
	localeDir := c.LocaleDir
	if localeDir == "" {
		localeDir = filepath.Join(c.AppDir, "locale")
	}
	table := c.Table
	if table == nil {
		table = policy.Default()
	}
	now := c.Now
	if now == nil {
		now = time.Now
	}
	discard := log.New(io.Discard, "", 0)
	info, warn, errl := c.Info, c.Warn, c.Error
	if info == nil {
		info = discard
	}
	if warn == nil {
		warn = discard
	}
	if errl == nil {
		errl = warn
	}
	g := &Gate{
		table:         table,
		settings:      &SettingsFile{Path: settingsPath, Getenv: getenv, Watch: c.Watch},
		codec:         auth.NewSessionCodec(c.SecretKey),
		catalogs:      i18n.Load(localeDir),
		basePath:      basePath(getenv("BASE_PATH")),
		cookieSecure:  strings.ToLower(getenv("COOKIE_SECURE")) == "true",
		inactivity:    float64(minutes) * 60,
		adminPassword: strings.TrimSpace(getenv("ADMIN_PASSWORD")) != "",
		authEnv:       strings.ToLower(strings.TrimSpace(getenv("AUTH_ENABLED"))),
		trusted:       parseTrusted(getenv("TRUSTED_PROXIES"), c.TrustedDefault),
		hops:          proxyHops(getenv("PROXY_FIX_HOPS")),
		now:           now,
		info:          info,
		warn:          warn,
		errl:          errl,
		getenv:        getenv,
		handlers:      c.Handlers,
		rates:         c.Rates,
		flaskErr:      c.FlaskErr,
		keyCache:      map[string]bool{},
	}
	if len(g.handlers) > 0 && g.rates == nil {
		return nil, fmt.Errorf("handlers need a rate store")
	}
	g.cookiePath = "/"
	if g.basePath != "" {
		g.cookiePath = quoteExcept(g.basePath, "%!$&'()*+,/:=@")
	}
	return g, nil
}

func BasePath(raw string) string { return basePath(raw) }

func ProxyHops(raw string) int { return proxyHops(raw) }

func basePath(raw string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.Contains(raw, "://") {
		return ""
	}
	return raw
}

func proxyHops(raw string) int {
	n, err := pyIntEnv(raw, 1)
	if err != nil {
		return 1
	}
	return int(max(0, n))
}

func pyIntEnv(raw string, def int64) (int64, error) {
	if raw == "" {
		return def, nil
	}
	n, ok, _ := pyInt(raw)
	if !ok {
		return 0, errors.New("not a whole number: " + strconv.Quote(raw))
	}
	return n, nil
}

type request struct {
	g          *Gate
	r          *http.Request
	pathInfo   string
	scriptName string
	urlLocale  string
	remote     string

	sess     auth.Session
	accessed bool
	modified bool

	settings     Settings
	haveSettings bool
	headerKey    string
	keyChecked   bool
	keyValid     bool
	pending      []func()

	body         *timedBody
	bodyTimedOut bool
	bodyTooLarge bool
	locked       bool
}

func (q *request) later(l *log.Logger, format string, args ...any) {
	q.pending = append(q.pending, func() { l.Printf(format, args...) })
}

func (q *request) flush() {
	for _, f := range q.pending {
		f()
	}
	q.pending = nil
}

func (g *Gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body := limitBody(w, r)
	g.noteUntrustedPeer(r)
	q := g.prepare(r)
	if q == nil {
		(&request{g: g, r: r}).write(w, replyResponse(HTMLError(http.StatusBadRequest, "Bad Request", badRequestText)))
		return
	}
	q.body = body
	if res := g.table.Resolve(r.Method, q.pathInfo); res.Outcome != policy.Found {
		g.servePlain(w, q, res)
		return
	}
	if m, _ := g.table.Lookup(r.Method, q.pathInfo); q.lockedOut(m.Policy) {
		resp := q.lockedAnswer(m.Policy)
		if q.bodyTimedOut {
			bodyTimeout(w)
			return
		}
		q.write(w, resp)
		return
	}
	s, ok := q.handlerFor()
	if ok {
		g.serveGo(w, q, s)
		return
	}
	g.errl.Printf("No handler for %s %s", r.Method, q.pathInfo)
	q.write(w, replyResponse(HTMLError(http.StatusInternalServerError, "Internal Server Error", InternalError)))
}

const badRequestText = "The browser (or proxy) sent a request that this server could not understand."

func bodyTimeout(w http.ResponseWriter) {
	w.Header().Set("Connection", "close")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusRequestTimeout)
	io.WriteString(w, "Request Timeout\n")
}

func (g *Gate) prepare(r *http.Request) *request {
	path := r.URL.Path
	if !strings.HasPrefix(path, "/") {
		return nil
	}
	path = pyReplace(path)
	q := &request{g: g, r: r}
	q.scriptName = g.basePath
	if g.basePath != "" && (path == g.basePath || strings.HasPrefix(path, g.basePath+"/")) {
		path = path[len(g.basePath):]
		if path == "" {
			path = "/"
		}
	}
	seg, rest, slash := strings.Cut(path[1:], "/")
	if seg != "" && contains(g.catalogs.Tags(), seg) {
		if slash {
			path = "/" + rest
		} else {
			path = "/"
		}
		q.scriptName += "/" + seg
		q.urlLocale = seg
	}
	q.pathInfo = path
	q.remote = g.clientIP(r)
	q.headerKey = joinHeader(r.Header, "X-Api-Key")
	return q
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func joinHeader(h http.Header, name string) string {
	return strings.Join(h.Values(name), ",")
}

func (q *request) loadSettings() Settings {
	if !q.haveSettings {
		q.settings = q.g.settings.Load()
		q.haveSettings = true
	}
	return q.settings
}

func (q *request) session() auth.Session {
	if q.sess != nil {
		return q.sess
	}
	q.sess = auth.Session{}
	if c, err := q.r.Cookie(auth.SessionCookieName); err == nil && c.Value != "" {
		if s, err := q.g.codec.Decode(c.Value, q.g.now()); err == nil {
			q.sess = s
		}
	}
	return q.sess
}

func (q *request) get(key string) any {
	q.accessed = true
	return q.session()[key]
}

func (q *request) clear() {
	q.accessed = true
	q.modified = true
	q.sess = auth.Session{}
}

func (q *request) authEnabled() bool {
	switch q.g.authEnv {
	case "false", "0", "no":
		return false
	case "true", "1", "yes":
		return true
	}
	return q.loadSettings().AuthEnabled
}

func (q *request) authRequired() bool {
	return q.authEnabled() || q.loadSettings().OIDCEnabled
}

func (q *request) apiKeyValid() bool {
	if q.keyChecked {
		return q.keyValid
	}
	q.keyChecked = true
	if q.headerKey == "" {
		return false
	}
	for _, h := range q.loadSettings().APIKeyHashes {
		if strings.HasPrefix(h, "sha256:") && !isASCII(h) {
			break
		}
		if h != "" && q.g.verifyKey(q.headerKey, h) {
			q.keyValid = true
			return true
		}
	}
	return false
}

func (g *Gate) verifyKey(key, hash string) bool {
	if strings.HasPrefix(hash, "sha256:") {
		return auth.VerifyAPIKey(key, hash)
	}
	id := auth.HashAPIKey(key) + "\x00" + hash
	g.keyMu.Lock()
	ok, hit := g.keyCache[id]
	g.keyMu.Unlock()
	if hit {
		return ok
	}
	ok = auth.VerifyAPIKey(key, hash)
	g.keyMu.Lock()
	if len(g.keyCache) > 256 {
		g.keyCache = map[string]bool{}
	}
	g.keyCache[id] = ok
	g.keyMu.Unlock()
	return ok
}

func pyNumber(v any) (float64, bool) {
	s := auth.Session{"v": v}
	return s.Number("v")
}

func pyTruthySession(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	if f, ok := pyNumber(v); ok {
		return f != 0
	}
	return true
}

func pyIntValue(v any) (int64, bool) {
	if !pyTruthySession(v) {
		return 0, true
	}
	switch x := v.(type) {
	case bool:
		return 1, true
	case string:
		n, ok, _ := pyInt(x)
		return n, ok
	}
	s := auth.Session{"v": v}
	if n, ok := s.Int("v"); ok {
		return n, true
	}
	if f, ok := s.Number("v"); ok {
		n, ok, _ := pyInt(f)
		return n, ok
	}
	return 0, false
}

func (q *request) dropStale() bool {
	if !pyTruthySession(q.get("authenticated")) {
		return false
	}
	epoch, ok := pyIntValue(q.get("epoch"))
	if ok && epoch == q.loadSettings().SessionEpoch {
		return false
	}
	q.later(q.g.info, "Signed out a session issued before the last password change, for %s", q.remote)
	q.clear()
	return true
}

func (q *request) checkInactivity() {
	if !pyTruthySession(q.get("authenticated")) || q.dropStale() {
		return
	}
	if idle, ok := q.idleTooLong(); idle || !ok {
		q.later(q.g.info, "Session expired due to inactivity for %s", q.remote)
		q.clear()
		return
	}
	q.sess["last_active"] = float64(q.g.now().UnixNano()) / 1e9
	q.modified = true
}

func (q *request) idleTooLong() (bool, bool) {
	last := q.get("last_active")
	if !pyTruthySession(last) {
		return false, true
	}
	timeout := q.g.inactivity
	if pyTruthySession(q.get("_permanent")) {
		timeout *= 24
	}
	at, ok := pyNumber(last)
	return float64(q.g.now().UnixNano())/1e9-at > timeout, ok
}

func (q *request) isAuthenticated() bool {
	if !q.authRequired() {
		return true
	}
	v, ok := q.get("authenticated").(bool)
	return ok && v
}

type response struct {
	status int
	ctype  string
	body   []byte
	header http.Header
	stream *Stream
}

func (q *request) passwordChange() *response {
	if q.headerKey != "" && q.apiKeyValid() {
		return nil
	}
	q.dropStale()
	s := q.loadSettings()
	if !pyTruthySession(q.get("authenticated")) || q.g.adminPassword || q.get("auth_method") == "oidc" || !q.authEnabled() || !s.MustChangePassword {
		return nil
	}
	if strings.HasPrefix(q.pathInfo, "/api/") {
		return q.jsonResponse(403, map[string]any{"error": q.t(msgPasswordChange)})
	}
	if s.SetupComplete {
		return q.redirect(q.scriptName + "/force-change-password")
	}
	return q.redirect(q.scriptName + "/setup")
}

func (q *request) evaluateWith(p *policy.Policy, s *served) *response {
	if !p.Flag(policy.FlagPasswordChangeExempt) {
		if resp := q.passwordChange(); resp != nil {
			return resp
		}
	}
	for _, c := range p.Checks {
		switch {
		case c == policy.Public:
		case strings.HasPrefix(c, policy.LimitPrefix):
			if q.locked {
				continue
			}
			if s == nil {
				continue
			}
			if resp := q.runLimits(s, p.Endpoint); resp != nil {
				return resp
			}
		case c == policy.CSRF:
			if q.apiKeyValid() {
				continue
			}
			if !q.csrfOK() {
				q.later(q.g.warn, csrfFailed, q.remote)
				return q.csrfRefusal()
			}
		case c == policy.Login:
			if q.apiKeyValid() {
				continue
			}
			q.checkInactivity()
			if !q.isAuthenticated() {
				if strings.HasPrefix(q.pathInfo, "/api/") {
					return q.jsonResponse(401, map[string]any{"ok": false, "error": q.t(msgNotAuthenticated), "auth_required": true})
				}
				return q.redirect(q.scriptName + "/login?next=" + quotePlus(q.pathInfo))
			}
		case c == policy.SessionOnly:
			if q.apiKeyValid() {
				q.later(q.g.warn, "API key request to %s refused from %s", q.pathInfo, q.remote)
				return q.jsonResponse(403, map[string]any{"ok": false, "error": q.t(msgSessionOnly)})
			}
		default:
			return replyResponse(NotFound())
		}
	}
	return nil
}

const csrfFailed = "CSRF check failed from %s"

func (q *request) csrfRefusal() *response {
	if joinHeader(q.r.Header, "X-Requested-With") == "fetch" || isJSON(q.r.Header) {
		return q.jsonResponse(403, map[string]any{"ok": false, "message": q.t(msgCSRF)})
	}
	return &response{status: 403, ctype: "text/html; charset=utf-8", body: []byte(forbiddenHTML)}
}

const forbiddenHTML = "<!doctype html>\n<html lang=en>\n<title>403 Forbidden</title>\n<h1>Forbidden</h1>\n<p>You don&#39;t have the permission to access the requested resource. It is either read-protected or not readable by the server.</p>\n"

func (q *request) jsonResponse(status int, v map[string]any) *response {
	b, err := auth.PyJSON(v)
	if err != nil {
		return nil
	}
	return &response{status: status, ctype: "application/json", body: append(b, '\n')}
}

func (q *request) redirect(location string) *response { return replyResponse(Redirect(location)) }

func Redirect(location string) Reply {
	h := htmlEscape(location)
	body := "<!doctype html>\n<html lang=en>\n<title>Redirecting...</title>\n<h1>Redirecting...</h1>\n" +
		"<p>You should be redirected automatically to the target URL: <a href=\"" + h + "\">" + h + "</a>. If not, click the link.\n"
	return Reply{Status: http.StatusFound, Ctype: "text/html; charset=utf-8", Body: []byte(body), Header: http.Header{"Location": {locationHeader(location)}}}
}

func locationHeader(location string) string {
	if !strings.HasPrefix(location, "/") || strings.HasPrefix(location, "//") {
		return location
	}
	rest, fragment, _ := strings.Cut(location, "#")
	path, query, _ := strings.Cut(rest, "?")
	out := quoteExcept(path, pathSafe+"%")
	if query != "" {
		out += "?" + quoteExcept(query, pathSafe+"%?")
	}
	if fragment != "" {
		out += "#" + quoteExcept(fragment, pathSafe+"%?#")
	}
	return out
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&#34;", "'", "&#39;").Replace(s)
}

const quoteSafe = "!$'()*,/:;?@"

func quotePlus(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '_', c == '.', c == '-', c == '~':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		case strings.IndexByte(quoteSafe, c) >= 0:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func (q *request) t(msgid string) string {
	return q.g.catalogs.Gettext(q.lang(), msgid)
}

func (q *request) lang() string {
	lang, hasLang := queryFirst(q.r.URL.RawQuery, "lang")
	return q.g.catalogs.Resolve(i18n.Request{
		URLLocale:      q.urlLocale,
		LangArg:        lang,
		HasLangArg:     hasLang,
		APIKey:         q.headerKey != "",
		Saved:          q.g.catalogs.Normalize(q.loadSettings().DefaultLanguage),
		AcceptLanguage: joinHeader(q.r.Header, "Accept-Language"),
	})
}

func (q *request) write(w http.ResponseWriter, resp *response) {
	q.writeLogged(w, resp, true)
}

func (q *request) writeQuiet(w http.ResponseWriter, resp *response) {
	q.writeLogged(w, resp, false)
}

func (q *request) writeLogged(w http.ResponseWriter, resp *response, log bool) {
	if resp.status < 200 || resp.status > 599 {
		resp.status = http.StatusBadGateway
	}
	h := w.Header()
	for k := range h {
		delete(h, k)
	}
	if resp.status != http.StatusNotModified {
		h.Set("Content-Type", resp.ctype)
		size := int64(len(resp.body))
		if resp.stream != nil {
			size = resp.stream.Size
		}
		h.Set("Content-Length", strconv.FormatInt(size, 10))
	}
	for k, v := range resp.header {
		h[k] = append([]string(nil), v...)
	}
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	h.Set("X-XSS-Protection", "1; mode=block")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	SetPolicy(h)
	if !strings.HasPrefix(policy.Normalize(q.pathInfo), "/static/") && h.Get("Cache-Control") == "" {
		h.Set("Cache-Control", "no-store, no-cache, must-revalidate")
		h.Set("Pragma", "no-cache")
		h.Set("Expires", "0")
	}
	if q.g.cookieSecure {
		h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
	}
	if cookie := q.cookieHeader(); cookie != "" {
		h.Add("Set-Cookie", cookie)
	}
	if q.accessed || q.modified {
		h.Add("Vary", "Cookie")
	}
	if log {
		q.logRequest()
	}
	q.flush()
	w.WriteHeader(resp.status)
	if q.r.Method == http.MethodHead {
		return
	}
	if resp.stream != nil {
		io.CopyN(w, resp.stream.Body, resp.stream.Size)
		return
	}
	w.Write(resp.body)
}

var spareInSession = []string{flashKey, "otp_next"}

func (q *request) cookieHeader() string {
	s := q.sess
	attrs := func(prefix string) string {
		out := prefix
		if q.g.cookieSecure {
			out += "; Secure"
		}
		return out + "; HttpOnly; Path=" + q.g.cookiePath + "; SameSite=Lax"
	}
	if len(s) == 0 {
		if q.modified {
			return attrs(auth.SessionCookieName + "=; Expires=Thu, 01 Jan 1970 00:00:00 GMT; Max-Age=0")
		}
		return ""
	}
	permanent := pyTruthySession(s["_permanent"])
	if !q.modified && !permanent {
		return ""
	}
	now := q.g.now()
	val, err := q.g.codec.Encode(s, now)
	for _, key := range spareInSession {
		if !errors.Is(err, auth.ErrSessionTooLarge) {
			break
		}
		if _, ok := s[key]; ok {
			delete(s, key)
			val, err = q.g.codec.Encode(s, now)
		}
	}
	if err != nil {
		q.later(q.g.warn, "The session cookie of %s was not sent: %v", q.remote, err)
		return ""
	}
	head := auth.SessionCookieName + "=" + val
	if permanent {
		head += "; Expires=" + now.Add(auth.SessionLifetime).UTC().Format(http.TimeFormat)
	}
	return attrs(head)
}

func isJSON(h http.Header) bool {
	mt := mimetype(h.Get("Content-Type"))
	return mt == "application/json" || (strings.HasPrefix(mt, "application/") && strings.HasSuffix(mt, "+json"))
}

func mimetype(ct string) string {
	mt, _, _ := strings.Cut(ct, ";")
	return strings.ToLower(strings.TrimSpace(mt))
}

func (q *request) csrfOK() bool {
	expected, ok := q.get("csrf_token").(string)
	if !ok || expected == "" {
		return false
	}
	token := q.requestToken()
	if !isASCII(token) || !isASCII(expected) {
		return false
	}
	return auth.CSRFMatch(auth.Session{auth.CSRFSessionKey: expected}, token)
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func (q *request) requestToken() string {
	token := ""
	switch mimetype(q.r.Header.Get("Content-Type")) {
	case "multipart/form-data":
		if body, ok := q.readBody(maxMultipartBytes); ok {
			fields, _ := MultipartForm(q.r.Header, body)
			token = Form(fields).Get("csrf_token")
		}
	case "application/x-www-form-urlencoded":
		if body, ok := q.readBody(maxFormBytes); ok {
			fields, _ := formFields(body)
			token = fields.Get("csrf_token")
		}
	}
	if token == "" {
		token = joinHeader(q.r.Header, "X-CSRF-Token")
	}
	if isJSON(q.r.Header) {
		if body, ok := q.readBody(maxJSONBytes); ok {
			if v, _ := jsonin.Top(body, "csrf_token"); v != "" {
				token = v
			}
		}
	}
	return token
}

type timedBody struct {
	io.ReadCloser
	conn  *http.ResponseController
	ended bool
}

func limitBody(w http.ResponseWriter, r *http.Request) *timedBody {
	if r.Body == nil || r.Body == http.NoBody {
		return nil
	}
	b := &timedBody{ReadCloser: r.Body, conn: http.NewResponseController(w)}
	b.allow()
	r.Body = b
	return b
}

func (b *timedBody) allow() {
	if !b.ended {
		b.conn.SetReadDeadline(time.Now().Add(bodyReadTimeout))
	}
}

func (b *timedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF && !b.ended {
		b.ended = true
		b.conn.SetReadDeadline(time.Time{})
	}
	return n, err
}

func (q *request) readBody(limit int) ([]byte, bool) {
	r := q.r
	if r.Body == nil || r.Body == http.NoBody {
		return nil, true
	}
	if q.bodyTimedOut {
		return nil, false
	}
	if q.body != nil {
		q.body.allow()
	}
	buf, err := io.ReadAll(io.LimitReader(r.Body, int64(limit)+1))
	if err != nil && errors.Is(err, os.ErrDeadlineExceeded) {
		q.bodyTimedOut = true
	}
	rest := r.Body
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(buf), rest), rest}
	q.bodyTooLarge = err == nil && len(buf) > limit
	if err != nil || len(buf) > limit {
		return nil, false
	}
	return buf, true
}

func isIPAddress(v string) bool {
	if strings.Contains(v, "%") {
		return false
	}
	_, err := netip.ParseAddr(v)
	return err == nil
}

const untrustedPeerReports = 8

func (g *Gate) noteUntrustedPeer(r *http.Request) {
	if g.warn == nil {
		return
	}
	if r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("X-Forwarded-Proto") == "" && r.Header.Get("X-Forwarded-Host") == "" {
		return
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if g.trusted.contains(host) {
		return
	}
	g.peerMu.Lock()
	if g.peerWarned == nil {
		g.peerWarned = map[string]bool{}
	}
	if g.peerWarned[host] || len(g.peerWarned) >= untrustedPeerReports {
		g.peerMu.Unlock()
		return
	}
	g.peerWarned[host] = true
	g.peerMu.Unlock()
	g.warn.Printf("Forwarding headers from %s were ignored because it is not in TRUSTED_PROXIES. If it is your reverse proxy, add its address to TRUSTED_PROXIES", host)
}

func (g *Gate) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if g.hops > 0 && g.trusted.contains(host) {
		if xff := joinHeader(r.Header, "X-Forwarded-For"); xff != "" {
			parts := i18n.ParseListHeader(xff)
			if len(parts) >= g.hops && parts[len(parts)-g.hops] != "" {
				v := parts[len(parts)-g.hops]
				if isIPAddress(v) {
					return v
				}
				if g.xffWarned.CompareAndSwap(false, true) && g.warn != nil {
					g.warn.Printf("X-Forwarded-For from %s is not an IP address, using the proxy address instead", host)
				}
			}
		}
	}
	return host
}
