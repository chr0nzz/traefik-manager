package routes

import (
	"errors"
	"io/fs"

	"github.com/chr0nzz/traefik-manager/internal/agenterrors"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

type WriteRefused struct {
	ref refusal
	t   *i18n.Translations
}

func (e *WriteRefused) Error() string { return agenterrors.Render(e.ref.code, e.ref.params, e.t) }

func (e *WriteRefused) Answer() (int, map[string]any) {
	msg := e.Error()
	return e.ref.status, map[string]any{"ok": false, "message": msg, "error": msg, "code": e.ref.code, "params": e.ref.params}
}

func FileChanged(file string, t *i18n.Translations) *WriteRefused {
	return &WriteRefused{ref: refusedWith("raw_file_changed", map[string]any{"file": file}), t: t}
}

func (r *rawRun) changedMeanwhile(writes []rawWrite) *refusal {
	for _, w := range writes {
		if !w.known {
			continue
		}
		b, err := fileio.ReadRegular(w.path, MaxFileBytes)
		print := ""
		if err == nil {
			print = digest(b)
		}
		if print != w.print || err != nil && !errors.Is(err, fs.ErrNotExist) {
			ref := refusedWith("raw_file_changed", map[string]any{"file": pyBasename(w.path)})
			return &ref
		}
	}
	return nil
}

func (e *EditResult) applyCarefully(plan *rawPlan, between func() error) error {
	r := e.run
	bases := make([]string, len(plan.writes))
	files := make([]written, len(plan.writes))
	defer func() {
		for _, h := range files {
			h.place.Close()
		}
	}()
	no := func(ref refusal) error { return &WriteRefused{ref: ref, t: r.env.T} }
	if ref, why := caught(func() { bases = r.ready(plan) }); ref != nil {
		return no(*ref)
	} else if why != "" {
		return errChanged
	}
	for i, w := range plan.writes {
		files[i] = r.hold(w.path)
		h, print := files[i], ""
		if h.err == nil {
			print = digest(h.was.Data)
		}
		if w.known && (print != w.print || h.err != nil && !errors.Is(h.err, fs.ErrNotExist)) {
			return no(refusedWith("raw_file_changed", map[string]any{"file": pyBasename(w.path)}))
		}
	}
	failed := func(w rawWrite, err error) error {
		if r.env.Warn != nil {
			r.env.Warn.Printf("%s could not be written: %v", w.path, err)
		}
		ref := refusedWith("raw_write_failed", map[string]any{"file": pyBasename(w.path), "detail": errorReason(err)})
		ref.status = 500
		return no(ref)
	}
	for i, w := range plan.writes {
		if w.noBackup {
			continue
		}
		if err := r.keep(files[i], bases[i]); err != nil {
			return failed(w, err)
		}
	}
	if e.AfterBackup != nil {
		e.AfterBackup()
	}
	if between != nil {
		if err := between(); err != nil {
			return err
		}
	}
	for i, w := range e.writes {
		if err := r.put(files[i].place, w.path, w.data); err != nil {
			refused := failed(w, err).(*WriteRefused)
			if back := r.putBack(e.writes[:i], files); back != "" {
				refused.ref.code = "raw_partly_saved"
				refused.ref.params["saved"] = back
			}
			return refused
		}
		if w.log != "" && r.env.Info != nil {
			r.env.Info.Printf("%s", w.log)
		}
	}
	return nil
}
