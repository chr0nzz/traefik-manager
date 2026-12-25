package settings

import (
	"bytes"
	"errors"
	"sync"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const restartToUse = ". Restore it, or restart Traefik Manager to use the file as it is"

var (
	errFileGone     = errors.New("the file is gone" + restartToUse)
	errFileEmpty    = errors.New("the file is empty now" + restartToUse)
	errFileCut      = errors.New("the end of the file is gone" + restartToUse)
	errPasswordGone = errors.New("password_hash is gone or empty" + restartToUse)
	errSetupGone    = errors.New("setup_complete is gone or off" + restartToUse)
	errCodesGone    = errors.New("otp_enabled is gone" + restartToUse)
	errSignInGone   = errors.New("auth_enabled has no value" + restartToUse)
	errProviderGone = errors.New("oidc_enabled is gone" + restartToUse)
)

var signInKeys = []string{"setup_complete", "session_epoch", "otp_enabled", "oidc_enabled", "oidc_allowed_emails", "oidc_allowed_groups",
	"oidc_allow_any_authenticated", "oidc_groups_claim"}

type Held struct {
	empty, password, admin, complete, local, noLocal bool
	truthy, given                                    map[string]bool
}

func HeldIn(data yamlrt.Map) Held {
	h := Held{empty: len(data) == 0, local: true, truthy: map[string]bool{}, given: map[string]bool{}}
	for _, k := range signInKeys {
		v, _ := data.Get(k)
		h.given[k], h.truthy[k] = v != nil, truthy(v)
	}
	if v, ok := data.Get("password_hash"); ok && v != nil {
		h.password = pyStrip(pyStr(v)) != ""
	}
	if v, ok := data.Get("auth_enabled"); ok {
		h.local, h.noLocal = truthy(v), v == nil
	}
	fp, _ := data.Get("admin_password_fp")
	h.admin = truthy(fp)
	_, hasCodes := data.Get("otp_enabled")
	h.complete = h.truthy["setup_complete"] || h.password && !hasCodes
	return h
}

func (h Held) Unfinished() bool { return h.empty || !h.given["setup_complete"] && !h.complete }

func (h Held) settled() bool { return h.password || h.complete || h.admin }

func (h Held) lost(now Held, cut bool) error {
	gone := func(key string) bool { return h.truthy[key] && !now.given[key] }
	switch {
	case h.settled() && now.empty:
		return errFileEmpty
	case h.password && !now.password:
		return errPasswordGone
	case h.complete && !now.complete, gone("setup_complete"):
		return errSetupGone
	case now.password && gone("otp_enabled"):
		return errCodesGone
	case h.local && now.noLocal:
		return errSignInGone
	case gone("oidc_enabled"):
		return errProviderGone
	}
	for _, k := range signInKeys {
		if cut && h.given[k] && !now.given[k] {
			return errFileCut
		}
	}
	return nil
}

type Watch struct {
	mu   sync.Mutex
	text []byte
	held Held
}

func (w *Watch) Accept(blob []byte, now Held) error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if bytes.Equal(w.text, blob) && len(blob) > 0 {
		return nil
	}
	if err := w.held.lost(now, bytes.HasPrefix(w.text, bytes.TrimRight(blob, "\r\n"))); err != nil {
		return err
	}
	w.text, w.held = blob, now
	return nil
}

func (w *Watch) Missing() error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.held.settled() {
		return errFileGone
	}
	return nil
}
