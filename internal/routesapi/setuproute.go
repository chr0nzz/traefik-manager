package routesapi

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func (a *API) BestEntrypoint(c *gate.Call) string {
	return a.bestEntrypoint(c)
}

func (a *API) OwnDomain(c *gate.Call) string {
	files, release, ok := a.ConfigFiles(c)
	if !ok {
		return ""
	}
	defer release()
	return routes.DetectOwnDomain(files.Parsed)
}

func (a *API) HoldEdits(c *gate.Call) (release func(), ok bool) {
	path, err := filepath.Abs(a.Settings.Path)
	if err != nil {
		return nil, false
	}
	unlock, err := fileio.EditLockWithin(c.Request().Context(), path, "config:local", editSlotWait)
	if err != nil {
		return nil, false
	}
	free, ok := acquireEditSlot(c.Request().Context(), false)
	if !ok {
		unlock()
		return nil, false
	}
	return func() { free(); unlock() }, true
}

func notWritten(c *gate.Call, file, why string) string {
	return i18n.Render(&i18n.Spec{ID: "%(file)s could not be parsed, so nothing was saved. Fix the file first: %(error)s",
		Params: []i18n.Param{{Key: "file", Value: file}, {Key: "error", Value: why}}}, c.T())
}

func (a *API) WriteOwnRoute(c *gate.Call, in routes.SelfRoute) (problem string) {
	in.RouterName = defaultSelfRouter
	list, ok := configpaths.Current(a.paths())
	if !ok || len(list.Paths) == 0 {
		return c.T().Gettext("Could not read this file")
	}
	path, dir := list.Paths[0], ""
	if list.DirSet {
		dir = list.Dir
		path = filepath.Join(dir, routes.SelfRouteFile)
	}
	name := configpaths.Basename(path)
	if dir != "" {
		if err := freshPlace(dir, path); err != nil {
			c.Error().Printf("The route of Traefik Manager was not written to %s: %v", path, err)
			return notWritten(c, name, c.T().Gettext("Could not read this file"))
		}
	}
	held := &heldLog{}
	raw, ok := a.rawEnv(c, held)
	if !ok || raw.OwnState(path) {
		c.Error().Printf("The route of Traefik Manager was not written to %s: the path cannot be used", path)
		return notWritten(c, name, c.T().Gettext("Could not read this file"))
	}
	raw.Budget = routes.NewBudget()
	env := &routes.EditEnv{Raw: raw, Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
	write, line := routes.WriteSelfRouteInto, "Self-route updated in existing config: "+path+" (router: "+defaultSelfRouter+")"
	if dir != "" {
		write, line = routes.WriteSelfRouteFile, "Self-route written to new file: "+path
	}
	res, err := write(env, path, in)
	if err == nil && res.Status == 200 {
		err = res.Apply()
	}
	held.replay(c)
	switch {
	case err != nil:
		c.Error().Printf("The route of Traefik Manager was not written to %s: %v", path, err)
		return notWritten(c, name, a.whyNot(c, path))
	case res.Status != 200:
		text, _ := res.Body["error"].(string)
		return text
	}
	c.Info().Print(line)
	return ""
}

func (a *API) whyNot(c *gate.Call, path string) string {
	if p, err := routes.ReadFile(path); err == nil && p.Unusable() {
		return errorText(c, p)
	}
	return c.T().Gettext("Could not read this file")
}

func freshPlace(dir, path string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return os.Remove(path)
	}
	if !fi.Mode().IsRegular() {
		return errors.New("it is not a normal file")
	}
	return nil
}
