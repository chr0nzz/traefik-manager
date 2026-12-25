package toolsapi

import (
	"crypto/md5"
	"encoding/hex"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/sendfile"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/version"
)

const (
	maxPassword = 1024
	maxPage     = 8 << 20
	badName     = "\":\" and line breaks are not allowed in usernames and realms"
	longSecret  = "the password is too long"
)

type API struct {
	AppDir string
	Random Random
	Now    func() time.Time
}

func (a *API) Handlers() map[string]gate.Handler {
	return map[string]gate.Handler{
		"api_htpasswd":             decided(a.htpasswd),
		"api_digestauth":           decided(a.digestauth),
		"api_client_ip_diagnostic": decided(a.clientIP),
		"api_docs":                 decided(a.docs),
		"openapi_yaml":             decided(a.openapi),
	}
}

type decided func(c *gate.Call) (gate.Reply, bool)

func (d decided) Prepare(*gate.Call) bool         { return true }
func (d decided) Limits(*gate.Call) []*gate.Limit { return nil }
func (d decided) Serve(c *gate.Call) gate.Reply   { return c.State.(gate.Reply) }

func (d decided) Decide(c *gate.Call) bool {
	r, ok := d(c)
	c.State = r
	return ok
}

func refuse(c *gate.Call, msg string) (gate.Reply, bool) {
	return gate.JSONReply(400, map[string]any{"ok": false, "error": c.T().Gettext(msg)}), true
}

func form(c *gate.Call) (flaskjson.Dict, bool) {
	body, ok := flaskjson.Read(c)
	if !ok {
		return flaskjson.Dict{}, false
	}
	return flaskjson.Object(c, body)
}

func name(d flaskjson.Dict, key string) (string, bool) {
	s, ok := d.Get(key, "").(string)
	return settings.PyStrip(s), ok
}

func password(d flaskjson.Dict) (string, bool) {
	v := d.Get("password", "")
	s, ok := v.(string)
	return s, ok || !settings.Truthy(v)
}

func splitsLine(s string) bool {
	return strings.ContainsAny(s, ":\n\r\v\f\x1c\x1d\x1e\u0085\u2028\u2029")
}

func (a *API) htpasswd(c *gate.Call) (gate.Reply, bool) {
	d, ok := form(c)
	if !ok {
		return gate.Reply{}, false
	}
	user, ok := name(d, "username")
	if !ok {
		return gate.Reply{}, c.RefuseField("username")
	}
	pass, ok := password(d)
	if user == "" || (ok && pass == "") {
		return refuse(c, "username and password required")
	}
	if !ok {
		return gate.Reply{}, c.RefuseField("password")
	}
	if splitsLine(user) {
		return refuse(c, badName)
	}
	if len(pass) > maxPassword {
		return refuse(c, longSecret)
	}
	r := a.Random
	if r == nil {
		r = CryptoRandom{}
	}
	return gate.JSONReply(200, map[string]any{"ok": true, "hash": user + ":" + apr1(pass, r.Salt())}), true
}

func (a *API) digestauth(c *gate.Call) (gate.Reply, bool) {
	d, ok := form(c)
	if !ok {
		return gate.Reply{}, false
	}
	user, ok := name(d, "username")
	realm, ok2 := name(d, "realm")
	if !ok {
		return gate.Reply{}, c.RefuseField("username")
	}
	if !ok2 {
		return gate.Reply{}, c.RefuseField("realm")
	}
	pass := d.Get("password", "")
	if user == "" || realm == "" || !settings.Truthy(pass) {
		return refuse(c, "username, realm and password required")
	}
	if splitsLine(user) || splitsLine(realm) {
		return refuse(c, badName)
	}
	sum := md5.Sum([]byte(user + ":" + realm + ":" + settings.PyStr(pass)))
	return gate.JSONReply(200, map[string]any{"ok": true, "hash": user + ":" + realm + ":" + hex.EncodeToString(sum[:])}), true
}

func (a *API) docs(c *gate.Call) (gate.Reply, bool) {
	f, err := sendfile.Open(filepath.Join(a.AppDir, "static", "api.html"), maxPage, "text/html; charset=utf-8")
	if err != nil {
		return gate.NotFound(), true
	}
	now := time.Now
	if a.Now != nil {
		now = a.Now
	}
	return sendfile.Answer(c.Request(), f, sendfile.NoMaxAge, now()), true
}

var specVersion = regexp.MustCompile(`(?m)^(\s*version:\s*).*$`)

func specWithVersion(raw []byte) []byte {
	text := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(string(raw))
	m := specVersion.FindStringSubmatchIndex(text)
	if m == nil {
		return []byte(text)
	}
	return []byte(text[:m[3]] + version.App + text[m[1]:])
}

func (a *API) openapi(c *gate.Call) (gate.Reply, bool) {
	raw, err := fileio.ReadRegular(filepath.Join(a.AppDir, "static", "openapi.yaml"), maxPage)
	if err != nil {
		return gate.NotFound(), true
	}
	return gate.Reply{Status: 200, Ctype: "application/yaml", Body: specWithVersion(raw)}, true
}
