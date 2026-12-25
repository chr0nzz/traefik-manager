package agentrole

import (
	"crypto/sha1"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	lapi "github.com/chr0nzz/traefik-manager/internal/crowdsec"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/version"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	lapiConnect    = 10
	lapiFileMax    = 4 << 20
	alertsFresh    = 5 * time.Second
	alertLimitMax  = 100000
	searchPerPage  = 20
	searchPerMax   = 200
	summaryRowsMax = 500
	staleHeaderMax = 1000
)

var alertFields = []string{"id", "uuid", "scenario", "scenario_version", "events_count", "capacity", "leakspeed", "simulated",
	"machine_id", "message", "start_at", "stop_at", "created_at", "source", "meta"}

type crowdsecArea interface {
	decisions(http.ResponseWriter, *call)
	add(http.ResponseWriter, *call)
	remove(http.ResponseWriter, *call)
	search(http.ResponseWriter, *call)
	alerts(http.ResponseWriter, *call)
	summary(http.ResponseWriter, *call)
}

type crowdsec struct {
	*App
	client *lapi.Client
	config lapi.Config
}

func newCrowdsec(a *App) crowdsecArea {
	files := reach.TLSFiles{CA: a.cfg.CrowdSecCACert}
	if a.cfg.CrowdSecClientCert != "" && a.cfg.CrowdSecClientKey != "" {
		if err := loadsPair(a.cfg.CrowdSecClientCert, a.cfg.CrowdSecClientKey); err != nil {
			a.log.Printf("crowdsec client certificate unusable, mTLS disabled: %v", err)
		} else {
			files.Cert, files.Key = a.cfg.CrowdSecClientCert, a.cfg.CrowdSecClientKey
		}
	}
	getenv := a.cfg.Getenv
	if files != (reach.TLSFiles{}) {
		getenv = withoutProxy(getenv)
	}
	read := a.cfg.CrowdSecReadTimeout
	return &crowdsec{
		App:    a,
		client: &lapi.Client{Reach: reach.NewClient(getenv), Store: lapi.NewMemory(), Agent: &lapi.AgentRules{UserAgent: version.AgentUserAgent()}},
		config: lapi.Config{
			URL: a.cfg.CrowdSecLAPIURL, Key: a.cfg.CrowdSecAPIKey, MachineID: a.cfg.CrowdSecMachineID, Password: a.cfg.CrowdSecMachinePassword, Files: files,
			Connect: time.Duration(min(read, lapiConnect)) * time.Second, Read: time.Duration(read) * time.Second, AlertLimit: int64(a.cfg.CrowdSecAlertLimit),
		},
	}
}

func loadsPair(certFile, keyFile string) error {
	cert, err := fileio.ReadRegular(certFile, lapiFileMax)
	if err != nil {
		return err
	}
	key, err := fileio.ReadRegular(keyFile, lapiFileMax)
	if err != nil {
		return err
	}
	_, err = tls.X509KeyPair(cert, key)
	return err
}

func withoutProxy(getenv func(string) string) func(string) string {
	return func(name string) string {
		if strings.HasSuffix(strings.ToUpper(name), "_PROXY") {
			return ""
		}
		return getenv(name)
	}
}

func (s *crowdsec) query(w http.ResponseWriter, c *call, change func(*lapi.Config)) *lapi.Query {
	if s.config.URL == "" {
		fail(w, http.StatusNotFound, "crowdsec_missing", nil, "CROWDSEC_LAPI_URL not configured")
		return nil
	}
	cfg := s.config
	if change != nil {
		change(&cfg)
	}
	return s.client.Query(c.Context(), cfg, s.log, s.log)
}

func lapiDown(w http.ResponseWriter, err error) {
	fail(w, http.StatusBadGateway, "crowdsec_unavailable", detail(err), "crowdsec unavailable: "+err.Error())
}

