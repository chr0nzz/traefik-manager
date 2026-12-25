package routesapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
)

var errSlots = errors.New("routesapi: every edit slot is taken")

func (a *API) EditLock(ctx context.Context, scope string) (func(), error) {
	return fileio.EditLockWithin(ctx, a.Settings.Path, scope, editSlotWait)
}

func (a *API) editTurn(ctx context.Context, agent bool, scopes ...string) (func(), error) {
	var held []func()
	done := func() {
		for i := len(held) - 1; i >= 0; i-- {
			held[i]()
		}
	}
	for _, scope := range scopes {
		unlock, err := a.EditLock(ctx, scope)
		if err != nil {
			done()
			return nil, err
		}
		held = append(held, unlock)
	}
	release, ok := acquireEditSlot(ctx, agent)
	if !ok {
		done()
		return nil, errSlots
	}
	held = append(held, release)
	return done, nil
}

func told(status int, spec *i18n.Spec, t *i18n.Translations) gate.Reply {
	msg := i18n.Render(spec, t)
	return mustJSON(status, map[string]any{"ok": false, "error": msg, "message": msg})
}

func Busy(c *gate.Call, err error) gate.Reply {
	if errors.Is(err, fileio.ErrNoLock) {
		return told(http.StatusServiceUnavailable, &i18n.Spec{ID: "Traefik Manager cannot write to its own config folder, so nothing was saved. Check the permissions of that folder"}, c.T())
	}
	msg := c.T().Gettext("Another change is being saved, so nothing was changed. Try again")
	return mustJSON(http.StatusServiceUnavailable, map[string]any{"ok": false, "error": msg, "message": msg, "code": "edit_busy"})
}

func BadRows(c *gate.Call, key string) gate.Reply {
	return told(http.StatusConflict, &i18n.Spec{ID: "%(name)s in manager.yml is not a map of entries. Correct it in manager.yml",
		Params: []i18n.Param{{Key: "name", Value: key}}}, c.T())
}

func badRows(c *gate.Call, key string) gate.Reply {
	return told(http.StatusConflict, &i18n.Spec{ID: "%(name)s in manager.yml is not a map of entries, so nothing was saved. Correct it in manager.yml",
		Params: []i18n.Param{{Key: "name", Value: key}}}, c.T())
}

func writeAnswer(err error) (gate.Reply, bool) {
	var refused *routes.WriteRefused
	if !errors.As(err, &refused) {
		return gate.Reply{}, false
	}
	return mustJSON(refused.Answer()), true
}
