package agentcfg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/pyjson"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	Timeout     = 15 * time.Second
	configsPath = "/api/configs"

	maxErrorBody = 64 << 10
)

type Agent struct {
	ID     string
	Name   string
	URL    string
	APIKey string
	Strong bool

	CertResolver string
}

func From(a *agentstore.Agent) *Agent {
	return &Agent{ID: a.Text("id"), Name: a.Text("name"), URL: a.Text("url"), APIKey: a.Text("api_key"), Strong: a.Text(agentstore.Link) == agentstore.LinkStrong,
		CertResolver: a.Text("cert_resolver")}
}

func (ag *Agent) Request(method, path string, body []byte) *reach.Request {
	h := map[string]string{"X-Api-Key": settings.PyStrip(ag.APIKey)}
	if body != nil {
		h["Content-Type"] = "application/json"
	}
	return &reach.Request{Method: method, URL: ag.URL + path, Header: h, Body: body, Timeout: Timeout, Open: true, Strong: ag.Strong}
}

func Usable(url string) bool { return reach.Usable(url + configsPath) }

type Client struct {
	Reach *reach.Client
	Agent *Agent
}

func DecodeJSON(raw []byte) (any, bool) {
	v, err := pyjson.Loads(raw)
	return v, err == nil
}

func jsonTokens(raw []byte, room int) int {
	dec := json.NewDecoder(bytes.NewReader(raw))
	n := 0
	for {
		if _, err := dec.Token(); err != nil || n > room {
			return n
		}
		n++
	}
}

func Charge(budget *routes.Budget, body []byte) bool {
	return routes.ChargeText(budget, len(body)) && routes.ChargeValues(budget, jsonTokens(body, routes.ValueRoom(budget)))
}

type Listing struct {
	Unseen        []string
	Files         [][2]string
	Single, Known bool
	Gone          bool
	Why           any
}

const (
	codeGone   = "config_path_not_found"
	codeSingle = "single_config_file"
)

func errorCode(body []byte) string {
	var b struct{ Code string }
	if len(body) > maxErrorBody || json.Unmarshal(body, &b) != nil {
		return ""
	}
	return b.Code
}

func parseListing(raw []byte, budget *routes.Budget) (l Listing, ok bool) {
	if !Charge(budget, raw) {
		return l, false
	}
	v, ok := DecodeJSON(raw)
	if !ok {
		return l, false
	}
	top, isMap := v.(yamlrt.Map)
	if !isMap {
		return l, false
	}
	if s, has := top.Get("single"); has {
		l.Single, l.Known = s.(bool)
	}
	for _, u := range unreadableIn(top) {
		l.Unseen = append(l.Unseen, u.Name)
	}
	fv, _ := top.Get("files")
	if !settings.Truthy(fv) {
		return l, true
	}
	list, isList := fv.([]any)
	if !isList {
		return l, false
	}
	for _, item := range list {
		m, isMap := item.(yamlrt.Map)
		if !isMap {
			continue
		}
		nv, _ := m.Get("name")
		cv, _ := m.Get("content")
		name, ok1 := nv.(string)
		content, ok2 := cv.(string)
		if !ok1 || !ok2 {
			return l, false
		}
		l.Files = append(l.Files, [2]string{name, content})
	}
	return l, true
}

func Listed(raw []byte, budget *routes.Budget) (Listing, bool) { return parseListing(raw, budget) }

func Texts(raw []byte, budget *routes.Budget) ([][2]string, bool) {
	l, ok := parseListing(raw, budget)
	return l.Files, ok
}

func (cl Client) List(ctx context.Context, budget *routes.Budget) (Listing, bool) {
	if cl.Reach == nil {
		return Listing{}, false
	}
	resp, err := cl.Reach.Send(ctx, cl.Agent.Request("GET", configsPath, nil))
	if err != nil || resp.Status >= 300 {
		return Listing{Gone: err == nil && resp.Status == 404 && errorCode(resp.Body) == codeGone, Why: Failure(cl.Agent, resp, err)}, false
	}
	l, ok := parseListing(resp.Body, budget)
	l.Why = NotUsable
	return l, ok
}

func (cl Client) Load(ctx context.Context, budget *routes.Budget) (*routes.AgentConfigs, bool) {
	l, ok := cl.List(ctx, budget)
	if !ok {
		return nil, false
	}
	return l.Load(ctx, budget)
}