func (s *crowdsec) send(w http.ResponseWriter, v any) {
	b, err := lapi.AppendJSON(nil, v, true)
	if err != nil {
		s.log.Printf("crowdsec: the answer cannot be written: %v", err)
		fail(w, http.StatusInternalServerError, "internal_error", nil, "internal error")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(append(b, '\n'))
}

func identified(rows []any) []any {
	out := make([]any, 0, len(rows))
	for _, r := range rows {
		if id, ok := lapi.Integer(lapi.Field(r, "id")); ok && id.Sign() != 0 {
			out = append(out, r)
		}
	}
	return out
}

func staleText(s *lapi.Stale) string {
	if s == nil {
		return ""
	}
	return fmt.Sprintf("CrowdSec has not answered for %ds, so these decisions are the last ones read and may be out of date. %v", s.Age, s.Reason)
}

func markStale(w http.ResponseWriter, s *lapi.Stale) {
	if s == nil {
		return
	}
	text := strings.Map(func(r rune) rune {
		switch {
		case r < 0x20 || r == 0x7f:
			return ' '
		case r > 0x7e:
			return '?'
		}
		return r
	}, staleText(s))
	w.Header().Set("X-CS-Stale", text[:min(len(text), staleHeaderMax)])
}

func (s *crowdsec) decisions(w http.ResponseWriter, c *call) {
	q := s.query(w, c, nil)
	if q == nil {
		return
	}
	rows, stale, err := q.Decisions(c.URL.Query().Get("full") == "1")
	if err != nil {
		lapiDown(w, err)
		return
	}
	markStale(w, stale)
	s.send(w, identified(rows))
}

type decision struct {
	row                                  any
	origin, kind, value, scope, scenario string
}

func textOf(row any, name string) string {
	v, _ := lapi.Field(row, name).(string)
	return v
}

func readDecision(row any) decision {
	return decision{row: row, origin: strings.ToLower(strings.TrimSpace(textOf(row, "origin"))), kind: strings.ToLower(textOf(row, "type")),
		value: textOf(row, "value"), scope: textOf(row, "scope"), scenario: textOf(row, "scenario")}
}

func (d decision) subscribed() bool { return d.origin == "capi" || d.origin == "lists" }

func (d decision) from(wanted string) bool {
	switch wanted {
	case "":
		return true
	case "subscribed":
		return d.subscribed()
	case "own":
		return !d.subscribed()
	case "byhand":
		return d.origin == "cscli" || d.origin == "manual"
	}
	return d.origin == wanted
}

func (d decision) holds(term string) bool {
	return term == "" || strings.Contains(strings.ToLower(strings.Join([]string{d.value, d.scenario, d.origin, d.scope, d.kind}, " ")), term)
}

func within1(raw string, fallback, most int) int {
	if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= most {
		return n
	}
	return fallback
}

func (s *crowdsec) search(w http.ResponseWriter, c *call) {
	q := s.query(w, c, nil)
	if q == nil {
		return
	}
	all, stale, err := q.Decisions(false)
	if err != nil {
		lapiDown(w, err)
		return
	}
	args := c.URL.Query()
	arg := func(name string) string { return strings.TrimSpace(args.Get(name)) }
	origin, kind, term := strings.ToLower(arg("origin")), strings.ToLower(arg("type")), strings.ToLower(arg("q"))
	ip, scenario := arg("ip"), arg("scenario")
	var own, listed []any
	byOrigin, byKind := int64(0), int64(0)
	for _, row := range identified(all) {
		d := readDecision(row)
		if !d.holds(term) {
			continue
		}
		originOK, kindOK := d.from(origin), kind == "" || d.kind == kind
		if originOK {
			byOrigin++
		}
		if kindOK {
			byKind++
		}
		if !originOK || !kindOK || (ip != "" && d.value != ip) || (scenario != "" && d.scenario != scenario) {
			continue
		}
		if d.subscribed() {
			listed = append(listed, row)
		} else {
			own = append(own, row)
		}
	}
	lapi.ByNewest(own)
	lapi.ByNewest(listed)
	found := append(own, listed...)
	per := within1(args.Get("per"), searchPerPage, searchPerMax)
	pages := max(1, (len(found)+per-1)/per)
	page := min(within1(args.Get("page"), 1, int(^uint(0)>>1)), pages)
	from := min((page-1)*per, len(found))
	markStale(w, stale)
	s.send(w, yamlrt.Map{
		{Key: "rows", Value: found[from:min(from+per, len(found))]},
		{Key: "total", Value: int64(len(found))}, {Key: "page", Value: int64(page)}, {Key: "pages", Value: int64(pages)}, {Key: "per", Value: int64(per)},
		{Key: "facet_totals", Value: yamlrt.Map{{Key: "origin", Value: byOrigin}, {Key: "type", Value: byKind}}},
	})
}

func (s *crowdsec) limitFrom(c *call) func(*lapi.Config) {
	return func(cfg *lapi.Config) {
		cfg.Fresh = alertsFresh
		if n, err := strconv.Atoi(c.URL.Query().Get("limit")); err == nil && n >= 0 && n <= alertLimitMax {
			cfg.AlertLimit = int64(n)
		}
	}
}

func readAlerts(q *lapi.Query, full bool) (rows []any, capped bool, err error) {
	all, _, err := q.Alerts(full)
	if err != nil {
		return nil, false, err
	}
	rows = identified(all)
	if q.AlertLimit > 0 && int64(len(rows)) >= q.AlertLimit {
		return rows[:q.AlertLimit], true, nil
	}
	return rows, false, nil
}

func fromLists(alert any) bool {
	decisions, _ := lapi.Field(alert, "decisions").([]any)
	return len(decisions) > 0 && textOf(decisions[0], "origin") == "lists"
}

func (s *crowdsec) alerts(w http.ResponseWriter, c *call) {
	q := s.query(w, c, s.limitFrom(c))
	if q == nil {
		return
	}
	rows, capped, err := readAlerts(q, c.URL.Query().Get("full") == "1")
	if err != nil {
		lapiDown(w, err)
		return
	}
	w.Header().Set("X-CS-Alert-Limit", strconv.FormatInt(q.AlertLimit, 10))
	w.Header().Set("X-CS-Alert-Capped", map[bool]string{true: "1", false: "0"}[capped])
	s.send(w, slices.DeleteFunc(rows, fromLists))
}

func (s *crowdsec) add(w http.ResponseWriter, c *call) {
	q := s.query(w, c, nil)
	if q == nil {
		return
	}
	var body struct{ Value, Type, Duration, Reason string }
	if err := readJSON(c, &body); err != nil {
		fail(w, http.StatusBadRequest, "invalid_body", nil, "invalid request body")
		return
	}
	or := func(v, def string) string {
		if v = strings.TrimSpace(v); v == "" {
			return def
		}
		return v
	}
	value, kind := strings.TrimSpace(body.Value), or(body.Type, "ban")
	if value == "" {
		fail(w, http.StatusBadRequest, "ip_required", nil, "IP/Range is required")
		return
	}
	if kind != "ban" && kind != "captcha" && kind != "bypass" {
		fail(w, http.StatusBadRequest, "invalid_type", nil, "Invalid type")
		return
	}
	target, scope, known := lapi.BanTarget(value)
	if !known {
		fail(w, http.StatusBadRequest, "ban_value_invalid", nil, "Not an IP address or a range such as 203.0.113.0/24. Nothing was sent to CrowdSec")
		return
	}
	payload, err := json.Marshal(banAlert(target, scope, kind, or(body.Duration, "24h"), or(body.Reason, "manual ban from Traefik Manager"), time.Now()))
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid_body", nil, "invalid request body")
		return
	}
	resp, err := q.Ask(http.MethodPost, "/v1/alerts", payload, true)
	if err != nil {
		lapiDown(w, err)
		return
	}
	if resp.Status < 200 || resp.Status >= 300 {
		if !credentialsRefused(w, resp) {
			reason := lapiSaid(resp)
			fail(w, http.StatusBadGateway, "decision_add_failed", detail(reason), "failed to add decision: "+reason.Error())
		}
		return
	}
	q.ResetDecisions()
	q.ResetAlerts()
	if err := lapi.CheckWritten(resp); err != nil {
		lapiDown(w, err)
		return
	}
	reply(w, map[string]any{"ok": true})
}

