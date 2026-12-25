package gate

import (
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/policy"
)

const (
	notFoundText    = "The requested URL was not found on the server. If you entered the URL manually please check your spelling and try again."
	wrongMethodText = "The method is not allowed for the requested URL."
	pathSafe        = "!$&'()*+,/:;=@"
)

var (
	methodName  = regexp.MustCompile(`^[A-Z]{3,20}$`)
	hostName    = regexp.MustCompile(`^(?:[a-z0-9-]{1,63}\.)*[a-z0-9-]{1,63}\.?$`)
	portNumbers = regexp.MustCompile(`^[1-9][0-9]{0,4}$`)
)

func NotFound() Reply {
	return HTMLError(http.StatusNotFound, "Not Found", notFoundText)
}

func (q *request) plainAnswer(res policy.Resolution) *response {
	if !methodName.MatchString(q.r.Method) || (asksForWebSocket(q.r.Header) && res.Outcome != policy.NotFound) {
		return replyResponse(HTMLError(http.StatusBadRequest, "Bad Request", badRequestText))
	}
	switch res.Outcome {
	case policy.NotFound:
		return replyResponse(NotFound())
	case policy.WrongMethod:
		resp := replyResponse(HTMLError(http.StatusMethodNotAllowed, "Method Not Allowed", wrongMethodText))
		resp.header = http.Header{"Allow": {strings.Join(res.Allow, ", ")}}
		return resp
	case policy.Redirect:
		resp := q.redirect(q.elsewhere(res.Path))
		resp.status = http.StatusPermanentRedirect
		return resp
	case policy.Options:
		if !res.Exempt {
			if resp := q.passwordChange(); resp != nil {
				return resp
			}
		}
		return &response{status: http.StatusOK, ctype: "text/html; charset=utf-8", header: http.Header{"Allow": {strings.Join(res.Allow, ", ")}}}
	}
	return replyResponse(NotFound())
}

func (g *Gate) servePlain(w http.ResponseWriter, q *request, res policy.Resolution) {
	resp := q.plainAnswer(res)
	q.refreshPermanent()
	q.logRequest()
	q.flush()
	q.writeQuiet(w, resp)
}

func asksForWebSocket(h http.Header) bool {
	if !strings.EqualFold(joinHeader(h, "Upgrade"), "websocket") {
		return false
	}
	for _, v := range strings.Split(strings.ToLower(joinHeader(h, "Connection")), ",") {
		if strings.TrimSpace(v) == "upgrade" {
			return true
		}
	}
	return false
}

func (q *request) elsewhere(path string) string {
	target := "/" + strings.Trim(quoteExcept(q.scriptName, pathSafe+"%"), "/")
	target = strings.TrimSuffix(target, "/") + "/" + quotePath(strings.TrimLeft(path, "/"))
	if q.r.URL.RawQuery != "" {
		target += "?" + quoteExcept(q.r.URL.RawQuery, pathSafe+"%?")
	}
	if origin, ok := q.origin(); ok {
		return origin + target
	}
	return target
}

func (q *request) origin() (string, bool) {
	scheme, ok := q.g.requestScheme(q.r)
	if !ok {
		return "", false
	}
	host, ok := plainHost(scheme, strings.ToLower(q.g.requestHost(q.r)))
	if !ok {
		return "", false
	}
	return scheme + "://" + host, true
}

func (g *Gate) requestScheme(r *http.Request) (string, bool) {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	direct := "http"
	if r.TLS != nil {
		direct = "https"
	}
	raw := joinHeader(r.Header, "X-Forwarded-Proto")
	if raw == "" || g.trusted == nil || !g.trusted.contains(peer) {
		return direct, true
	}
	parts := i18n.ParseListHeader(raw)
	if len(parts) == 0 || parts[len(parts)-1] == "" {
		return direct, true
	}
	scheme := parts[len(parts)-1]
	return scheme, scheme == "http" || scheme == "https"
}

func plainHost(scheme, host string) (string, bool) {
	host = strings.TrimSuffix(host, map[string]string{"http": ":80", "https": ":443"}[scheme])
	name, port := host, ""
	if at := strings.LastIndex(host, ":"); at >= 0 && !strings.HasSuffix(host, "]") {
		name, port = host[:at], host[at+1:]
		if n, err := strconv.Atoi(port); err != nil || !portNumbers.MatchString(port) || n > 65535 {
			return "", false
		}
	}
	if inner, isIPv6 := strings.CutPrefix(name, "["); isIPv6 {
		addr, err := netip.ParseAddr(strings.TrimSuffix(inner, "]"))
		return host, err == nil && addr.Is6() && addr.Zone() == "" && strings.HasSuffix(name, "]")
	}
	return host, hostName.MatchString(name)
}

func quotePath(s string) string { return quoteExcept(s, pathSafe) }

func quoteExcept(s, safe string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', strings.IndexByte("_.-~"+safe, c) >= 0:
			b.WriteByte(c)
		default:
			b.WriteString("%" + strings.ToUpper(string("0123456789abcdef"[c>>4])+string("0123456789abcdef"[c&15])))
		}
	}
	return b.String()
}
