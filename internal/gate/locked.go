package gate

import (
	"net/http"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/policy"
)

const (
	msgSetupLocked = "Traefik Manager cannot read its configuration file, so it cannot tell " +
		"whether this is a new install. Setup is disabled until the file is " +
		"fixed or restored from a backup. See the container log for the path " +
		"and the reason."
)

var withoutSettings = map[string]bool{
	"login": true, "login_otp": true, "logout": true, "static": true, "static_manifest": true,
	"api_docs": true, "openapi_yaml": true, "api_health": true, "api_htpasswd": true, "api_digestauth": true, "api_client_ip_diagnostic": true,
}

func (q *request) lockedOut(p *policy.Policy) bool {
	return p != nil && q.loadSettings().Locked != nil && !withoutSettings[p.Endpoint]
}

func (q *request) lockedNow(p *policy.Policy) bool {
	if p == nil || withoutSettings[p.Endpoint] {
		return false
	}
	s := q.g.settings.Load()
	if s.Locked == nil {
		return false
	}
	q.settings = s
	return true
}

func (q *request) lockedAnswer(p *policy.Policy) *response {
	q.locked = true
	checked := q.evaluateWith(p, nil)
	if checked != nil {
		return checked
	}
	if p.Endpoint == "oidc_login" {
		return q.redirect(q.scriptName + "/login?auto=0")
	}
	signedIn := false
	for _, c := range p.Checks {
		signedIn = signedIn || c == policy.Login
	}
	text := q.t(msgSetupLocked)
	if signedIn {
		text = i18n.Render(&i18n.Spec{ID: "Traefik Manager cannot read manager.yml, so nothing is shown or changed until the file is fixed or restored from a backup: %(reason)s",
			Params: []i18n.Param{{Key: "reason", Value: q.loadSettings().Locked.Error()}}}, q.g.catalogs.For(q.lang()))
	}
	if strings.HasPrefix(q.pathInfo, "/api/") || joinHeader(q.r.Header, "X-Requested-With") == "fetch" || isJSON(q.r.Header) {
		return q.jsonResponse(http.StatusServiceUnavailable, map[string]any{"ok": false, "error": text, "message": text, "code": "settings_unreadable"})
	}
	return &response{status: http.StatusServiceUnavailable, ctype: "text/plain; charset=utf-8", body: []byte(text)}
}
