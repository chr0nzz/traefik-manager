# traefikapi

Traefik API reads for Go routes, like v1 `core/traefik.py` (`_traefik_request`, `traefik_api_get`, `traefik_api_get_all`). Shared by the routes area now and by later areas (services, middlewares, entry points, dashboard).

| Go | v1 |
|---|---|
| `Client.Get` | `traefik_api_get`: one GET, JSON or none |
| `Client.GetAll` | `traefik_api_get_all`: `per_page=1000`, `X-Next-Page` while it grows, 50 pages at most, `complete` marked on a failed page, a non-list answer returned whole, JSON `null` is none |
| `Client.Ping` | `api_ping`: `GET /ping`, up on 200, time in whole milliseconds. Same address check as the other calls; the body is not read |
| `NextPage` | `_traefik_next_page` on the raw header bytes |
| `Decode` | `resp.json()` after `requests` picks the text encoding |

| Rule | |
|---|---|
| Address | `traefik_api_url` from settings, checked like `safe_api_url` (warning and `traefik_api_url failed safety check` logged, no request) |
| Credentials | Basic auth only when user and password are both set, Latin-1 only, sent only to the configured address |
| Redirects | Never followed; a 3xx logs the v1 warning and reads as none |
| TLS | `TRAEFIK_INSECURE_SKIP_VERIFY` `true`, `1` or `yes` (any case) |
| Timeout | 3 s (`requests` `timeout=3`); Go caps the whole request at 6 s |
| Dial | `internal/reach` refuses link-local, multicast, reserved and unspecified addresses |

An answer that is not usable JSON sets `Result.Odd`: callers name it as the reason, as for a Traefik that is not reachable. The list is in `internal/routesapi/README.md`.

Tests: `traefikapi_test.go` (header bytes, surrogates, charsets, real HTTP redirect and credentials), and the routes corpus in `internal/routesapi`.