func lapiSaid(resp *reach.Response) error {
	return fmt.Errorf("LAPI %d: %s", resp.Status, lapi.ErrorText(resp))
}

func credentialsRefused(w http.ResponseWriter, resp *reach.Response) bool {
	if resp.Status != http.StatusUnauthorized && resp.Status != http.StatusForbidden {
		return false
	}
	fail(w, http.StatusBadGateway, "crowdsec_refused", map[string]any{"status": resp.Status}, fmt.Sprintf("CrowdSec refused the credentials of this agent (HTTP %d). To add and remove bans, set CROWDSEC_MACHINE_ID and CROWDSEC_MACHINE_PASSWORD on the agent, or a client certificate CrowdSec accepts for machines", resp.Status))
	return true
}

func banAlert(value, scope, kind, duration, reason string, at time.Time) any {
	now := at.UTC().Format("2006-01-02T15:04:05Z")
	return []map[string]any{{
		"capacity": 0,
		"decisions": []map[string]any{{
			"duration": duration, "origin": "manual", "scenario": reason, "scope": scope, "type": kind, "value": value, "simulated": false,
		}},
		"events": []any{}, "events_count": 1, "labels": nil, "leakspeed": "0",
		"message": reason, "scenario": reason, "scenario_hash": "", "scenario_version": "", "simulated": false,
		"source": map[string]any{"ip": value, "scope": scope, "value": value}, "start_at": now, "stop_at": now,
	}}
}

