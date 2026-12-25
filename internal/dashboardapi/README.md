# dashboardapi

Dashboard routes served in Go by the gate. The release lookup, the icon cache and the groups file are in `internal/dashboard`.

| Endpoint | Route | Status |
|---|---|---|
| `api_overview` | `GET /api/traefik/overview` | Go |
| `api_version` | `GET /api/traefik/version` | Go |
| `api_entrypoints` | `GET /api/traefik/entrypoints` | Go |
| `api_ping` | `GET /api/traefik/ping` | Go |
| `api_manager_version` | `GET /api/manager/version` | Go |
| `dashboard_icon` | `GET /api/dashboard/icon/<slug>` | Go |
| `dashboard_config_get`, `dashboard_config_post` | `/api/dashboard/config` | Go |

Traefik reads go through the `server` interface, host only.

## dashboard.yml

JSON content under the old name through `internal/ownfile`. The launcher converts an old file once at the start, with one backup `dashboard.yml.before-json`.

| Case | |
|---|---|
| One read | `dashboard.Config.Read()` gives the host and every `servers.<agent id>` scope |
| A file nothing can read, or that is not a map | Reads as empty and stays as it is. The next save keeps it as `dashboard.yml.corrupt-*` first (copied when it is a bind mount) and starts a new one |
| It cannot be kept, or there is no permission to read it | 409, nothing is written |
| Lock | `dashboard.yml.lock`, shared with Python |

## Differences from v1

| Case | v1 | Go |
|---|---|---|
| Icon answer other than 404 that is not an image (403, 500, wrong type) | Marked missing for ever | Not marked, asked again next time |
| Icon 404 | Marked missing for ever | Marked for 7 days from the date of the `.404` file, old files too |
| Icon content | Image type | PNG signature, 1 MiB at most, temporary file then rename. A cached file without the signature or a link is fetched again |
| Icon cache size | - | 5,000 icons (more are sent, not stored), 2,000 misses |
| Icon names over 100 characters | Fetched | 404 |
| jsDelivr does not answer | Asked again for every icon, 2 s each | Left alone for a minute |

| Rule | |
|---|---|
| Icon redirects | Not followed, 404 |
| Release link not on `https://github.com/` | Empty |
| Release answer over 2 MiB, or a redirect outside `https://api.github.com/` | Not read, the check says it failed |
| `/api/traefik/ping` | Same address check as the other Traefik calls |

## Odd requests

| Request | Answer |
|---|---|
| Odd Traefik answers | As in `internal/routesapi` |
| `manager/version` when GitHub answers something else | The same shape as when it is not reachable, with a short reason |
| `dashboard/config` for a server that is not a known agent | 404 |
| `dashboard/config` bodies and fields of the wrong type | 400 |
| `dashboard/config` with a `servers` list or a scope that is not a map in the file | 409 that names the key |

## Tests

| File | |
|---|---|
| `testdata/views.json.gz` from `testdata/gen.py` | Real v1 answers: 9 callers, 32 Traefik answers and 10 connection settings per route with every request sent, pages, 24 GitHub answers per repository, the urllib3 failure texts, static path settings, icons with response headers and the cache folder after the request, 26 `dashboard.yml` files x server scopes x bodies with the file and its backup after the request |
| `config_test.go` | Known agents only, 409 without folder names, 20 Python and 20 Go scopes saved at the same time without a loss |
| `internal/dashboard` | `dashboard.yml`: unreadable files kept, refused saves, bind mounts, conversion. Cache times, last good release kept, redirects, size limits, one request for parallel readers; icons: 7 days, limits, links, damaged files, 8 fetches at once |
