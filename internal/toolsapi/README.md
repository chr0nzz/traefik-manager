# toolsapi

Small helper routes served in Go by the gate. None of them writes a file or calls out.

| Endpoint | Route |
|---|---|
| `api_htpasswd` | `POST /api/tools/htpasswd` |
| `api_digestauth` | `POST /api/tools/digestauth` |
| `api_client_ip_diagnostic` | `GET /api/diagnostics/client-ip` |
| `api_docs` | `GET /api` (`static/api.html` through `internal/sendfile`) |
| `openapi_yaml` | `GET /openapi.yaml` (first `version:` line replaced) |

## Differences from v1

| Case | v1 | Go |
|---|---|---|
| `htpasswd` password outside ASCII | Hashed as Latin-1, or 500 above U+00FF | Hashed as UTF-8, what browsers send |
| `htpasswd` password over 1024 bytes | Hashed | 400 |

The salt comes from `crypto/rand`, with the alphabet and length of v1.

## Odd requests

| Request | Answer |
|---|---|
| `:` or a line break inside a username or realm | 400 |
| A body that is not an object, a username, realm or password that is not text, `NaN`, half a character | 400 |
| `client-ip` with odd headers or a peer that is not an IP address | Shown as v1 does |
| `/api` and `/api/docs`: missing, a link, over 8 MiB | 404 |

## Tests

| File | |
|---|---|
| `testdata/views.json.gz` from `testdata/gen.py` | Real v1 answers: 9 callers, names, realms, password lengths 0 to 200, 32 salts with every salt character, odd types and bodies, 62 addresses as peer and in `X-Forwarded-For`, 7 `TRUSTED_PROXIES` x 5 hop values, pages with response headers. 205 hashes, each also made with `openssl passwd -apr1` |
| `toolsapi_test.go` | UTF-8 hashes, refused names and long passwords, passwords in answers and logs, salt alphabet, `BASE_PATH` |

The address classes follow Python 3.11.18 and 3.14 `ipaddress`, which agree.
