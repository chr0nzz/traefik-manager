# certsapi

Certificate routes served in Go.

| Endpoint | Route | Status |
|---|---|---|
| `api_certs` | `GET /api/traefik/certs` | Go |
| `api_certs_manage` | `GET /api/certs/manage` | Go, with `server` the agent `GET /api/traefik/certs/status` |
| `api_certs_usage` | `GET /api/certs/usage` | Go, with `server` the agent `GET /api/traefik/certs`, `/api/configs`, `/api/traefik/routers`, `/api/traefik/services` and `/api/static` |
| `api_certs_delete` | `POST /api/certs/delete` | Go, with `server` the agent `POST /api/traefik/certs/delete` |

## Odd requests

| Request or answer | Answer |
|---|---|
| Agent certificates or files that cannot be read (`usage`, `manage`) | 502 `agent_unreachable`. |
| Agent routers or services that cannot be read (`usage`) | The list, nothing is called unused |
| `delete` with a list, a number for `certs`, lists as names | 400 |

## Rules in detail

| Case | Rule | Test |
|---|---|---|
| Certificates with the same main domain | Removed together | Vectors `plans` |
| `certFile` that is not a regular file, or over 1 MiB | Skipped | `TestOddTLSCertificateEntriesAreSkipped` |
| A `tls.certificates` entry that is not a map | Skipped | `TestOddTLSCertificateEntriesAreSkipped` |
| The error texts of `GET /api/traefik/certs` | English, no catalog has them | Corpus |
| A renewal between compare and write | Can be lost, the backup holds it | `internal/acmestore` |
| A stored `domain` that is text or a list, on delete | That entry is kept, the others are removed | `TestOddDomainDoesNotBreakRemoval` |

## Differences from v1

| Case | v1 | Go |
|---|---|---|
| A config file nobody can read (`certs`, `usage`) | 409 | 200: the certificates of the stores and the other files, the file with its reason in `configErrors`; nothing is called unused |
| `acme.json` not UTF-8, too large, nested too deep | Exception text or 500 | Named in `error`, the other stores are shown |
| A certificate that cannot be parsed | Its date | No date |
| Agent `POST` fails on the network | 502 with the `requests` text | 502 with Go's text |
| Agent `POST` answer Python reads and Go does not (`NaN`) | Shown | 502, `The agent answer cannot be read` |
| `CONFIG_DIR` | List of the worker's last scan | Scan with the 2 s cache |

Tests: `testdata/gen.py` (answers, logs, files after the request with modes, limits, notifications and every Docker, Traefik and agent request of the real v1 views), `direct_test.go` (browser gone, budget, sizes, a live v1 process removing certificates and counting restarts at the same time).
