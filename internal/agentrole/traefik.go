package agentrole

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/version"
)

const (
	traefikTime     = 12 * time.Second
	traefikPageSize = 1000
	traefikMaxPages = 50
	traefikMaxBytes = 32 << 20
)

type traefikArea interface {
	overview(http.ResponseWriter, *call)
	version(http.ResponseWriter, *call)
	entryPoints(http.ResponseWriter, *call)
	router(http.ResponseWriter, *call)
	routers(http.ResponseWriter, *call)
	services(http.ResponseWriter, *call)
	middlewares(http.ResponseWriter, *call)
	list(ctx context.Context, path string) (json.RawMessage, error)
	running(ctx context.Context) string
}

type traefik struct {
	*App
	client  *reach.Client
	limit   time.Duration
	maxBody int64
}

func newTraefik(a *App) traefikArea {
	direct := reach.NewClient(func(string) string { return "" })
	return &traefik{App: a, client: direct, limit: traefikTime, maxBody: traefikMaxBytes}
}

var (
	errRedirect     = errors.New("redirect not followed")
	errNotAList     = errors.New("the answer is not a list")
	errTooManyPages = fmt.Errorf("more than %d pages", traefikMaxPages)
)

type addressError struct{ text string }

func (e *addressError) Error() string { return e.text }

type statusError struct{ answer *reach.Response }

func (e *statusError) Error() string {
	return "traefik returned status " + strconv.Itoa(e.answer.Status)
}

func withoutAddress(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err
	}
	return err
}

func hiddenLogin(address string) string {
	if !strings.Contains(address, "@") {
		return address
	}
	return pyurl.ForLog(address)
}

func movedElsewhere(r *reach.Response) bool {
	switch r.Status {
	case 301, 302, 303, 307, 308:
		return r.Location != ""
	}
	return false
}

func checkJSON(body []byte) error {
	var value json.RawMessage
	if err := json.Unmarshal(body, &value); err != nil {
		return fmt.Errorf("the answer is not JSON (%w)", err)
	}
	return nil
}

func (s *traefik) headers() map[string]string {
	h := map[string]string{"User-Agent": version.AgentUserAgent()}
	if user, password := s.cfg.TraefikAPIUser, s.cfg.TraefikAPIPassword; user != "" && password != "" {
		h["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
	}
	return h
}

func (s *traefik) send(ctx context.Context, target string) (*reach.Response, error) {
	if _, err := http.NewRequest(http.MethodGet, target, nil); err != nil {
		if strings.Contains(s.cfg.TraefikAPIURL, "@") {
			return nil, &addressError{"the address is not valid"}
		}
		return nil, &addressError{withoutAddress(err).Error()}
	}
	resp, err := s.client.Send(ctx, &reach.Request{Method: http.MethodGet, URL: target, Header: s.headers(), Open: true,
		Insecure: s.cfg.TraefikInsecureSkipVerify, Connect: s.limit, Timeout: s.limit + time.Second, Total: s.limit, MaxBody: s.maxBody})
	switch {
	case err != nil:
		return nil, errors.New(reach.FailureText(withoutAddress(err), target, i18n.Null))
	case movedElsewhere(resp):
		return nil, errRedirect
	case resp.Status == http.StatusOK:
		return resp, checkJSON(resp.Body)
	}
	return resp, nil
}

func (s *traefik) ask(ctx context.Context, path string) (*reach.Response, error) {
	resp, err := s.send(ctx, strings.TrimRight(s.cfg.TraefikAPIURL, "/")+path)
	if err == nil && resp.Status != http.StatusOK {
		err = &statusError{resp}
	}
	if err != nil {
		s.debugf("traefik %s failed: %v", path, err)
		return nil, err
	}
	return resp, nil
}

func (s *traefik) list(ctx context.Context, path string) (json.RawMessage, error) {
	all := []json.RawMessage{}
	left := s.maxBody
	page, target := 1, path+"?per_page="+strconv.Itoa(traefikPageSize)
	for n := 1; ; n++ {
		var rows []json.RawMessage
		resp, err := s.ask(ctx, target)
		if err == nil && json.Unmarshal(resp.Body, &rows) != nil {
			err = errNotAList
		}
		if err == nil {
			if left -= int64(len(resp.Body)); left < 0 {
				err = reach.ErrTooLarge
			}
		}
		if page == 1 && resp != nil && (err == errNotAList || rows == nil && err == nil) {
			return resp.Body, nil
		}
		if err != nil {
			if page > 1 {
				err = fmt.Errorf("page %d of %s: %w", page, path, err)
			}
			return nil, err
		}
		all = append(all, rows...)
		next, _ := strconv.Atoi(resp.Header.Get("X-Next-Page"))
		if len(rows) == 0 || next <= page {
			break
		}
		if n == traefikMaxPages {
			s.debugf("traefik %s: %v", path, errTooManyPages)
			body, _ := json.Marshal(all)
			return body, errTooManyPages
		}
		page = next
		target = path + "?per_page=" + strconv.Itoa(traefikPageSize) + "&page=" + strconv.Itoa(page)
	}
	return json.Marshal(all)
}

func (s *traefik) unavailable(w http.ResponseWriter, err error) {
	var address *addressError
	if errors.As(err, &address) {
		fail(w, http.StatusInternalServerError, "proxy_error", detail(err), "proxy error: "+err.Error())
		return
	}
	fail(w, http.StatusBadGateway, "traefik_unavailable", detail(err), "traefik unavailable: "+err.Error())
}

func passOn(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(body)
}

func (s *traefik) answer(w http.ResponseWriter, body []byte, err error) {
	if status, ok := err.(*statusError); ok && status.answer.Status != http.StatusUnauthorized {
		passOn(w, status.answer.Status, status.answer.Body)
		return
	}
	if body == nil {
		s.unavailable(w, err)
		return
	}
	passOn(w, http.StatusOK, body)
}

func (s *traefik) pass(w http.ResponseWriter, c *call, path string) {
	resp, err := s.ask(c.Context(), path)
	if err != nil {
		s.answer(w, nil, err)
		return
	}
	s.answer(w, resp.Body, nil)
}

func (s *traefik) overview(w http.ResponseWriter, c *call) { s.pass(w, c, "/api/overview") }

func (s *traefik) running(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, routes.VersionWait)
	defer cancel()
	resp, err := s.ask(ctx, "/api/version")
	if err != nil {
		return ""
	}
	var body struct{ Version string }
	json.Unmarshal(resp.Body, &body)
	return body.Version
}

