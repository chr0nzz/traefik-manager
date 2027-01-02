# logsapi

Access log and GeoIP routes served in Go.

| Endpoint | Route |
|---|---|
| `api_logs` | `GET /api/traefik/logs` |
| `api_logs_pq` | `GET /api/logs/pq` |
| `api_geoip_status` | `GET /api/geoip/status` |
| `api_geoip_lookup` | `POST /api/geoip/lookup` |
| `api_geoip_update` | `POST /api/geoip/update` |
| `api_save_geoip` | `POST /api/settings/geoip` |

The daily GeoIP check is in `internal/monitor`.

| Package | |
|---|---|
| `internal/logtail` | `tail_lines`: last lines, 20 MiB of answer, bad UTF-8 replaced like Python |
| `internal/pqlog` | Count of the key exchanges, host and agent |
| `internal/monitorpaths` | Which saved access log and GeoIP paths are allowed, like v1 `core/monitoring_paths.py`. `settings.Paths.Guard` calls it; without it these paths are not decided in Go |
| `internal/geoip` | Database and download |

## Odd requests

| Request | Answer |
|---|---|
| Lookup or settings bodies of the wrong type | 400 |
| Addresses only the C library reads (`134744072`, zones) | No country |
| Access log that is a pipe or device | Not found text |
| Lookup of more than 5,000 addresses | The first 5,000 |
| Damaged download | Refused, the old database stays |

## Differences from v1

| Case | v1 | Go |
|---|---|---|
| Text of a failed download | `requests` exception text | Reason text of `internal/reach` |

A config file nobody can read: its `certFile`, `keyFile` and similar paths are taken from the text, so they stay protected as log paths (`internal/monitorpaths` `collectText`).

## Tests

`testdata/views.json.gz` from `testdata/gen.py`: answers of the real v1 views with files, databases and scripted downloads. `internal/logtail` (4,704 v1 cases, 1 GiB sparse file), `internal/monitorpaths` (5,376 v1 path answers).
