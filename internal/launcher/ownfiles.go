package launcher

import (
	"log"
	"path/filepath"
	"strings"
	"sync"

	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

type ownFiles struct {
	store  *settings.Store
	agents *agentstore.Store
	told   func(names []string)
	info   *log.Logger
	warn   *log.Logger
	errl   *log.Logger

	mu     sync.Mutex
	done   bool
	reason string
	sealed bool
	quoted []string
	before []string
}

func (o *ownFiles) prepare() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.done {
		return true
	}
	sealed := o.before
	agentsSealed, err := o.agents.Prepare()
	o.sealed = o.sealed || agentsSealed
	if err != nil && err.Error() != o.reason {
		o.reason = err.Error()
		o.warn.Printf("Could not store %s as JSON: %v", o.agents.Path, err)
	}
	if _, unreadable := o.store.LoadState(); unreadable != "" || o.agents.Unmoved() {
		return false
	}
	if names := o.store.QuotedNames(); len(names) > 0 && o.quoted == nil {
		o.quoted = names
		o.warn.Printf("%s: a quote is missing or too many in the name of a setting, so it is ignored: %s. Correct the name and restart", o.store.Path, strings.Join(names, ", "))
	}
	done, unsealed := o.store.Seal()
	if unsealed != nil {
		o.errl.Printf("Could not re-encrypt the secrets in %s: %v", filepath.Base(o.store.Path), unsealed)
	}
	if done {
		sealed = append(sealed, filepath.Base(o.store.Path))
	}
	fileio.TightenSecretFile(o.store.Path, o.info, o.warn)
	if unsealed == nil && o.quoted == nil {
		if _, err := o.store.Convert(); err != nil {
			o.warn.Printf("Could not store %s as JSON: %v", o.store.Path, err)
		}
	}
	if o.sealed {
		sealed = append(sealed, filepath.Base(o.agents.Path))
	}
	for _, name := range sealed {
		o.info.Printf("Secrets written in plain text were re-encrypted in %s", name)
	}
	if len(sealed) > 0 {
		o.told(sealed)
	}
	o.done = true
	return true
}
