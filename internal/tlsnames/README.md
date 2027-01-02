# tlsnames

TLS versions, cipher suites and curves Traefik accepts, and the checks of v1's `core/transport_tls.py`. Used by the route form (`internal/routes`) and the static config system section, and by TLS options.

| Function | v1 |
|---|---|
| `Parse` | `parse`: only the fields that were sent, the first problem wins |
| `Fields.CheckAgainst` | `check_against`: a new minimum against the stored maximum and the other way round |
| `Fields.Each` | `apply`: an empty value removes the field |
| `Invalid.Message` | `_tp_tls_message` |

`testdata/gen.py` (`--check`) writes `vectors.json` from the Python module, including both name lists.

## Traefik versions (`versions.go`)

`SupportOf(version)` says which post-quantum names a Traefik version accepts in `curvePreferences`, whether it offers post-quantum by default, whether it logs the warning and whether it writes `TLSCurve`. The only copy: saves use it on the host and on agents, the page asks `GET /api/traefik/curves`. A version that is not a release is not known. A new Traefik release goes into `lastTested`, and into `lines` when it changes something.

`TM_TRAEFIK_HANDSHAKES=1 go test ./internal/tlsnames -run RealTraefik -v` starts one container per version of `handshakeVersions` and compares the table with real handshakes. It needs Docker and the images, so CI skips it. Run it before a release when Traefik has a new version.