func (s *traefik) version(w http.ResponseWriter, c *call) { s.pass(w, c, "/api/version") }

func (s *traefik) entryPoints(w http.ResponseWriter, c *call) {
	body, err := s.list(c.Context(), "/api/entrypoints")
	s.answer(w, body, err)
}

func (s *traefik) router(w http.ResponseWriter, c *call) {
	proto, name, _ := strings.Cut(c.Arg, "/")
	switch name {
	case "":
		fail(w, http.StatusBadRequest, "router_name_required", nil, "router name is required")
		return
	case ".", "..":
		fail(w, http.StatusBadRequest, "router_name_invalid", nil, "invalid router name")
		return
	}
	if proto = strings.ToLower(proto); proto != "tcp" && proto != "udp" {
		proto = "http"
	}
	s.pass(w, c, "/api/"+proto+"/routers/"+pyurl.Quote(name))
}

type listed struct {
	rows json.RawMessage
	err  error
}

func (s *traefik) rows(ctx context.Context, path string) listed {
	body, err := s.list(ctx, path)
	if body == nil || bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
		body = json.RawMessage("[]")
	}
	return listed{body, err}
}

func (s *traefik) noList(w http.ResponseWriter, err error) bool {
	if err == nil || err == errTooManyPages {
		return false
	}
	address := hiddenLogin(s.cfg.TraefikAPIURL)
	params := detail(err)
	params["url"] = address
	fail(w, http.StatusBadGateway, "traefik_unavailable_at", params, "traefik unavailable at "+address+": "+err.Error())
	return true
}

func (s *traefik) three(ctx context.Context, kind string) (http, tcp, udp listed) {
	var wg sync.WaitGroup
	for proto, into := range map[string]*listed{"http": &http, "tcp": &tcp, "udp": &udp} {
		wg.Go(func() { *into = s.rows(ctx, "/api/"+proto+"/"+kind) })
	}
	wg.Wait()
	return
}

func (s *traefik) routers(w http.ResponseWriter, c *call) {
	web, tcp, udp := s.three(c.Context(), "routers")
	if s.noList(w, web.err) {
		return
	}
	out := map[string]any{"http": web.rows, "tcp": tcp.rows, "udp": udp.rows, "complete": web.err == nil && tcp.err == nil && udp.err == nil}
	if tcp.err != nil {
		out["tcp_error"] = tcp.err.Error()
	}
	if udp.err != nil {
		out["udp_error"] = udp.err.Error()
	}
	reply(w, out)
}

func (s *traefik) services(w http.ResponseWriter, c *call) {
	web, tcp, udp := s.three(c.Context(), "services")
	if s.noList(w, web.err) {
		return
	}
	reply(w, map[string]any{"http": web.rows, "tcp": tcp.rows, "udp": udp.rows, "complete": web.err == nil && tcp.err == nil && udp.err == nil})
}

func (s *traefik) middlewares(w http.ResponseWriter, c *call) {
	web := s.rows(c.Context(), "/api/http/middlewares")
	if s.noList(w, web.err) {
		return
	}
	tcp := s.rows(c.Context(), "/api/tcp/middlewares")
	reply(w, map[string]any{"http": web.rows, "tcp": tcp.rows, "complete": web.err == nil && tcp.err == nil})
}
