package agentrole

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/chr0nzz/traefik-manager/internal/agenterrors"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pyjson"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type rawArea interface {
	read(http.ResponseWriter, *call)
	save(http.ResponseWriter, *call)
}

type raw struct{ *App }

func newRaw(a *App) rawArea { return &raw{a} }

func (s *raw) env(c *call, paths []string, protocol string) *routes.RawEnv {
	dir := ""
	if folder, _ := s.configFolder(); folder {
		dir = s.cfg.ConfigPath
	}
	return &routes.RawEnv{
		Ctx: c.Context(), Paths: paths, Protocol: protocol, ActiveDir: dir, Realpath: pypath.Realpath,
		OwnState: func(path string) bool {
			real := pypath.Realpath(path)
			return s.ownFile(real) || !yamlFile(strings.ToLower(real))
		},
		Store: s.isStore, Open: s.open,
		Put:       func(p *fileio.Place, data []byte) error { return s.put(p, data, 0o644) },
		BackupDir: filepath.Join(s.cfg.BackupDir, "backups"), Keep: s.cfg.BackupKeepCount, Now: utcNow,
		Info: s.log, Warn: s.log, T: i18n.Null,
		EntryPoints: func() ([]routes.EntryPoint, bool) {
			if s.cfg.StaticConfigPath == "" {
				return nil, true
			}
			text, err := s.readFile(s.cfg.StaticConfigPath)
			if err != nil {
				return nil, errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.EISDIR)
			}
			return routes.EntryPointsOf(string(text))
		},
		Live: func(proto string, names []string) (users []string) {
			raw, err := s.traefik.list(c.Context(), "/api/"+proto+"/middlewares")
			if err != nil {
				return nil
			}
			items, _ := pyjson.Loads(raw)
			for _, name := range names {
				users = append(users, routes.LiveMiddlewareUsers(items, name)...)
			}
			return users
		},
	}
}

func (s *raw) paths(w http.ResponseWriter, id string) (paths []string, listed, ok bool) {
	paths, err := s.configFiles()
	file, _, named := strings.Cut(id, "::")
	if !named || file == "" {
		return paths, true, true
	}
	if !plainName(file) {
		fail(w, http.StatusBadRequest, "invalid_config_file", nil, "invalid config file")
		return nil, false, false
	}
	if folder, missing := s.configFolder(); !folder && file != filepath.Base(s.cfg.ConfigPath) {
		s.refuseOtherFile(w, missing)
		return nil, false, false
	}
	return paths, err == nil && slices.Contains(paths, s.pathOf(file)), true
}

func (a *App) pathOf(name string) string {
	if folder, _ := a.configFolder(); folder {
		return filepath.Join(a.cfg.ConfigPath, name)
	}
	return a.cfg.ConfigPath
}

func noRoute(w http.ResponseWriter) {
	fail(w, http.StatusNotFound, "route_not_found", nil, "Route not found")
}

func answerRaw(w http.ResponseWriter, r *routes.RawReply) {
	_, copied := r.Body["renamedCopy"]
	_, shared := r.Body["needsConfirm"]
	switch {
	case r.Outcome == routes.RawShown, r.Outcome == routes.RawSaved, copied, shared:
		writeJSON(w, r.Status, r.Body)
	case r.Outcome == routes.RawNotFound:
		noRoute(w)
	default:
		failWith(w, r.Status, r.Code, r.Params, reason(r))
	}
}

func reason(r *routes.RawReply) string {
	switch r.Code {
	case "invalid_yaml":
		return fmt.Sprintf("invalid YAML: %v", r.Params["detail"])
	case "shared_definition_renamed":
		return fmt.Sprintf("renaming %v here would leave it behind in %v", r.Params["name"], r.Params["file"])
	case "shared_file_changed":
		return fmt.Sprintf("%v changed on disk since this editor opened", r.Params["file"])
	case "shared_definition_read_only":
		return fmt.Sprintf("%v is defined in %v, which is read-only here", r.Params["name"], r.Params["file"])
	}
	return r.Reason()
}

func failWith(w http.ResponseWriter, status int, code string, params map[string]any, text string) {
	fail(w, status, code, params, text)
}

