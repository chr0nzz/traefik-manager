package oidc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"encoding/base64"
	"math/big"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	keysKept     = 10 * time.Minute
	refreshEvery = 30 * time.Second
	maxKeySets   = 8

	minRSABits = 1024
	maxRSABits = 16384
)

var curves = map[string]elliptic.Curve{"P-256": elliptic.P256(), "P-384": elliptic.P384(), "P-521": elliptic.P521()}

type key struct {
	id     any
	public any
	weak   string
}

type keySet struct {
	keys      []key
	at        time.Time
	refreshed time.Time
}

type keyCache struct {
	mu   sync.Mutex
	sets map[string]keySet
}

func (k *keyCache) get(uri string, now time.Time) ([]key, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	set, ok := k.sets[uri]
	if age := now.Sub(set.at); !ok || age < 0 || age >= keysKept {
		return nil, false
	}
	return set.keys, true
}

func (k *keyCache) put(uri string, keys []key, now time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	set, known := k.sets[uri]
	if !known && len(k.sets) >= maxKeySets || k.sets == nil {
		k.sets = map[string]keySet{}
	}
	set.keys, set.at = keys, now
	k.sets[uri] = set
}

func (k *keyCache) mayRefresh(uri string, now time.Time) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	set, ok := k.sets[uri]
	if since := now.Sub(set.refreshed); !ok || since >= 0 && since < refreshEvery {
		return false
	}
	set.refreshed = now
	k.sets[uri] = set
	return true
}

func (a *API) signingKey(ctx context.Context, uri, id string, now time.Time) (key, error) {
	keys, cached := a.keys.get(uri, now)
	for try := 0; ; try++ {
		if !cached {
			var err error
			if keys, err = a.fetchKeys(ctx, uri); err != nil {
				return key{}, err
			}
			a.keys.put(uri, keys, now)
		}
		k, found, err := pick(keys, id)
		if found || err != nil {
			return k, err
		}
		if try > 0 || !a.keys.mayRefresh(uri, now) {
			break
		}
		cached = false
	}
	if id == "" {
		id = "(no key id)"
	}
	return key{}, problem("the provider does not publish the key " + id + " the id_token was signed with")
}

func pick(keys []key, id string) (key, bool, error) {
	if id != "" {
		for _, k := range keys {
			if k.id == id {
				return k, true, nil
			}
		}
		return key{}, false, nil
	}
	if len(keys) > 1 {
		return key{}, false, problem("the id_token names no key id and the provider publishes several keys")
	}
	if len(keys) == 1 {
		return keys[0], true, nil
	}
	return key{}, false, nil
}

func (a *API) fetchKeys(ctx context.Context, uri string) ([]key, error) {
	shown := pyurl.MaskLogin(uri)
	target := uri
	for hop := 0; ; hop++ {
		resp, err := a.ask(ctx, &reach.Request{Method: http.MethodGet, URL: target, Header: map[string]string{"Accept": "application/json"}})
		if err != nil {
			return nil, problem("the keys at " + shown + " could not be read (" + reason(err, target) + ")")
		}
		if resp.Status >= 300 && resp.Status < 400 && resp.Location != "" {
			next, ok := reach.Join(target, resp.Location)
			if !ok || hop >= reach.MaxRedirectHops || strings.HasPrefix(target, "https:") && !strings.HasPrefix(next, "https:") {
				return nil, problem("the keys at " + shown + " could not be read (the redirect was not followed)")
			}
			target = next
			continue
		}
		if resp.Status != http.StatusOK {
			return nil, problem("the keys at " + shown + " could not be read (HTTP " + strconv.Itoa(resp.Status) + ")")
		}
		return parseKeys(resp.Body, shown)
	}
}

func parseKeys(raw []byte, shown string) ([]key, error) {
	v, msg := DecodeJSON(raw, "the key list")
	if msg != "" {
		return nil, problem("the keys at " + shown + " could not be read (" + msg + ")")
	}
	doc, _ := v.(yamlrt.Map)
	published := get(doc, "keys")
	if !settings.Truthy(published) {
		return nil, problem(shown + " returned no keys")
	}
	list, _ := published.([]any)
	var out []key
	readable := false
	for _, v := range list {
		m, _ := v.(yamlrt.Map)
		k, ok := parseKey(m)
		if !ok {
			continue
		}
		readable = true
		if use := get(m, "use"); !settings.Truthy(use) || use == "sig" {
			out = append(out, k)
		}
	}
	if !readable {
		return nil, problem("the keys at " + shown + " could not be read (no usable key)")
	}
	return out, nil
}

func keyFor(alg string, families ...string) bool {
	return alg == "" || slices.Contains(families, algorithms[alg].family)
}

func parseKey(m yamlrt.Map) (key, bool) {
	k := key{id: get(m, "kid")}
	if _, private := m.Get("d"); private {
		return key{}, false
	}
	alg := text(m, "alg")
	switch text(m, "kty") {
	case "RSA":
		n, okN := coordinate(m, "n")
		e, okE := coordinate(m, "e")
		if !okN || !okE || !keyFor(alg, "RS", "PS") {
			return key{}, false
		}
		modulus, exponent := new(big.Int).SetBytes(n), new(big.Int).SetBytes(e)
		if !exponent.IsInt64() || exponent.Int64() < 3 || exponent.Int64() > 1<<31-1 || exponent.Bit(0) == 0 {
			return key{}, false
		}
		if bits := modulus.BitLen(); bits < minRSABits || bits > maxRSABits {
			k.weak = "RSA with " + strconv.Itoa(bits) + " bits"
		}
		k.public = &rsa.PublicKey{N: modulus, E: int(exponent.Int64())}
		return k, true
	case "EC":
		curve := curves[text(m, "crv")]
		x, okX := coordinate(m, "x")
		y, okY := coordinate(m, "y")
		if curve == nil || !okX || !okY || !keyFor(alg, "ES") {
			return key{}, false
		}
		if size := (curve.Params().BitSize + 7) / 8; len(x) != size || len(y) != size {
			return key{}, false
		}
		public, err := ecdsa.ParseUncompressedPublicKey(curve, append(append([]byte{4}, x...), y...))
		if err != nil {
			return key{}, false
		}
		k.public = public
		return k, true
	case "OKP":
		return k, text(m, "crv") == "Ed25519"
	case "oct":
		return k, true
	}
	return key{}, false
}

func coordinate(m yamlrt.Map, name string) ([]byte, bool) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(text(m, name), "="))
	return b, err == nil && len(b) > 0
}
