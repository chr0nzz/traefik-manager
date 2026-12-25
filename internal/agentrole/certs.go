package agentrole

import (
	"bytes"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/acmestore"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
)

const (
	storeAttempts = 3
	noStoreText   = "ACME_JSON_PATH is not set on this agent"
	needsRestart  = "no RESTART_METHOD is configured on this agent, and Traefik only reads acme.json at startup"
)

type certsArea interface {
	list(http.ResponseWriter, *call)
	status(http.ResponseWriter, *call)
	remove(http.ResponseWriter, *call)
}

type certs struct {
	*App
	store *acmestore.Store
}

func newCerts(a *App) certsArea {
	return &certs{App: a, store: &acmestore.Store{BackupDir: filepath.Join(a.cfg.BackupDir, "backups"), Zone: time.UTC, Warn: a.log, Error: a.log}}
}

func (s *certs) lock() func() { return fileio.Lock(filepath.Join(s.cfg.BackupDir, ".acme-store")) }

func readStore(path string) ([]byte, error) { return fileio.ReadRegular(path, acmestore.MaxStoreBytes) }

type storedCert struct {
	Resolver string   `json:"resolver"`
	Main     string   `json:"main"`
	Sans     []string `json:"sans"`
	NotAfter *string  `json:"not_after"`
	Source   string   `json:"source"`
}

func expiryOf(encoded string) *string {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil
	}
	until := cert.NotAfter.UTC().Format("2006-01-02T15:04:05Z")
	return &until
}

func storedCerts(store map[string]any, source string) []storedCert {
	var out []storedCert
	for _, resolver := range slices.Sorted(maps.Keys(store)) {
		section, _ := store[resolver].(map[string]any)
		entries, _ := section["Certificates"].([]any)
		if entries == nil {
			entries, _ = section["certificates"].([]any)
		}
		for _, entry := range entries {
			cert, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			domain, _ := cert["domain"].(map[string]any)
			encoded, _ := cert["certificate"].(string)
			row := storedCert{Resolver: resolver, Sans: []string{}, NotAfter: expiryOf(encoded), Source: source}
			row.Main, _ = domain["main"].(string)
			names, _ := domain["sans"].([]any)
			for _, name := range names {
				if text, ok := name.(string); ok {
					row.Sans = append(row.Sans, text)
				}
			}
			out = append(out, row)
		}
	}
	return out
}

func (s *certs) list(w http.ResponseWriter, c *call) {
	paths := s.stores()
	if len(paths) == 0 {
		reply(w, map[string]any{"certs": []any{}, "error": "ACME_JSON_PATH not configured", "code": "acme_path_missing"})
		return
	}
	found, problems := []storedCert{}, []string{}
	for _, path := range paths {
		name := filepath.Base(path)
		raw, err := readStore(path)
		var store map[string]any
		switch {
		case errors.Is(err, fs.ErrPermission):
			problems = append(problems, "Permission denied reading "+path+". Run the agent as the user that owns it, do not chmod it.")
		case errors.Is(err, fileio.ErrTooLarge):
			problems = append(problems, name+" is too large")
		case err != nil:
			problems = append(problems, "acme.json not found at "+path)
		case len(bytes.TrimSpace(raw)) == 0:
		case json.Unmarshal(raw, &store) != nil:
			problems = append(problems, "failed to parse "+name)
		default:
			found = append(found, storedCerts(store, name)...)
		}
	}
	out := map[string]any{"certs": found}
	if len(found) == 0 && len(problems) > 0 {
		out["error"] = strings.Join(problems, " | ")
	}
	reply(w, out)
}

func (s *certs) status(w http.ResponseWriter, c *call) {
	paths, writable := s.stores(), []string{}
	for _, path := range paths {
		if acmestore.Writable(path) {
			writable = append(writable, path)
		}
	}
	restart := s.restart.configured()
	all := len(paths) > 0 && len(writable) == len(paths)
	reason, code, method := "", "", ""
	switch {
	case len(paths) == 0:
		reason, code = noStoreText, "acme_path_missing"
	case !all:
		reason, code = "acme.json is mounted read only on this agent", "acme_read_only"
	case !restart:
		reason, code = needsRestart, "acme_needs_restart"
	}
	if restart {
		method = s.cfg.RestartMethod
	}
	reply(w, map[string]any{"available": all && restart, "writable": all, "restart_method": method, "reason": reason, "reason_code": code, "paths": writable})
}

func failText(w http.ResponseWriter, status int, text string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": text})
}

func changedMeanwhile(err error) bool {
	var e *acmestore.Error
	return errors.As(err, &e) && e.Status == http.StatusConflict
}

func storeStatus(err error) int {
	if changedMeanwhile(err) {
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}

type removal struct {
	path  string
	raw   []byte
	body  []byte
	count int
}

func planRemoval(path string, wanted []acmestore.Wanted) (*removal, error) {
	name := filepath.Base(path)
	raw, err := readStore(path)
	if err != nil {
		return nil, fmt.Errorf("could not read %s: %w", name, err)
	}
	plan := &removal{path: path, raw: raw}
	if len(bytes.TrimSpace(raw)) == 0 {
		return plan, nil
	}
	var sections map[string]json.RawMessage
	if err := json.Unmarshal(raw, &sections); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON, nothing was changed: %w", name, err)
	}
	if sections == nil {
		return plan, nil
	}
	plan.count, plan.body, err = acmestore.Plan(path, wanted, raw)
	return plan, err
}

