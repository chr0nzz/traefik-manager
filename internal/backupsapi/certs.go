package backupsapi

import (
	"context"
	"errors"
	"log"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/acmestore"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
)

type CertStores struct {
	Available bool
	Reason    *i18n.Spec
	Paths     []string
	Files     []string
}

type Restarter interface {
	Restart(ctx context.Context, info, errl *log.Logger) *i18n.Spec
}

func (a *API) certStores(warn *log.Logger) (*CertStores, bool) {
	return a.Certs(warn)
}

func (s *CertStores) names() map[string]bool {
	out := map[string]bool{}
	for _, key := range acmestore.BackupKeys(s.Paths) {
		out[key] = true
	}
	for _, p := range append(append([]string{}, s.Paths...), s.Files...) {
		out[configpaths.Basename(p)] = true
	}
	return out
}

func (s *CertStores) find(name string) (path string, sameName int) {
	keys := acmestore.BackupKeys(s.Paths)
	for _, p := range s.Paths {
		if keys[p] == name {
			return p, 1
		}
	}
	for _, p := range s.Paths {
		if configpaths.Basename(p) == name {
			sameName++
		}
	}
	return "", sameName
}

func (a *API) planStoreRestore(c *gate.Call, plan *restorePlan, orig string) (done, ok bool) {
	stores, ok := a.certStores(log.New(&plan.held, "", 0))
	if !ok {
		return false, false
	}
	path, same := stores.find(orig)
	switch {
	case path == "" && same > 1:
		plan.reply = fixed(failure(409, tr(c, spec("%(original)s matches more than one certificate store, so this backup cannot be restored safely", param("original", orig)))))
	case path == "":
		return false, true
	case !stores.Available:
		reason := stores.Reason
		if reason == nil {
			reason = spec("acme.json cannot be written here")
		}
		plan.reply = fixed(failure(403, tr(c, reason)))
	case acmestore.TooLarge(path):
		plan.reply = fixed(failure(409, tr(c, spec("%(file)s is too large or too deeply nested to be edited here.", param("file", configpaths.Basename(path))))))
	default:
		plan.store, plan.key = path, orig
	}
	return true, true
}

func (a *API) restoreStore(c *gate.Call, plan *restorePlan, name string) gate.Reply {
	body, err := fileio.ReadRegularNoFollow(plan.path, acmestore.MaxStoreBytes)
	if err != nil {
		c.Error().Print("Restore error")
		return failure(500, err.Error())
	}
	var problem *acmestore.Error
	if err := acmestore.Check(name, body); errors.As(err, &problem) {
		return failure(400, tr(c, problem.Spec))
	}
	slot, wait := a.Limits.Take(c.Remote(), traefikctl.HostScope, traefikctl.Now(c))
	if wait > 0 {
		return traefikctl.Refusal(c, wait)
	}
	restarted := false
	defer func() {
		if !restarted {
			a.Limits.GiveBack(slot)
		}
	}()
	store := &acmestore.Store{BackupDir: plan.place.dir, Now: a.Now, Warn: c.Warn(), Error: c.Error()}
	if err := store.Replace(plan.store, body, plan.key); err != nil {
		if errors.As(err, &problem) {
			return failure(problem.Status, tr(c, problem.Spec))
		}
		c.Error().Print("Restore error")
		return failure(500, acmestore.OSText(err))
	}
	reason := a.Control.Restart(c.Request().Context(), c.Info(), c.Error())
	restarted = reason == nil
	c.Info().Printf("Restored: %s -> %s", name, plan.store)
	a.note("warning", spec("Certificate store restored: %(file)s", param("file", name)))
	shown := ""
	if reason != nil {
		shown = tr(c, reason)
	}
	return answer(200, map[string]any{"success": true, "restarted": restarted, "restart_error": shown})
}

type heldLines []string

func (h *heldLines) Write(p []byte) (int, error) {
	*h = append(*h, strings.TrimSuffix(string(p), "\n"))
	return len(p), nil
}