func validDecisionID(id string) bool {
	if id == "" || len(id) > 19 || id[0] == '0' {
		return false
	}
	return strings.Trim(id, "0123456789") == ""
}

func (s *crowdsec) remove(w http.ResponseWriter, c *call) {
	if !validDecisionID(c.Arg) {
		fail(w, http.StatusBadRequest, "invalid_decision_id", nil, "decision id must be a positive whole number")
		return
	}
	q := s.query(w, c, nil)
	if q == nil {
		return
	}
	body, err := io.ReadAll(c.Body)
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid_body", nil, "invalid request body")
		return
	}
	resp, err := q.Ask(http.MethodDelete, "/v1/decisions/"+c.Arg, body, true)
	q.ResetDecisions()
	if err != nil {
		lapiDown(w, err)
		return
	}
	if resp.Status < 200 || resp.Status >= 300 {
		if !credentialsRefused(w, resp) {
			reason := lapiSaid(resp)
			fail(w, http.StatusBadGateway, "decision_delete_failed", detail(reason), "failed to delete decision: "+reason.Error())
		}
		return
	}
	if err := lapi.CheckWritten(resp); err != nil {
		lapiDown(w, err)
		return
	}
	out := map[string]json.RawMessage{}
	if json.Unmarshal(resp.Body, &out) != nil || out == nil {
		out = map[string]json.RawMessage{}
	}
	out["ok"] = json.RawMessage("true")
	reply(w, out)
}

func counted(m map[string]int64) yamlrt.Map {
	out := make(yamlrt.Map, 0, len(m))
	for k, n := range m {
		out = append(out, yamlrt.Item{Key: k, Value: n})
	}
	return out
}