func (s *certs) commit(p *removal, key string) (string, error) {
	if err := os.MkdirAll(s.store.BackupDir, 0o750); err != nil {
		return "", err
	}
	return s.store.Commit(pypath.Realpath(p.path), p.raw, p.body, key)
}

func (s *certs) apply(p *removal, key string, wanted []acmestore.Wanted) (int, string, error) {
	for attempt := 1; ; attempt++ {
		if p.count == 0 {
			return 0, "", nil
		}
		saved, err := s.commit(p, key)
		if err == nil {
			return p.count, filepath.Base(saved), nil
		}
		if !changedMeanwhile(err) || attempt == storeAttempts {
			return 0, "", err
		}
		if p, err = planRemoval(p.path, wanted); err != nil {
			return 0, "", err
		}
	}
}

func (s *certs) remove(w http.ResponseWriter, c *call) {
	var body struct {
		Certs []struct {
			Resolver string `json:"resolver"`
			Main     string `json:"main"`
		} `json:"certs"`
	}
	if readJSON(c, &body) != nil || len(body.Certs) == 0 {
		fail(w, http.StatusBadRequest, "nothing_selected", nil, "nothing was selected")
		return
	}
	paths := s.stores()
	if len(paths) == 0 {
		fail(w, http.StatusForbidden, "acme_path_missing", nil, noStoreText)
		return
	}
	if !s.restart.configured() {
		fail(w, http.StatusForbidden, "acme_needs_restart", nil, needsRestart)
		return
	}
	var wanted []acmestore.Wanted
	for _, cert := range body.Certs {
		if cert.Main != "" {
			wanted = append(wanted, acmestore.Wanted{Resolver: cert.Resolver, Main: cert.Main})
		}
	}
	settle, ok := s.restart.reserve(w, c)
	if !ok {
		return
	}
	restarted := false
	defer func() { settle(restarted) }()
	defer s.lock()()
	for _, path := range paths {
		if !acmestore.Writable(path) {
			name := filepath.Base(path)
			fail(w, http.StatusForbidden, "read_only_not_changed", map[string]any{"file": name}, name+" is mounted read only on this agent, nothing was changed")
			return
		}
	}
	var plans []*removal
	for _, path := range paths {
		plan, err := planRemoval(path, wanted)
		if err != nil {
			failText(w, http.StatusInternalServerError, err.Error())
			return
		}
		if plan.count > 0 {
			plans = append(plans, plan)
		}
	}
	keys := acmestore.BackupKeys(paths)
	removed, backup := 0, ""
	for _, plan := range plans {
		count, saved, err := s.apply(plan, keys[plan.path], wanted)
		if err != nil && removed > 0 {
			name := filepath.Base(plan.path)
			restarted = s.restart.afterCertChange(c)
			text := fmt.Sprintf("removed %d certificate(s), then stopped at %s: %v", removed, name, err)
			s.failed("certs", "%s", text)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": text, "code": "certs_partial",
				"params": map[string]any{"removed": removed, "file": name, "detail": err.Error()}, "removed": removed, "partial": true, "backup": backup, "restarted": restarted})
			return
		}
		if err != nil {
			failText(w, storeStatus(err), err.Error())
			return
		}
		if removed += count; saved != "" {
			backup = saved
		}
	}
	if removed == 0 {
		fail(w, http.StatusNotFound, "no_matching_cert", nil, "no matching certificate was found")
		return
	}
	restarted = s.restart.afterCertChange(c)
	reply(w, map[string]any{"ok": true, "removed": removed, "backup": backup, "restarted": restarted})
}

func validStore(name string, data []byte) bool {
	trimmed := bytes.TrimSpace(data)
	return len(trimmed) == 0 || json.Valid(trimmed) && acmestore.Check(name, trimmed) == nil
}

func (s *certs) restoreStore(w http.ResponseWriter, c *call, path string, data []byte) {
	name := filepath.Base(path)
	if !s.restart.configured() {
		fail(w, http.StatusForbidden, "acme_needs_restart", nil, needsRestart)
		return
	}
	if !validStore(name, data) {
		fail(w, http.StatusBadRequest, "backup_not_json", nil, "this backup is not valid JSON, nothing was restored")
		return
	}
	settle, ok := s.restart.reserve(w, c)
	if !ok {
		return
	}
	restarted := false
	defer func() { settle(restarted) }()
	defer s.lock()()
	if !acmestore.Writable(path) {
		fail(w, http.StatusForbidden, "read_only_not_restored", map[string]any{"file": name}, name+" is mounted read only on this agent, nothing was restored")
		return
	}
	current, err := readStore(path)
	if err != nil {
		fail(w, http.StatusInternalServerError, "file_unreadable", map[string]any{"file": name, "detail": err.Error()}, "could not read "+name+": "+err.Error())
		return
	}
	if err = os.MkdirAll(s.store.BackupDir, 0o750); err == nil {
		_, err = s.store.Backup(path, current, acmestore.BackupKeys(s.stores())[path])
	}
	if err != nil {
		s.failed("backup", "pre-restore backup of %s failed: %v", path, err)
		fail(w, http.StatusInternalServerError, "backup_failed_nothing_restored", detail(err), "backup failed, nothing was restored: "+err.Error())
		return
	}
	if err := s.store.WriteInPlace(pypath.Realpath(path), data, current); err != nil {
		fail(w, storeStatus(err), "restore_failed", detail(err), "restore failed: "+err.Error())
		return
	}
	restarted = s.restart.afterCertChange(c)
	reply(w, map[string]any{"ok": true, "restarted": restarted})
}