func (l Listing) Load(ctx context.Context, budget *routes.Budget) (*routes.AgentConfigs, bool) {
	out := &routes.AgentConfigs{Single: l.Single, SingleKnown: l.Known, Unseen: l.Unseen}
	for _, f := range l.Files {
		loaded, err := routes.ListAgentFile(ctx, budget, f[0], f[1])
		if err != nil {
			if ctx.Err() != nil {
				return nil, false
			}
			loaded = routes.OddAgentFile(f[0], f[1])
		}
		out.Files = append(out.Files, loaded)
	}
	return out, true
}

func (cl Client) Unchanged(ctx context.Context, budget *routes.Budget, writes []routes.AgentWrite) bool {
	l, ok := cl.List(ctx, budget)
	if !ok {
		return false
	}
	for _, w := range writes {
		found, now := false, ""
		for _, f := range l.Files {
			if f[0] == w.Name {
				found, now = true, f[1]
			}
		}
		if found && (w.Base == nil || now != *w.Base) {
			return false
		}
		if !found && (w.Base != nil || len(l.Files) > 0 && l.Known && l.Single || len(l.Files) == 1 && !l.Known) {
			return false
		}
	}
	return true
}

type RedirectError struct {
	Status int
	T      *i18n.Translations
}

func (e *RedirectError) Error() string { return i18n.Render(RedirectSpec(e.Status), e.T) }

const redirectText = "The agent URL answers with a redirect (HTTP %(status)s). Set it to the final URL, for example https:// instead of http://"

func RedirectSpec(status int) *i18n.Spec {
	return &i18n.Spec{ID: redirectText,
		Params: []i18n.Param{{Key: "status", Value: int64(status)}}}
}

type OtherFileError struct{ Text string }

func (e *OtherFileError) Error() string { return e.Text }

func (cl Client) RefusesOtherFiles(ctx context.Context) bool {
	resp, err := cl.Reach.Send(ctx, &reach.Request{Method: "GET", URL: cl.Agent.URL + "/health", Timeout: Timeout, Open: true})
	if err != nil || resp.Status != 200 {
		return false
	}
	var b struct{ Version string }
	if len(resp.Body) > maxErrorBody || json.Unmarshal(resp.Body, &b) != nil {
		return false
	}
	return versionFrom(b.Version, refusesSince)
}

var refusesSince = [3]int{1, 17, 1}

func versionFrom(v string, want [3]int) bool {
	v, _, _ = strings.Cut(strings.TrimPrefix(v, "v"), "-")
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return false
		}
		if n != want[i] {
			return n > want[i]
		}
	}
	return true
}

func (cl Client) Write(ctx context.Context, w routes.AgentWrite, t *i18n.Translations) error {
	body := []byte(`{"name": ` + notify.PyJSONDump(w.Name) + `, "content": ` + notify.PyJSONDump(w.Content) + `}`)
	resp, err := cl.Reach.Send(context.WithoutCancel(ctx), cl.Agent.Request("POST", configsPath, body))
	if err != nil {
		return err
	}
	if resp.Status >= 300 && resp.Status < 400 {
		return &RedirectError{Status: resp.Status, T: t}
	}
	if resp.Status >= 400 && resp.Status < 600 {
		kind := "Client"
		if resp.Status >= 500 {
			kind = "Server"
		}
		text := strings.Join([]string{strconv.Itoa(resp.Status), " ", kind, " Error: ", resp.Reason, " for url: ", resp.URL}, "")
		if code := errorCode(resp.Body); resp.Status == 404 && code == codeGone || resp.Status == 409 && code == codeSingle {
			return &OtherFileError{Text: text}
		}
		return errors.New(text)
	}
	return nil
}

type PartialError struct {
	Saved, Failed string
	Cause         error
}

func (e *PartialError) Error() string {
	return e.Saved + " was saved, " + e.Failed + " was not: " + e.Cause.Error()
}

func (cl Client) WriteAll(ctx context.Context, budget *routes.Budget, writes []routes.AgentWrite, t *i18n.Translations) error {
	for i, w := range writes {
		err := error(nil)
		if i > 0 && !cl.Unchanged(context.WithoutCancel(ctx), budget, writes[i:i+1]) {
			err = errors.New("the file changed or could not be read again")
		}
		if err == nil {
			err = cl.Write(ctx, w, t)
		}
		if err == nil {
			continue
		}
		if i > 0 {
			return &PartialError{Saved: writes[i-1].Name, Failed: w.Name, Cause: err}
		}
		return err
	}
	return nil
}