func decisionBlock(rows []any, stale string, err error) (yamlrt.Map, map[string]bool) {
	origins, kinds, handled := map[string]int64{}, map[string]int64{}, map[string]bool{}
	var own, listed, wide int64
	byHand := []any{}
	for _, row := range rows {
		d := readDecision(row)
		origins[d.origin]++
		kinds[d.kind]++
		if d.subscribed() {
			listed++
		} else {
			own++
			if d.origin != "crowdsec" {
				byHand = append(byHand, row)
			}
		}
		if d.scope != "Ip" {
			wide++
		}
		if d.scope == "Ip" || d.scope == "Range" {
			handled[d.value] = true
		}
	}
	lapi.ByNewest(byHand)
	shown := min(len(byHand), summaryRowsMax)
	problem := ""
	if err != nil {
		problem = err.Error()
	}
	return yamlrt.Map{
		{Key: "ok", Value: err == nil}, {Key: "error", Value: problem}, {Key: "stale", Value: stale}, {Key: "total", Value: int64(len(rows))},
		{Key: "own", Value: own}, {Key: "subscribed", Value: listed}, {Key: "wide", Value: wide}, {Key: "origins", Value: counted(origins)},
		{Key: "types", Value: counted(kinds)}, {Key: "rows", Value: byHand[:shown]}, {Key: "rows_more", Value: int64(len(byHand) - shown)},
	}, handled
}

func alertSummary(alert any, handled map[string]bool, known bool) yamlrt.Map {
	out := yamlrt.Map{}
	m, _ := alert.(yamlrt.Map)
	for _, name := range alertFields {
		if v, ok := m.Get(name); ok {
			out = append(out, yamlrt.Item{Key: name, Value: v})
		}
	}
	if known {
		source := lapi.Field(alert, "source")
		at := textOf(source, "ip")
		if at == "" {
			at = textOf(source, "value")
		}
		out = append(out, yamlrt.Item{Key: "handled", Value: handled[at]})
	}
	return out
}

func alertBlock(rows []any, capped bool, limit int64, err error, handled map[string]bool, known bool) yamlrt.Map {
	problem, status := "", int64(http.StatusOK)
	if err != nil {
		problem, status = err.Error(), 0
		var down *lapi.Unavailable
		if errors.As(err, &down) {
			status = int64(down.Status)
		}
	}
	short := make([]any, 0, len(rows))
	for _, a := range rows {
		short = append(short, alertSummary(a, handled, known))
	}
	return yamlrt.Map{{Key: "ok", Value: err == nil}, {Key: "error", Value: problem}, {Key: "status", Value: status},
		{Key: "limit", Value: limit}, {Key: "capped", Value: capped}, {Key: "rows", Value: short}}
}

func idsOf(rows []any) string {
	ids := make([]*big.Int, 0, len(rows))
	for _, r := range rows {
		if id, ok := lapi.Integer(lapi.Field(r, "id")); ok {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].Cmp(ids[j]) < 0 })
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return strings.Join(out, ",")
}

func summaryVersion(decisions, alerts []any, decisionsOK, alertsOK bool) string {
	bit := map[bool]string{true: "1", false: "0"}
	sum := sha1.Sum([]byte(idsOf(decisions) + "|" + idsOf(alerts) + "|" + bit[decisionsOK] + bit[alertsOK]))
	return hex.EncodeToString(sum[:])[:16]
}

func (s *crowdsec) summary(w http.ResponseWriter, c *call) {
	q := s.query(w, c, nil)
	if q == nil {
		return
	}
	args := c.URL.Query()
	full := slices.Contains([]string{"1", "true", "yes"}, strings.ToLower(strings.TrimSpace(args.Get("full"))))
	rows, stale, problem := q.Decisions(full)
	rows = identified(rows)
	block, handled := decisionBlock(rows, staleText(stale), problem)
	aq := s.query(w, c, s.limitFrom(c))
	alerts, capped, refused := readAlerts(aq, full)
	version := summaryVersion(rows, alerts, problem == nil, refused == nil)
	if v := strings.TrimSpace(args.Get("version")); v == version {
		s.send(w, yamlrt.Map{{Key: "version", Value: version}, {Key: "unchanged", Value: true}})
		return
	}
	s.send(w, yamlrt.Map{{Key: "version", Value: version}, {Key: "decisions", Value: block},
		{Key: "alerts", Value: alertBlock(alerts, capped, aq.AlertLimit, refused, handled, problem == nil)}})
}
