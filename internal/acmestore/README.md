# acmestore

Reads and edits Traefik's certificate stores (`acme.json`). Port of `core/acme_store.py` and the list part of `core/certs.py`. Used by `internal/certsapi`, `internal/backupsapi` and the agent. `Store.Zone` is the time zone of backup names: local on the host, UTC on the agent.

| File | |
|---|---|
| `json.go` | JSON like Python 3.11 `json.loads` and `json.dumps(indent=2)`: key order, number text, escapes, lone surrogates, error texts with line and column |
| `read.go` | Files of `ACME_JSON_PATH` (list, folders), certificate rows, expiry from the PEM, `tls.certificates` files |
| `write.go` | Lock, plan, backup, write in place, read back, put back |

## Rules

| Rule | |
|---|---|
| Match | Resolver and main domain, as v1 (two certificates with the same main domain go together) |
| Lock | `BACKUP_DIR/.acme-store.lock`, the flock v1 uses |
| Order | All stores are read and planned before the first is written. Changed since it was read: planned again, 3 times, then 409 |
| Backup | Before every write: mode 0600, `O_EXCL`, no links followed, never overwritten. No backup, no write |
| Write | In place because of bind mounts: old length padded with spaces, sync, truncate, sync, mode tightened to 600, read back. Broken: the old bytes are put back. Valid but different: Traefik wrote it, 409 |
| Limits | Regular files only, 32 MiB per store, 1 MiB per certificate file, 200 levels |
| Secrets | Errors and logs name the file and position, never content. No parsed store is kept |

A renewal by Traefik between the last compare and the write can still be lost. The backup holds it.

Tests: `testdata/gen.py` (v1 vectors, certificates made from a fixed test key in `certgen.py`), `python311_test.go` (forms Python changed after 3.11, the version in the image), `store_test.go` (every failure path with an injected writer, a store rewritten at the same time, v1 holding the lock).