func (s *raw) view(c *call, paths []string, id, protocol string) *routes.RawReply {
	first := routes.RawGet(s.env(c, paths, protocol), id)
	if first.Outcome != routes.RawRefused || first.Code == routes.FileNeeded || strings.Contains(id, "::") {
		return first
	}
	for _, path := range paths {
		if r := routes.RawGet(s.env(c, paths, protocol), filepath.Base(path)+"::"+id); r.Outcome == routes.RawShown {
			return r
		}
	}
	return first
}

func (s *raw) read(w http.ResponseWriter, c *call) {
	s.withFiles(w, func(w http.ResponseWriter) {
		paths, listed, ok := s.paths(w, c.Arg)
		if !ok {
			return
		}
		if !listed {
			noRoute(w)
			return
		}
		answerRaw(w, s.view(c, paths, c.Arg, c.URL.Query().Get("protocol")))
	})
}

func (s *raw) save(w http.ResponseWriter, c *call) {
	var body struct {
		Content      string            `json:"content"`
		ApplyShared  bool              `json:"applyShared"`
		ApplyRename  bool              `json:"applyRename"`
		Fingerprints map[string]string `json:"fingerprints"`
		Protocol     any               `json:"protocol"`
	}
	if err := readJSON(c, &body); err != nil || strings.TrimSpace(body.Content) == "" {
		fail(w, http.StatusBadRequest, "invalid_body", nil, "invalid request body")
		return
	}
	in := routes.RawSaveInput{Content: body.Content, ApplyShared: body.ApplyShared, ApplyRename: body.ApplyRename}
	prints := yamlrt.Map{}
	for file, print := range body.Fingerprints {
		prints = append(prints, yamlrt.Item{Key: file, Value: print})
	}
	in.Fingerprints = prints
	in.Protocol, _ = body.Protocol.(string)
	if s.commit(w, c, in) {
		s.git.changed("route raw save")
	}
}

func (s *raw) commit(w http.ResponseWriter, c *call, in routes.RawSaveInput) (saved bool) {
	version := s.versionFor(c, in.Content)
	s.withFiles(w, func(w http.ResponseWriter) { saved = s.commitLocked(w, c, in, version) })
	return saved
}

func (s *raw) commitLocked(w http.ResponseWriter, c *call, in routes.RawSaveInput, version func() string) bool {
	paths, listed, ok := s.paths(w, c.Arg)
	if !ok {
		return false
	}
	if !listed {
		file, _, _ := strings.Cut(c.Arg, "::")
		params := map[string]any{"file": file}
		failWith(w, http.StatusConflict, "raw_file_unlisted", params, agenterrors.Render("raw_file_unlisted", params, i18n.Null))
		return false
	}
	res := routes.RawSave(s.env(c, paths, ""), c.Arg, in)
	if file := s.elsewhere(c, paths, res.Reply, in.Protocol); file != "" {
		res = routes.RawSave(s.env(c, paths, ""), file+"::"+c.Arg, in)
	}
	warning, allowed := s.curvesAllowed(w, version, res.NewCurves())
	if !allowed {
		return false
	}
	r := res.Commit()
	if warning != "" && r.Outcome == routes.RawSaved {
		routes.AddWarning(r.Body, warning)
	}
	switch r.Code {
	case "raw_backup_folder":
		s.failed("backup", "pre-write backup for route %q failed: %s", c.Arg, r.Reason())
	case "raw_write_failed", "raw_partly_saved":
		s.failed("storage", "route %q was not saved: %s", c.Arg, r.Reason())
	}
	answerRaw(w, r)
	return r.Outcome == routes.RawSaved
}

func (s *raw) elsewhere(c *call, paths []string, r *routes.RawReply, protocol string) string {
	if r == nil || r.Outcome != routes.RawRefused || r.Params["file"] == nil || strings.Contains(c.Arg, "::") {
		return ""
	}
	shown := s.view(c, paths, c.Arg, protocol)
	if file, _ := shown.Body["configFile"].(string); shown.Outcome == routes.RawShown && file != r.Params["file"] {
		return file
	}
	return ""
}
